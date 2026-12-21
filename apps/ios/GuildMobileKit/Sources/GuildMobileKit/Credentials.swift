import AgentKit
import Foundation
import Security

/// The two secrets the phone keeps. Both live only in the Keychain, never in UserDefaults.
public enum SecretKey: String, CaseIterable, Sendable {
    /// The person's GitHub token, from the device flow or pasted.
    case githubToken = "github-token"
    /// The token the Mac handed out at pairing.
    case deviceToken = "device-token"
}

/// Where the secrets are kept. The app uses the Keychain; tests use a dictionary.
public protocol SecretStore {
    func secret(_ key: SecretKey) -> String?
    func setSecret(_ value: String, _ key: SecretKey) throws
    func removeSecret(_ key: SecretKey)
}

/// The secrets as Keychain generic passwords, readable only on this phone once it has been
/// unlocked after a restart.
public struct KeychainStore: SecretStore {
    public let service: String

    public init(service: String = "dev.guild.mobile") { self.service = service }

    public struct Failure: Error, LocalizedError {
        public let status: OSStatus
        public var errorDescription: String? { "The phone couldn't save your sign-in (Keychain error \(status))." }
    }

    public func secret(_ key: SecretKey) -> String? {
        var query = self.query(key)
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var item: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &item) == errSecSuccess, let data = item as? Data else { return nil }
        return String(data: data, encoding: .utf8)
    }

    public func setSecret(_ value: String, _ key: SecretKey) throws {
        let data = Data(value.utf8)
        let update: [String: Any] = [kSecValueData as String: data]
        var status = SecItemUpdate(query(key) as CFDictionary, update as CFDictionary)
        if status == errSecItemNotFound {
            var add = query(key)
            add[kSecValueData as String] = data
            add[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            status = SecItemAdd(add as CFDictionary, nil)
        }
        guard status == errSecSuccess else { throw Failure(status: status) }
    }

    public func removeSecret(_ key: SecretKey) {
        SecItemDelete(query(key) as CFDictionary)
    }

    private func query(_ key: SecretKey) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
         kSecAttrAccount as String: key.rawValue]
    }
}

/// The Mac this phone is paired with: where to find it and the certificate to expect. None of it
/// is secret, so it is kept in UserDefaults; the device token is kept apart, in the Keychain.
public struct PairedMac: Codable, Equatable, Sendable {
    public var hosts: [String]
    public var port: Int
    /// The pinned certificate's SHA-256, as 64 lowercase hex characters.
    public var fingerprint: String
    public var deviceID: String
    /// The GitHub account the Mac paired this phone to.
    public var githubLogin: String

    public init(hosts: [String], port: Int, fingerprint: String, deviceID: String, githubLogin: String) {
        self.hosts = hosts
        self.port = port
        self.fingerprint = fingerprint
        self.deviceID = deviceID
        self.githubLogin = githubLogin
    }
}

/// A complete pairing: the Mac and the device token it gave this phone.
public struct Pairing: Equatable, Sendable {
    public let mac: PairedMac
    public let deviceToken: String
}

extension Pairing: SecretRedacting {
    public var redactedFields: [(String, Any)] { [("mac", mac), ("deviceToken", redacted(deviceToken))] }
}

/// Reads and writes the GitHub sign-in and the pairing. It holds no secret itself: every read
/// goes to the store.
public final class CredentialStore {
    private let secrets: any SecretStore
    private let defaults: UserDefaults

    /// The UserDefaults key of the paired Mac.
    static let pairedMacKey = "guild.pairedMac"

    public init(secrets: any SecretStore, defaults: UserDefaults) {
        self.secrets = secrets
        self.defaults = defaults
    }

    /// The GitHub token, or nil until the person signs in.
    public var githubToken: String? { nonEmpty(secrets.secret(.githubToken)) }

    public func saveGitHubToken(_ token: String) throws { try secrets.setSecret(token, .githubToken) }

    public func forgetGitHubToken() { secrets.removeSecret(.githubToken) }

    /// The pairing, or nil until the phone pairs (or when half of it is missing).
    public var pairing: Pairing? {
        guard let data = defaults.data(forKey: Self.pairedMacKey),
              let mac = try? JSONDecoder().decode(PairedMac.self, from: data),
              let token = nonEmpty(secrets.secret(.deviceToken))
        else { return nil }
        return Pairing(mac: mac, deviceToken: token)
    }

    public func savePairing(_ mac: PairedMac, deviceToken: String) throws {
        try secrets.setSecret(deviceToken, .deviceToken)
        defaults.set(try JSONEncoder().encode(mac), forKey: Self.pairedMacKey)
    }

    public func forgetPairing() {
        secrets.removeSecret(.deviceToken)
        defaults.removeObject(forKey: Self.pairedMacKey)
    }

    private func nonEmpty(_ text: String?) -> String? { text?.isEmpty == false ? text : nil }
}

extension CredentialStore: SecretRedacting {
    /// Only whether each part is there; the secrets store's own fields are never shown.
    public var redactedFields: [(String, Any)] {
        [("githubToken", redacted(githubToken ?? "")), ("pairing", pairing as Any)]
    }
}
