import Foundation

/// GET /v1/remote: whether the Mac lets paired phones in, and where it listens.
public struct RemoteStatus: Codable, Equatable, Sendable {
    public var enabled: Bool
    public var port: Int
    public var listening: Bool
    /// Why the listener is not running, e.g. the port is taken. Empty when it is fine.
    public var listenError: String
    /// The SHA-256 of the listener's certificate, as 64 lowercase hex characters.
    public var fingerprint: String
    public var hosts: [String]
    /// The GitHub logins a phone may sign in as.
    public var allowedLogins: [String]

    public init(enabled: Bool, port: Int, listening: Bool, listenError: String, fingerprint: String,
                hosts: [String], allowedLogins: [String]) {
        self.enabled = enabled
        self.port = port
        self.listening = listening
        self.listenError = listenError
        self.fingerprint = fingerprint
        self.hosts = hosts
        self.allowedLogins = allowedLogins
    }

    enum CodingKeys: String, CodingKey {
        case enabled, port, listening, fingerprint, hosts
        case listenError = "listen_error"
        case allowedLogins = "allowed_logins"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        enabled = try c.lenient(.enabled, false)
        port = try c.lenient(.port, 0)
        listening = try c.lenient(.listening, false)
        listenError = try c.lenient(.listenError, "")
        fingerprint = try c.lenient(.fingerprint, "")
        hosts = try c.lenient(.hosts, [])
        allowedLogins = try c.lenient(.allowedLogins, [])
    }
}

/// One entry of GET /v1/remote/devices: a phone that paired with this Mac.
public struct RemoteDevice: Codable, Equatable, Sendable, Identifiable {
    public var id: String
    public var name: String
    public var githubLogin: String
    public var createdAt: String
    /// Empty until the phone makes its first request.
    public var lastSeenAt: String
    /// Empty while the device may still connect.
    public var revokedAt: String

    public init(id: String, name: String, githubLogin: String, createdAt: String, lastSeenAt: String = "",
                revokedAt: String = "") {
        self.id = id
        self.name = name
        self.githubLogin = githubLogin
        self.createdAt = createdAt
        self.lastSeenAt = lastSeenAt
        self.revokedAt = revokedAt
    }

    enum CodingKeys: String, CodingKey {
        case id, name
        case githubLogin = "github_login"
        case createdAt = "created_at"
        case lastSeenAt = "last_seen_at"
        case revokedAt = "revoked_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.lenient(.name, "")
        githubLogin = try c.lenient(.githubLogin, "")
        createdAt = try c.lenient(.createdAt, "")
        lastSeenAt = try c.lenient(.lastSeenAt, "")
        revokedAt = try c.lenient(.revokedAt, "")
    }
}

/// POST /v1/remote/pairing: a one-time code for pairing a phone, and the link a QR code shows.
public struct RemotePairingCode: Codable, Equatable, Sendable {
    public var code: String
    public var expiresAt: String
    public var fingerprint: String
    public var port: Int
    public var hosts: [String]
    /// The guild://pair link that carries all of the above; PairingLink parses it.
    public var url: String

    public init(code: String, expiresAt: String, fingerprint: String, port: Int, hosts: [String], url: String) {
        self.code = code
        self.expiresAt = expiresAt
        self.fingerprint = fingerprint
        self.port = port
        self.hosts = hosts
        self.url = url
    }

    enum CodingKeys: String, CodingKey {
        case code, fingerprint, port, hosts, url
        case expiresAt = "expires_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        code = try c.decode(String.self, forKey: .code)
        expiresAt = try c.lenient(.expiresAt, "")
        fingerprint = try c.lenient(.fingerprint, "")
        port = try c.lenient(.port, 0)
        hosts = try c.lenient(.hosts, [])
        url = try c.lenient(.url, "")
    }
}

/// POST /v1/remote/pair: the phone's new device token, returned only this once.
public struct RemotePairResult: Codable, Equatable, Sendable {
    public var deviceID: String
    public var token: String
    public var githubLogin: String

    public init(deviceID: String, token: String, githubLogin: String) {
        self.deviceID = deviceID
        self.token = token
        self.githubLogin = githubLogin
    }

    enum CodingKeys: String, CodingKey {
        case token
        case deviceID = "device_id"
        case githubLogin = "github_login"
    }
}

extension KeyedDecodingContainer {
    /// The value under key, or fallback when the daemon left it out or sent null
    /// (Go's omitempty and nil slices). A value of the wrong type still fails.
    func lenient<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }
}

extension RemotePairingCode: SecretRedacting {
    /// The link carries the code too, so it is left out with it.
    public var redactedFields: [(String, Any)] {
        [("code", redacted(code)), ("expiresAt", expiresAt), ("fingerprint", fingerprint), ("port", port),
         ("hosts", hosts), ("url", redacted(url))]
    }
}

extension RemotePairResult: SecretRedacting {
    public var redactedFields: [(String, Any)] {
        [("deviceID", deviceID), ("githubLogin", githubLogin), ("token", redacted(token))]
    }
}
