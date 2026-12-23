import AgentKit
import Foundation
import XCTest
@testable import GuildMobileKit

/// GitHub's answers, as a transport that records each request; no network.
private final class StubTransport: @unchecked Sendable {
    private let lock = NSLock()
    private var seen: [URLRequest] = []
    private let answer: Result<(Data, URLResponse), Error>

    init(status: Int, headers: [String: String] = [:], json: Any) {
        let response = HTTPURLResponse(url: GitHubGraphQLPulls.endpoint, statusCode: status, httpVersion: "HTTP/1.1",
                                       headerFields: headers)!
        answer = .success((try! JSONSerialization.data(withJSONObject: json), response))
    }

    init(status: Int, text: String) {
        let response = HTTPURLResponse(url: GitHubGraphQLPulls.endpoint, statusCode: status, httpVersion: "HTTP/1.1",
                                       headerFields: [:])!
        answer = .success((Data(text.utf8), response))
    }

    init(failing error: Error) { answer = .failure(error) }

    var requests: [URLRequest] { lock.withLock { seen } }

    var pulls: GitHubGraphQLPulls {
        GitHubGraphQLPulls { [self] request in
            lock.withLock { seen.append(request) }
            return try answer.get()
        }
    }
}

final class GitHubPullsTests: XCTestCase {
    /// A pull request node as GitHub's GraphQL API returns it; rollup nil means no checks at all.
    private func node(_ number: Int, title: String = "Fix it", head: String = "fix", draft: Bool = false,
                      review: String? = nil, rollup: String? = nil, commits: Bool = true) -> [String: Any] {
        let commit: [String: Any] = ["commit": ["statusCheckRollup": rollup.map { ["state": $0] as Any } ?? NSNull()]]
        return ["number": number, "title": title, "url": "https://github.com/octo/shop/pull/\(number)",
                "headRefName": head, "baseRefName": "main", "isDraft": draft, "reviewDecision": review ?? NSNull(),
                "commits": ["nodes": commits ? [commit] : []]]
    }

    private func listing(_ nodes: [[String: Any]]) -> [String: Any] {
        ["data": ["repository": ["pullRequests": ["nodes": nodes]]]]
    }

    private func failure(_ type: String, _ message: String) -> [String: Any] {
        ["data": ["repository": NSNull()], "errors": [["type": type, "message": message]]]
    }

    private func thrown(by transport: StubTransport) async -> Error? {
        do {
            _ = try await transport.pulls.openPulls(in: Samples.shop, token: "ghu_x")
            return nil
        } catch {
            return error
        }
    }

    func testItAsksGitHubsGraphQLAPIForTheOpenPullRequestsWithTheSignInToken() async throws {
        let transport = StubTransport(status: 200, json: listing([]))
        _ = try await transport.pulls.openPulls(in: CloudRepo("Octo/Shop")!, token: "ghu_secret")

        let request = try XCTUnwrap(transport.requests.first)
        XCTAssertEqual(transport.requests.count, 1)
        XCTAssertEqual(request.url, URL(string: "https://api.github.com/graphql"), "the token goes to api.github.com only")
        XCTAssertEqual(request.httpMethod, "POST")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer ghu_secret")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Content-Type"), "application/json")

        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: try XCTUnwrap(request.httpBody)) as? [String: Any])
        XCTAssertEqual(body["variables"] as? [String: AnyHashable], ["owner": "octo", "name": "shop", "limit": 100],
                       "as many as the Mac lists")
        let query = try XCTUnwrap(body["query"] as? String)
        for field in ["repository(owner: $owner, name: $name)", "pullRequests(states: OPEN, first: $limit",
                      "number", "title", "url", "headRefName", "baseRefName", "isDraft", "reviewDecision",
                      "commits(last: 1)", "statusCheckRollup { state }"] {
            XCTAssertTrue(query.contains(field), "the query asks for \(field)")
        }
    }

    func testItMapsGitHubsStateOntoTheMacsWords() async throws {
        let transport = StubTransport(status: 200, json: listing([
            node(10, title: "Draft work", head: "wip", draft: true, rollup: "SUCCESS"),
            node(14, title: "Red", head: "red", review: "REVIEW_REQUIRED", rollup: "FAILURE"),
            node(13, title: "Running", head: "run", rollup: "PENDING"),
            node(12, title: "Ready", head: "ok", review: "APPROVED", rollup: "SUCCESS"),
            node(11, title: "Asked", head: "ask", review: "CHANGES_REQUESTED", rollup: "SUCCESS"),
            node(9, title: "Errored", head: "err", rollup: "ERROR"),
            node(8, title: "Expected", head: "exp", rollup: "EXPECTED"),
            node(7, title: "Unchecked", head: "none"),
            node(6, title: "No commits", head: "empty", commits: false),
        ]))
        let prs = try await transport.pulls.openPulls(in: Samples.shop, token: "ghu_x")

        XCTAssertEqual(prs.map(\.number), [14, 13, 12, 11, 10, 9, 8, 7, 6], "newest first, as the Mac sorts them")
        XCTAssertEqual(prs.first, MendPR(number: 14, title: "Red", url: "https://github.com/octo/shop/pull/14", head: "red",
                                         base: "main", ci: "failing", review: "REVIEW_REQUIRED", draft: false))
        XCTAssertEqual(prs.map(\.ci), ["failing", "pending", "passing", "passing", "passing", "failing", "pending", "none", "none"])
        XCTAssertEqual(prs.map(\.review), ["REVIEW_REQUIRED", "", "APPROVED", "CHANGES_REQUESTED", "", "", "", "", ""],
                       "no decision reads as the empty string, as gh gives it")
        XCTAssertEqual(prs.map { MendStatus.status(ci: $0.ci, review: $0.review, draft: $0.draft) }, [
            "CI failing · Waiting for review", "Checks running", "All green · Approved", "Checks pass · Changes requested",
            "Draft · All green", "CI failing", "Checks running", "No checks", "No checks",
        ])
    }

    func testAPrivateOrMissingRepoSaysThePhoneReadsPublicReposOnly() async {
        let error = await thrown(by: StubTransport(status: 200, json: failure("NOT_FOUND", "Could not resolve to a Repository")))
        XCTAssertEqual(error as? GitHubPullsError, .noAccess)
        let forbidden = await thrown(by: StubTransport(status: 200, json: failure("FORBIDDEN", "Resource protected")))
        XCTAssertEqual(forbidden as? GitHubPullsError, .noAccess)
        let empty = await thrown(by: StubTransport(status: 200, json: ["data": ["repository": NSNull()]]))
        XCTAssertEqual(empty as? GitHubPullsError, .noAccess, "no repository and no reason")
        XCTAssertEqual(GitHubPullsError.noAccess.errorDescription,
                       "GitHub doesn't show this repo to the phone. The phone reads pull requests of public repos only; use Mend a PR on your Mac for a private one.")
    }

    func testARateLimitSaysWhenToTryAgainWhenGitHubSaysSo() async {
        let reset = Date(timeIntervalSince1970: 1_800_000_000)
        let graphQL = await thrown(by: StubTransport(status: 200, headers: ["x-ratelimit-reset": "1800000000"],
                                                    json: failure("RATE_LIMITED", "API rate limit exceeded")))
        XCTAssertEqual(graphQL as? GitHubPullsError, .rateLimited(until: reset))
        let rest = await thrown(by: StubTransport(status: 403, headers: ["x-ratelimit-remaining": "0", "x-ratelimit-reset": "1800000000"],
                                                 json: ["message": "API rate limit exceeded"]))
        XCTAssertEqual(rest as? GitHubPullsError, .rateLimited(until: reset))
        let unsaid = await thrown(by: StubTransport(status: 429, json: ["message": "Too many requests"]))
        XCTAssertEqual(unsaid as? GitHubPullsError, .rateLimited(until: nil))

        XCTAssertEqual(GitHubPullsError.rateLimited(until: reset).errorDescription,
                       "GitHub has had too many requests from your account. Try again after \(reset.formatted(date: .omitted, time: .shortened)).")
        XCTAssertEqual(GitHubPullsError.rateLimited(until: nil).errorDescription,
                       "GitHub has had too many requests from your account. Try again in a few minutes.")
    }

    func testAForbiddenAnswerWithRequestsLeftIsNoRateLimit() async {
        let error = await thrown(by: StubTransport(status: 403, headers: ["x-ratelimit-remaining": "4999"],
                                                  json: ["message": "Resource not accessible by integration"]))
        XCTAssertEqual(error as? GitHubPullsError, .failed("Resource not accessible by integration"))
    }

    func testNoInternetSaysThePhoneIsOffline() async {
        for code in [URLError.Code.notConnectedToInternet, .networkConnectionLost, .timedOut, .cannotFindHost] {
            let error = await thrown(by: StubTransport(failing: URLError(code)))
            XCTAssertEqual(error as? GitHubPullsError, .offline, "\(code)")
        }
        XCTAssertEqual(GitHubPullsError.offline.errorDescription, "The phone is offline. Connect to the internet and try again.")
    }

    func testARefusedSignInSaysToSignInAgain() async {
        let error = await thrown(by: StubTransport(status: 401, json: ["message": "Bad credentials"]))
        XCTAssertEqual(error as? GitHubPullsError, .signInAgain)
        XCTAssertEqual(GitHubPullsError.signInAgain.errorDescription, "GitHub didn't accept your sign-in. Sign out and sign in again.")
    }

    func testOtherFailuresCarryGitHubsWords() async {
        let graphQL = await thrown(by: StubTransport(status: 200, json: failure("INTERNAL", "Something went wrong")))
        XCTAssertEqual(graphQL as? GitHubPullsError, .failed("Something went wrong"))
        let status = await thrown(by: StubTransport(status: 502, text: "<html>Bad gateway</html>"))
        XCTAssertEqual(status as? GitHubPullsError, .failed("GitHub answered with status 502."))
        let unreadable = await thrown(by: StubTransport(status: 200, text: "not json"))
        XCTAssertEqual(unreadable as? GitHubPullsError, .failed("GitHub sent an answer the phone couldn't read."))
        let network = URLError(.badServerResponse)
        let other = await thrown(by: StubTransport(failing: network))
        XCTAssertEqual(other as? GitHubPullsError, .failed(network.localizedDescription))
        XCTAssertEqual(GitHubPullsError.failed("Something went wrong").errorDescription,
                       "Couldn't read pull requests from GitHub: Something went wrong", "the Mac's words")
    }

    func testACancelledReadIsACancellationNotAnError() async {
        let error = await thrown(by: StubTransport(failing: URLError(.cancelled)))
        XCTAssertTrue(error is CancellationError, "\(String(describing: error))")
    }
}
