import AgentKit
import Foundation
import os
import Security

/// The secrets the phone keeps. They live only in the Keychain, never in UserDefaults.
public enum SecretKey: String, CaseIterable, Sendable {
    /// The GitHub App sign-in: the access token, the refresh token and when each expires, as
    /// one JSON item, so a refresh replaces both tokens at once.
    case githubTokens = "github-tokens"
    /// This phone's own id, made once: the device id its presence names.
    case phoneID = "phone-id"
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

/// Reads and writes the sign-in: the GitHub tokens in the Keychain, and the cloud's address and
/// the repos added by hand in UserDefaults, as neither is secret. It holds nothing itself: every
/// read goes to the stores.
public final class CredentialStore {
    private let secrets: any SecretStore
    private let defaults: UserDefaults
    /// The phone id once read or made, so every read in a run agrees.
    private var knownPhoneID: String?
    private static let log = Logger(subsystem: "dev.guild.mobile", category: "credentials")

    /// The UserDefaults keys.
    static let cloudURLKey = "guild.cloudURL"
    static let addedReposKey = "guild.addedRepos"

    public init(secrets: any SecretStore, defaults: UserDefaults) {
        self.secrets = secrets
        self.defaults = defaults
    }

    /// The GitHub tokens, or nil until the person signs in (or when what is stored is unreadable).
    public var tokens: GitHubTokens? {
        guard let text = secrets.secret(.githubTokens),
              let tokens = try? JSONDecoder().decode(GitHubTokens.self, from: Data(text.utf8)),
              !tokens.accessToken.isEmpty
        else { return nil }
        return tokens
    }

    public func saveTokens(_ tokens: GitHubTokens) throws {
        try secrets.setSecret(String(decoding: try JSONEncoder().encode(tokens), as: UTF8.self), .githubTokens)
    }

    /// Forgets the tokens only, as when GitHub ends the sign-in: the cloud's address stays, so
    /// signing in again needs no retyping.
    public func forgetTokens() { secrets.removeSecret(.githubTokens) }

    /// This phone's id, read from the Keychain or made and kept there the first time it is asked
    /// for, then the same for the rest of the run. It outlives signing out, as it names the phone, not
    /// the person. When the Keychain cannot keep it, the failure is logged and the next launch makes
    /// a new one.
    public var phoneID: String {
        if let knownPhoneID { return knownPhoneID }
        let id = secrets.secret(.phoneID).flatMap { $0.isEmpty ? nil : $0 } ?? makePhoneID()
        knownPhoneID = id
        return id
    }

    private func makePhoneID() -> String {
        let id = UUID().uuidString.lowercased()
        do {
            try secrets.setSecret(id, .phoneID)
        } catch {
            Self.log.error("The phone id could not be kept, so the next launch makes a new one: \(error.localizedDescription, privacy: .public)")
        }
        return id
    }

    /// The Guild cloud's address, or nil until the person enters one.
    public var cloudURL: URL? {
        defaults.string(forKey: Self.cloudURLKey).flatMap(CloudClient.address)
    }

    public func saveCloudURL(_ url: URL) { defaults.set(url.absoluteString, forKey: Self.cloudURLKey) }

    /// The repos the person added by hand, beyond those their Macs sync.
    public var addedRepos: [CloudRepo] {
        (defaults.stringArray(forKey: Self.addedReposKey) ?? []).compactMap(CloudRepo.init)
    }

    public func saveAddedRepos(_ repos: [CloudRepo]) {
        defaults.set(repos.map(\.slug), forKey: Self.addedReposKey)
    }

    /// Forgets everything: the tokens, the cloud's address and the added repos.
    public func signOut() {
        forgetTokens()
        defaults.removeObject(forKey: Self.cloudURLKey)
        defaults.removeObject(forKey: Self.addedReposKey)
    }
}

extension CredentialStore: SecretRedacting {
    /// Whether the tokens are there, never what they are.
    public var redactedFields: [(String, Any)] {
        [("tokens", tokens as Any), ("cloudURL", cloudURL as Any)]
    }
}
