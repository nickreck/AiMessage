import Foundation

/// Which of the two sign-ins a paired phone sends the daemon refused.
public enum RemoteAuthPart: String, Sendable, Equatable {
    /// The device token: the phone was never paired, or its pairing was revoked.
    case device
    /// The GitHub token: it expired, was revoked, or its login is no longer allowed.
    case github
}

/// The failures that only the remote listener produces. Every other failing status comes back
/// as DaemonError.http, as it does on the Mac.
public enum RemoteError: Error, Equatable, LocalizedError {
    /// 401: the daemon refused the device token or the GitHub token.
    case unauthorized(part: RemoteAuthPart)
    /// 503: the Mac could not ask GitHub whether the GitHub token is still good.
    case githubUnreachable
    /// 403 from pairing: the pairing code is wrong, expired or already used.
    case pairingCodeRejected
    /// None of the Mac's addresses answered (or none presented the pinned certificate).
    case unreachable(String)

    public var errorDescription: String? {
        switch self {
        case .unauthorized(.device): return "This phone was disconnected. Pair again."
        case .unauthorized(.github): return "Sign in with GitHub again."
        case .githubUnreachable: return "Your Mac can't reach GitHub right now."
        case .pairingCodeRejected: return "That pairing code didn't work. Make a new one on your Mac."
        case .unreachable: return "Can't reach your Mac."
        }
    }

    /// The error a remote response carries, or nil for a success. A 401 names the refused part
    /// in its `part` key; a missing or unknown part counts as the device.
    static func from(status: Int, body: Data) -> Error? {
        if (200..<300).contains(status) { return nil }
        let json = (try? JSONSerialization.jsonObject(with: body)) as? JSON ?? [:]
        switch (status, json.str("part")) {
        case (401, let part): return RemoteError.unauthorized(part: RemoteAuthPart(rawValue: part) ?? .device)
        case (403, "code"): return RemoteError.pairingCodeRejected
        case (503, _): return RemoteError.githubUnreachable
        default: return DaemonError.http(status, json.str("error"), body)
        }
    }

    // MARK: Events

    /// The event events() yields for this error, so a listener sees it in the same stream as
    /// "_disconnected". Only the auth errors have one; the others are retried silently.
    var event: Data? {
        switch self {
        case .unauthorized(let part): return Self.eventData(["error": "unauthorized", "part": part.rawValue])
        case .githubUnreachable: return Self.eventData(["error": "github_unreachable"])
        case .pairingCodeRejected, .unreachable: return nil
        }
    }

    /// The error a "_remote_error" event stands for, or nil for any other event.
    public init?(event: Data) {
        guard let json = (try? JSONSerialization.jsonObject(with: event)) as? JSON,
              json.str("type") == Self.eventType else { return nil }
        switch json.str("error") {
        case "unauthorized": self = .unauthorized(part: RemoteAuthPart(rawValue: json.str("part")) ?? .device)
        case "github_unreachable": self = .githubUnreachable
        default: return nil
        }
    }

    /// The event type of an error event in a remote events() stream.
    public static let eventType = "_remote_error"

    private static func eventData(_ fields: [String: String]) -> Data {
        var all = fields
        all["type"] = eventType
        return (try? JSONSerialization.data(withJSONObject: all, options: .sortedKeys)) ?? Data()
    }
}
