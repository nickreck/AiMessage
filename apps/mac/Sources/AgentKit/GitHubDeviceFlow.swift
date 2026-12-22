import Foundation

/// The code GitHub hands out at the start of a device-flow sign-in.
public struct GitHubDeviceCode: Decodable, Equatable, Sendable {
    /// The secret the app polls with. Never shown.
    public let deviceCode: String
    /// The code the person types on GitHub's page.
    public let userCode: String
    /// GitHub's page for entering userCode.
    public let verificationURI: URL
    /// Seconds until the codes expire.
    public let expiresIn: Int
    /// The fewest seconds to wait between polls.
    public let interval: Int

    public init(deviceCode: String, userCode: String, verificationURI: URL, expiresIn: Int, interval: Int) {
        self.deviceCode = deviceCode
        self.userCode = userCode
        self.verificationURI = verificationURI
        self.expiresIn = expiresIn
        self.interval = interval
    }

    enum CodingKeys: String, CodingKey {
        case deviceCode = "device_code"
        case userCode = "user_code"
        case verificationURI = "verification_uri"
        case expiresIn = "expires_in"
        case interval
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        deviceCode = try c.decode(String.self, forKey: .deviceCode)
        userCode = try c.decode(String.self, forKey: .userCode)
        verificationURI = try c.decode(URL.self, forKey: .verificationURI)
        expiresIn = try c.decode(Int.self, forKey: .expiresIn)
        // RFC 8628 makes the interval optional, with 5 seconds when it is left out.
        interval = max(try c.lenient(.interval, 5), 1)
    }
}

/// Why a device-flow sign-in ended without a token.
public enum GitHubSignInError: Error, Equatable, LocalizedError {
    /// The code expired before the person approved it.
    case expired
    /// The person cancelled on GitHub's page.
    case denied
    /// GitHub refused the refresh token: it expired or was revoked, so the person signs in again.
    case refreshRejected
    /// GitHub refused the request, with its reason.
    case failed(String)

    public var errorDescription: String? {
        switch self {
        case .expired: return "The sign-in code expired. Start again."
        case .denied: return "Sign-in was cancelled on GitHub."
        case .refreshRejected: return "Your GitHub sign-in has ended. Sign in again."
        case .failed(let reason): return "GitHub sign-in didn't work: \(reason)"
        }
    }
}

/// A GitHub App user token and what renews it. GitHub Apps that expire user tokens hand out an
/// access token good for 8 hours and a refresh token good for 6 months; refresh(_:) trades the
/// refresh token for a new pair. Codable, so the apps can keep it in the Keychain.
public struct GitHubTokens: Codable, Equatable, Sendable {
    public var accessToken: String
    /// Empty when the App does not expire tokens.
    public var refreshToken: String
    /// When the access token stops working; nil when it does not expire.
    public var expiresAt: Date?
    /// When the refresh token stops working; nil when GitHub did not say.
    public var refreshTokenExpiresAt: Date?

    /// How long before the access token expires it counts as due for a refresh, so a call made
    /// just before the end does not fail on the way.
    public static let refreshMargin: TimeInterval = 5 * 60

    public init(accessToken: String, refreshToken: String = "", expiresAt: Date? = nil, refreshTokenExpiresAt: Date? = nil) {
        self.accessToken = accessToken
        self.refreshToken = refreshToken
        self.expiresAt = expiresAt
        self.refreshTokenExpiresAt = refreshTokenExpiresAt
    }

    /// Whether the access token should be refreshed before it is used at now.
    public func needsRefresh(at now: Date) -> Bool {
        guard let expiresAt else { return false }
        return now >= expiresAt.addingTimeInterval(-Self.refreshMargin)
    }

    /// The tokens in a token answer from GitHub, or nil when it holds no access token.
    init?(reply: JSON, now: Date) {
        let token = reply.str("access_token")
        guard !token.isEmpty else { return nil }
        func at(_ key: String) -> Date? { reply.int(key).flatMap { $0 > 0 ? now.addingTimeInterval(TimeInterval($0)) : nil } }
        self.init(accessToken: token, refreshToken: reply.str("refresh_token"), expiresAt: at("expires_in"),
                  refreshTokenExpiresAt: at("refresh_token_expires_in"))
    }
}

/// Signs in with GitHub's device flow for the Guild GitHub App: GitHub shows the person a page to
/// enter a short code, and the app polls until they approve it. The app needs only the App's
/// client id, which is public; device-flow tokens need no client secret, to start or to refresh.
public struct GitHubDeviceFlow: Sendable {
    public let clientID: String
    private let baseURL: URL
    private let session: URLSession
    private let wait: @Sendable (Duration) async throws -> Void
    private let now: @Sendable () -> Date

    static let grantType = "urn:ietf:params:oauth:grant-type:device_code"
    static let refreshGrantType = "refresh_token"
    /// The extra wait GitHub asks for with slow_down.
    static let slowDownStep = 5

    public init(clientID: String) {
        self.init(clientID: clientID, baseURL: URL(string: "https://github.com")!, session: .shared,
                  wait: { try await Task.sleep(for: $0) }, now: { Date() })
    }

    /// Takes GitHub's address, the URLSession, the wait between polls and the clock, for tests.
    init(clientID: String, baseURL: URL, session: URLSession, wait: @escaping @Sendable (Duration) async throws -> Void,
         now: @escaping @Sendable () -> Date = { Date() }) {
        self.clientID = clientID
        self.baseURL = baseURL
        self.session = session
        self.wait = wait
        self.now = now
    }

    /// Asks GitHub for a code for the person to enter at its verificationURI.
    public func start() async throws -> GitHubDeviceCode {
        let data = try await post("login/device/code", [("client_id", clientID)])
        do {
            return try JSONDecoder().decode(GitHubDeviceCode.self, from: data)
        } catch {
            // GitHub sends some refusals, such as device_flow_disabled, as a 200.
            throw GitHubSignInError.failed(Self.reason((try? JSONSerialization.jsonObject(with: data)) as? JSON ?? [:]))
        }
    }

    /// Polls GitHub, at the interval it asks for, until the person approves the code, and
    /// returns their tokens. Cancelling the task stops it.
    public func tokens(for code: GitHubDeviceCode) async throws -> GitHubTokens {
        var interval = code.interval
        var waited = 0
        while true {
            try await wait(.seconds(interval))
            waited += interval
            let data = try await post("login/oauth/access_token", [
                ("client_id", clientID), ("device_code", code.deviceCode), ("grant_type", Self.grantType),
            ])
            let reply = (try? JSONSerialization.jsonObject(with: data)) as? JSON ?? [:]
            if let tokens = GitHubTokens(reply: reply, now: now()) { return tokens }
            switch reply.str("error") {
            case "authorization_pending":
                break
            case "slow_down":
                interval = max(interval + Self.slowDownStep, Int(reply.int("interval") ?? 0))
            case "expired_token":
                throw GitHubSignInError.expired
            case "access_denied":
                throw GitHubSignInError.denied
            default:
                throw GitHubSignInError.failed(Self.reason(reply))
            }
            if waited >= code.expiresIn { throw GitHubSignInError.expired }
        }
    }

    /// Trades a refresh token for new tokens. GitHub hands out a new refresh token with them; the
    /// old one stops working.
    public func refresh(_ refreshToken: String) async throws -> GitHubTokens {
        let data = try await post("login/oauth/access_token", [
            ("client_id", clientID), ("grant_type", Self.refreshGrantType), ("refresh_token", refreshToken),
        ])
        let reply = (try? JSONSerialization.jsonObject(with: data)) as? JSON ?? [:]
        if let tokens = GitHubTokens(reply: reply, now: now()) { return tokens }
        if reply.str("error") == "bad_refresh_token" { throw GitHubSignInError.refreshRejected }
        throw GitHubSignInError.failed(Self.reason(reply))
    }

    /// Posts a form and returns the body of a 200; GitHub sends its OAuth errors as 200s too.
    private func post(_ path: String, _ form: [(String, String)]) async throws -> Data {
        var request = URLRequest(url: baseURL.appending(path: path))
        request.httpMethod = "POST"
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue("application/x-www-form-urlencoded", forHTTPHeaderField: "Content-Type")
        request.httpBody = Data(Self.formEncoded(form).utf8)
        let data: Data, response: URLResponse
        do {
            (data, response) = try await session.data(for: request)
        } catch let error as URLError where error.code == .cancelled && Task.isCancelled {
            // URLSession reports a cancelled task as its own error; callers expect the task's.
            throw CancellationError()
        }
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard status == 200 else {
            let reply = (try? JSONSerialization.jsonObject(with: data)) as? JSON ?? [:]
            throw GitHubSignInError.failed(reply.isEmpty ? "GitHub answered with status \(status)." : Self.reason(reply))
        }
        return data
    }

    private static func reason(_ reply: JSON) -> String {
        let description = reply.str("error_description")
        if !description.isEmpty { return description }
        let error = reply.str("error")
        return error.isEmpty ? "GitHub sent an unexpected answer." : error
    }

    /// application/x-www-form-urlencoded, escaping everything but the unreserved characters.
    static func formEncoded(_ form: [(String, String)]) -> String {
        let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
        func escape(_ text: String) -> String { text.addingPercentEncoding(withAllowedCharacters: unreserved) ?? "" }
        return form.map { "\(escape($0.0))=\(escape($0.1))" }.joined(separator: "&")
    }
}

extension GitHubDeviceCode: SecretRedacting {
    /// The user code is shown on screen anyway; the device code is what the app polls with.
    public var redactedFields: [(String, Any)] {
        [("deviceCode", redacted(deviceCode)), ("userCode", userCode), ("verificationURI", verificationURI),
         ("expiresIn", expiresIn), ("interval", interval)]
    }
}

extension GitHubTokens: SecretRedacting {
    public var redactedFields: [(String, Any)] {
        [("accessToken", redacted(accessToken)), ("refreshToken", redacted(refreshToken)),
         ("expiresAt", expiresAt as Any), ("refreshTokenExpiresAt", refreshTokenExpiresAt as Any)]
    }
}
