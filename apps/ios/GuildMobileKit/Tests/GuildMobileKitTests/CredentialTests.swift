import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class CredentialTests: XCTestCase {
    func testHalfAPairingIsNoPairing() throws {
        let secrets = MemorySecrets()
        let credentials = CredentialStore(secrets: secrets, defaults: isolatedDefaults(self))
        try credentials.savePairing(GuildAppTests.mac, deviceToken: "device-secret")
        XCTAssertEqual(credentials.pairing, Pairing(mac: GuildAppTests.mac, deviceToken: "device-secret"))

        secrets.removeSecret(.deviceToken)
        XCTAssertNil(credentials.pairing, "a paired Mac without its device token")
        try secrets.setSecret("", .deviceToken)
        XCTAssertNil(credentials.pairing, "an empty device token")
        try secrets.setSecret("", .githubToken)
        XCTAssertNil(credentials.githubToken, "an empty GitHub token")
    }

    /// The real Keychain, under a service no other test or app uses.
    func testTheKeychainKeepsReplacesAndForgetsASecret() throws {
        let keychain = KeychainStore(service: "dev.guild.mobile.tests.\(UUID().uuidString)")
        addTeardownBlock { SecretKey.allCases.forEach(keychain.removeSecret) }
        do {
            try keychain.setSecret("first", .githubToken)
        } catch let failure as KeychainStore.Failure where failure.status == errSecMissingEntitlement {
            throw XCTSkip("this test runner has no Keychain access")
        }
        XCTAssertEqual(keychain.secret(.githubToken), "first")
        try keychain.setSecret("second", .githubToken)
        XCTAssertEqual(keychain.secret(.githubToken), "second")
        XCTAssertNil(keychain.secret(.deviceToken))
        keychain.removeSecret(.githubToken)
        XCTAssertNil(keychain.secret(.githubToken))
    }

    func testNoTypeThatHoldsATokenPrintsIt() throws {
        let secrets = MemorySecrets()
        let credentials = CredentialStore(secrets: secrets, defaults: isolatedDefaults(self))
        try credentials.saveGitHubToken("gho_SECRET_github")
        try credentials.savePairing(GuildAppTests.mac, deviceToken: "SECRET_device")
        let signIn = SignInModel(flow: nil, credentials: credentials, notice: nil)
        signIn.pastedToken = "ghp_SECRET_pasted"
        let pair = PairModel(credentials: credentials, githubToken: "gho_SECRET_github", deviceName: "iPhone", notice: nil,
                             pair: { _, _, _ in fatalError("not pairing") })
        pair.linkText = samplePairingLink
        pair.reviewPastedLink()

        let holders: [Any] = [try XCTUnwrap(credentials.pairing), credentials, signIn, pair]
        for holder in holders {
            var dumped = ""
            dump(holder, to: &dumped)
            for text in [String(describing: holder), String(reflecting: holder), dumped] {
                for secret in ["SECRET", "PAIRCODE123"] {
                    XCTAssertFalse(text.contains(secret), "\(type(of: holder)) shows a secret: \(text)")
                }
                XCTAssertTrue(text.contains("<redacted>"), "\(type(of: holder)) says a secret is set: \(text)")
            }
        }
    }
}
