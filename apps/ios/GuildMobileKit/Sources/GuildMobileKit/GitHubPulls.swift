import AgentKit
import Foundation

/// The open pull requests of a repo, which the phone reads from GitHub itself with the person's
/// sign-in, for Mend a PR. GitHubGraphQLPulls is the real one; tests answer from a stub.
public protocol GitHubPulls: Sendable {
    /// repo's open pull requests, newest first, with the CI and review state the Mac lists.
    func openPulls(in repo: CloudRepo, token: String) async throws -> [MendPR]
}

/// Why GitHub's pull requests couldn't be read, in plain words.
public enum GitHubPullsError: Error, Equatable, LocalizedError {
    /// GitHub doesn't show the repo to this sign-in: it is private, or not there.
    case noAccess
    /// GitHub wants a pause; until is when it takes requests again, when it said.
    case rateLimited(until: Date?)
    /// The phone has no internet.
    case offline
    /// GitHub turned the sign-in down.
    case signInAgain
    /// Anything else, with GitHub's words.
    case failed(String)

    public var errorDescription: String? {
        switch self {
        case .noAccess:
            return "GitHub doesn't show this repo to the phone. The phone reads pull requests of public repos only; use Mend a PR on your Mac for a private one."
        case .rateLimited(let until?):
            return "GitHub has had too many requests from your account. Try again after \(until.formatted(date: .omitted, time: .shortened))."
        case .rateLimited(nil):
            return "GitHub has had too many requests from your account. Try again in a few minutes."
        case .offline:
            return "The phone is offline. Connect to the internet and try again."
        case .signInAgain:
            return "GitHub didn't accept your sign-in. Sign out and sign in again."
        case .failed(let reason):
            return "Couldn't read pull requests from GitHub: \(reason)"
        }
    }
}

/// GitHub's GraphQL API at api.github.com, the only address the token is sent to.
public struct GitHubGraphQLPulls: GitHubPulls {
    /// Sends a request and returns GitHub's answer: URLSession in the app, a table in tests.
    typealias Transport = @Sendable (URLRequest) async throws -> (Data, URLResponse)

    static let endpoint = URL(string: "https://api.github.com/graphql")!
    /// As many pull requests as the Mac lists.
    static let limit = 100
    static let query = """
        query($owner: String!, $name: String!, $limit: Int!) {
          repository(owner: $owner, name: $name) {
            pullRequests(states: OPEN, first: $limit, orderBy: {field: CREATED_AT, direction: DESC}) {
              nodes {
                number title url headRefName baseRefName isDraft reviewDecision
                commits(last: 1) { nodes { commit { statusCheckRollup { state } } } }
              }
            }
          }
        }
        """
    /// The URLError codes that mean the phone has no way to the internet.
    static let offlineCodes: Set<URLError.Code> = [
        .notConnectedToInternet, .networkConnectionLost, .cannotFindHost, .cannotConnectToHost, .timedOut,
        .dataNotAllowed, .internationalRoamingOff,
    ]

    private let transport: Transport

    public init() { self.init(transport: { try await URLSession.shared.data(for: $0) }) }

    init(transport: @escaping Transport) { self.transport = transport }

    public func openPulls(in repo: CloudRepo, token: String) async throws -> [MendPR] {
        let (data, response) = try await send(try Self.request(repo, token: token))
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        let answer = try? JSONDecoder().decode(Answer.self, from: data)
        let firstError = answer?.errors?.first
        if firstError?.type == "RATE_LIMITED" || Self.isRateLimit(response) {
            throw GitHubPullsError.rateLimited(until: Self.reset(response))
        }
        if status == 401 { throw GitHubPullsError.signInAgain }
        guard status == 200 else {
            throw GitHubPullsError.failed(answer?.message ?? "GitHub answered with status \(status).")
        }
        guard let answer else { throw GitHubPullsError.failed("GitHub sent an answer the phone couldn't read.") }
        if let firstError {
            throw ["NOT_FOUND", "FORBIDDEN"].contains(firstError.type) ? GitHubPullsError.noAccess
                : GitHubPullsError.failed(firstError.message)
        }
        guard let repository = answer.data?.repository else { throw GitHubPullsError.noAccess }
        return repository.pullRequests.nodes.map(\.mendPR).sorted { $0.number > $1.number }
    }

    /// The POST of the query for repo, signed with token.
    static func request(_ repo: CloudRepo, token: String) throws -> URLRequest {
        var request = URLRequest(url: endpoint)
        request.httpMethod = "POST"
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.httpBody = try JSONEncoder().encode(
            Body(query: query, variables: Variables(owner: repo.owner, name: repo.name, limit: limit)))
        return request
    }

    /// GitHub's rollup state in the Mac's words (internal/github Rollup): failing, pending,
    /// passing or none. GitHub counts a commit whose checks were all skipped as passing, where
    /// the Mac, which reads each check, says none.
    static func ci(_ state: String?) -> String {
        switch state {
        case "FAILURE", "ERROR": return "failing"
        case "PENDING", "EXPECTED": return "pending"
        case "SUCCESS": return "passing"
        default: return "none"
        }
    }

    private func send(_ request: URLRequest) async throws -> (Data, URLResponse) {
        do {
            return try await transport(request)
        } catch let error as URLError where error.code == .cancelled {
            throw CancellationError()
        } catch let error as URLError where Self.offlineCodes.contains(error.code) {
            throw GitHubPullsError.offline
        } catch let error as URLError {
            throw GitHubPullsError.failed(error.localizedDescription)
        }
    }

    /// A 429, or a 403 with no requests left: GitHub's rate limit.
    private static func isRateLimit(_ response: URLResponse) -> Bool {
        guard let http = response as? HTTPURLResponse else { return false }
        return http.statusCode == 429
            || (http.statusCode == 403 && http.value(forHTTPHeaderField: "x-ratelimit-remaining") == "0")
    }

    /// When GitHub takes requests again, from x-ratelimit-reset (seconds since 1970).
    private static func reset(_ response: URLResponse) -> Date? {
        (response as? HTTPURLResponse)?.value(forHTTPHeaderField: "x-ratelimit-reset")
            .flatMap(TimeInterval.init).map(Date.init(timeIntervalSince1970:))
    }

    // MARK: Wire

    private struct Body: Encodable {
        let query: String
        let variables: Variables
    }

    private struct Variables: Encodable {
        let owner: String
        let name: String
        let limit: Int
    }

    private struct Answer: Decodable {
        let data: Repository.Wrapper?
        let errors: [GraphQLError]?
        /// A REST-style refusal's words, such as "Bad credentials".
        let message: String?
    }

    private struct GraphQLError: Decodable {
        let type: String?
        let message: String
    }

    private struct Repository: Decodable {
        struct Wrapper: Decodable { let repository: Repository? }

        let pullRequests: Nodes<PullRequest>
    }

    private struct Nodes<Node: Decodable>: Decodable { let nodes: [Node] }

    private struct PullRequest: Decodable {
        struct Commit: Decodable {
            struct Inner: Decodable { let statusCheckRollup: Rollup? }
            struct Rollup: Decodable { let state: String }

            let commit: Inner
        }

        let number: Int
        let title: String
        let url: String
        let headRefName: String
        let baseRefName: String
        let isDraft: Bool
        let reviewDecision: String?
        let commits: Nodes<Commit>

        var mendPR: MendPR {
            MendPR(number: number, title: title, url: url, head: headRefName, base: baseRefName,
                   ci: GitHubGraphQLPulls.ci(commits.nodes.last?.commit.statusCheckRollup?.state),
                   review: reviewDecision ?? "", draft: isDraft)
        }
    }
}
