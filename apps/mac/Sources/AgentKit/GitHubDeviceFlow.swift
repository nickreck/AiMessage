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
    /// GitHub refused the request, with its reason.
    case failed(String)

    public var errorDescription: String? {
        switch self {
        case .expired: return "The sign-in code expired. Start again."
        case .denied: return "Sign-in was cancelled on GitHub."
        case .failed(let reason): return "GitHub sign-in didn't work: \(reason)"
        }
    }
}

/// Signs in with GitHub's OAuth device flow: GitHub shows the person a page to enter a short
/// code, and the app polls until they approve it. The app needs only the OAuth App's client id,
/// which is public, and asks for no scopes: the token only has to prove who the person is.
public struct GitHubDeviceFlow: Sendable {
    public let clientID: String
    private let baseURL: URL
    private let session: URLSession
    private let wait: @Sendable (Duration) async throws -> Void

    static let grantType = "urn:ietf:params:oauth:grant-type:device_code"
    /// The extra wait GitHub asks for with slow_down.
    static let slowDownStep = 5

    public init(clientID: String) {
        self.init(clientID: clientID, baseURL: URL(string: "https://github.com")!, session: .shared,
                  wait: { try await Task.sleep(for: $0) })
    }

    /// Takes GitHub's address, the URLSession and the wait between polls, for tests.
    init(clientID: String, baseURL: URL, session: URLSession, wait: @escaping @Sendable (Duration) async throws -> Void) {
        self.clientID = clientID
        self.baseURL = baseURL
        self.session = session
        self.wait = wait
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
    /// returns their GitHub token. Cancelling the task stops it.
    public func token(for code: GitHubDeviceCode) async throws -> String {
        var interval = code.interval
        var waited = 0
        while true {
            try await wait(.seconds(interval))
            waited += interval
            let data = try await post("login/oauth/access_token", [
                ("client_id", clientID), ("device_code", code.deviceCode), ("grant_type", Self.grantType),
            ])
            let reply = (try? JSONSerialization.jsonObject(with: data)) as? JSON ?? [:]
            let token = reply.str("access_token")
            if !token.isEmpty { return token }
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
