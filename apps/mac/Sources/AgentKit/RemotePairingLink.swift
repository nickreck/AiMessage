import Foundation

/// A guild://pair link from the Mac's "Pair a phone" QR code:
/// guild://pair?v=1&code=…&fp=…&port=…&h=host1,host2
public struct PairingLink: Equatable, Sendable {
    /// The one-time pairing code.
    public let code: String
    /// The pinned certificate's SHA-256, as 64 lowercase hex characters.
    public let fingerprint: String
    public let port: Int
    /// The Mac's addresses, in the order to try them.
    public let hosts: [String]

    /// Why a link is not a usable pairing link.
    public enum Invalid: Error, Equatable, LocalizedError {
        case notPairingLink
        case unsupportedVersion
        case missingCode
        case missingFingerprint
        case badFingerprint
        case badPort
        case noHosts

        public var errorDescription: String? {
            switch self {
            case .notPairingLink: return "This isn't a Guild pairing link."
            case .unsupportedVersion: return "This pairing link is from a different version of Guild. Update the app."
            case .missingCode, .missingFingerprint, .badFingerprint, .badPort, .noHosts:
                return "This pairing link is incomplete. Make a new one on your Mac."
            }
        }
    }

    public init(_ text: String) throws(Invalid) {
        guard let parts = URLComponents(string: text.trimmingCharacters(in: .whitespacesAndNewlines)),
              parts.scheme?.lowercased() == "guild", parts.host?.lowercased() == "pair"
        else { throw .notPairingLink }
        var query: [String: String] = [:]
        for item in parts.queryItems ?? [] where query[item.name] == nil {
            query[item.name] = item.value?.trimmingCharacters(in: .whitespaces) ?? ""
        }
        guard query["v"] == "1" else { throw .unsupportedVersion }
        guard let code = query["code"], !code.isEmpty else { throw .missingCode }
        guard let fp = query["fp"]?.lowercased(), !fp.isEmpty else { throw .missingFingerprint }
        guard Self.isFingerprint(fp) else { throw .badFingerprint }
        guard let port = query["port"].flatMap(Int.init), (1...65535).contains(port) else { throw .badPort }
        let hosts = (query["h"] ?? "").split(separator: ",")
            .map { $0.trimmingCharacters(in: .whitespaces) }
            .filter { !$0.isEmpty }
        guard !hosts.isEmpty else { throw .noHosts }
        self.code = code
        self.fingerprint = fp
        self.port = port
        self.hosts = hosts
    }

    /// Whether text is a SHA-256 in the form the daemon sends: 64 lowercase hex characters.
    static func isFingerprint(_ text: String) -> Bool {
        text.utf8.count == 64 && text.utf8.allSatisfy { (48...57).contains($0) || (97...102).contains($0) }
    }
}

extension PairingLink: SecretRedacting {
    public var redactedFields: [(String, Any)] {
        [("code", redacted(code)), ("fingerprint", fingerprint), ("port", port), ("hosts", hosts)]
    }
}
