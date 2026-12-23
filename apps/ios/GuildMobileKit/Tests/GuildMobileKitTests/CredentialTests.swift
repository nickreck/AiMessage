import AgentKit
import XCTest
@testable import GuildMobileKit

/// Where the sign-in is kept, and how the link renews it.
@MainActor
final class CredentialTests: XCTestCase {
    func testTheTokensGoToTheKeychainAndTheAddressToUserDefaults() throws {
        let rig = Rig(self, signedIn: false)
        try rig.credentials.saveTokens(Samples.tokens)
        rig.credentials.saveCloudURL(Samples.cloudURL)

        XCTAssertEqual(rig.credentials.tokens, Samples.tokens)
        XCTAssertEqual(rig.credentials.cloudURL, Samples.cloudURL)
        let kept = try XCTUnwrap(rig.secrets.values[.githubTokens])
        XCTAssertTrue(kept.contains("ghu_old") && kept.contains("ghr_old"), "both tokens are in the Keychain item")
        XCTAssertEqual(rig.defaults.string(forKey: CredentialStore.cloudURLKey), Samples.cloudURL.absoluteString)
        let inDefaults = rig.defaults.dictionaryRepresentation().values.map { "\($0)" }.joined(separator: " ")
        XCTAssertFalse(inDefaults.contains("ghu_") || inDefaults.contains("ghr_"), "no token in UserDefaults: \(inDefaults)")
    }

    func testSigningOutClearsTheTokensTheAddressAndTheAddedRepos() throws {
        let rig = Rig(self)
        rig.credentials.saveAddedRepos([Samples.docs])
        rig.credentials.signOut()
        XCTAssertNil(rig.credentials.tokens)
        XCTAssertNil(rig.credentials.cloudURL)
        XCTAssertEqual(rig.credentials.addedRepos, [])
        XCTAssertTrue(rig.secrets.values.isEmpty, "nothing left in the Keychain")
        XCTAssertNil(rig.defaults.object(forKey: CredentialStore.cloudURLKey))
        XCTAssertNil(rig.defaults.object(forKey: CredentialStore.addedReposKey))
    }

    func testThePhoneIDIsMadeOnceAndKeptInTheKeychainPastSigningOut() throws {
        let rig = Rig(self)
        XCTAssertNil(rig.secrets.values[.phoneID])
        let id = rig.credentials.phoneID
        XCTAssertNotNil(UUID(uuidString: id), "a fresh id: \(id)")
        XCTAssertEqual(rig.secrets.values[.phoneID], id)
        XCTAssertEqual(rig.credentials.phoneID, id, "asked again, the same id")
        XCTAssertEqual(CredentialStore(secrets: rig.secrets, defaults: rig.defaults).phoneID, id, "and on the next launch")
        rig.credentials.signOut()
        XCTAssertEqual(rig.credentials.phoneID, id, "it names the phone, not the person")
        XCTAssertNil(rig.defaults.dictionaryRepresentation().values.first { "\($0)" == id }, "never in UserDefaults")
    }

    func testAPhoneIDTheKeychainCannotKeepStaysTheSameForTheRun() {
        let credentials = CredentialStore(secrets: RefusingSecrets(), defaults: isolatedDefaults(self))
        let id = credentials.phoneID
        XCTAssertNotNil(UUID(uuidString: id))
        XCTAssertEqual(credentials.phoneID, id, "every read in a run agrees")
    }

    func testForgettingTheTokensKeepsTheAddress() {
        let rig = Rig(self)
        rig.credentials.forgetTokens()
        XCTAssertNil(rig.credentials.tokens)
        XCTAssertEqual(rig.credentials.cloudURL, Samples.cloudURL)
    }

    func testUnreadableTokensOrAddressAreNoSignIn() throws {
        let rig = Rig(self, signedIn: false)
        try rig.secrets.setSecret("not json", .githubTokens)
        XCTAssertNil(rig.credentials.tokens)
        try rig.credentials.saveTokens(GitHubTokens(accessToken: ""))
        XCTAssertNil(rig.credentials.tokens, "an empty access token")
        rig.defaults.set("http://example.com", forKey: CredentialStore.cloudURLKey)
        XCTAssertNil(rig.credentials.cloudURL, "plain http is only for this device")
        rig.defaults.set(["octo/shop", "not a repo", "Octo/Docs"], forKey: CredentialStore.addedReposKey)
        XCTAssertEqual(rig.credentials.addedRepos, [Samples.shop, Samples.docs])
    }

    /// The real Keychain, under a service no other test or app uses.
    func testTheKeychainKeepsReplacesAndForgetsASecret() throws {
        let keychain = KeychainStore(service: "dev.guild.mobile.tests.\(UUID().uuidString)")
        addTeardownBlock { SecretKey.allCases.forEach(keychain.removeSecret) }
        do {
            try keychain.setSecret("first", .githubTokens)
        } catch let failure as KeychainStore.Failure where failure.status == errSecMissingEntitlement {
            throw XCTSkip("this test runner has no Keychain access")
        }
        XCTAssertEqual(keychain.secret(.githubTokens), "first")
        try keychain.setSecret("second", .githubTokens)
        XCTAssertEqual(keychain.secret(.githubTokens), "second")
        keychain.removeSecret(.githubTokens)
        XCTAssertNil(keychain.secret(.githubTokens))
    }

    func testNoTypeThatHoldsATokenPrintsIt() async throws {
        let rig = Rig(self, tokens: GitHubTokens(accessToken: "ghu_SECRET_access", refreshToken: "ghr_SECRET_refresh"))
        let link = rig.link()
        let client = try await link.client()
        let holders: [Any] = [rig.credentials, link, client, try XCTUnwrap(rig.credentials.tokens)]
        for holder in holders {
            var dumped = ""
            dump(holder, to: &dumped)
            for text in [String(describing: holder), String(reflecting: holder), dumped] {
                XCTAssertFalse(text.contains("SECRET"), "\(type(of: holder)) shows a secret: \(text)")
                XCTAssertTrue(text.contains("<redacted>"), "\(type(of: holder)) says a secret is set: \(text)")
            }
        }
    }

    // MARK: Renewing

    func testARefusedTokenIsRefreshedOnceAndTheCallMadeAgain() async throws {
        let rig = Rig(self)
        rig.cloud.refuse("ghu_old")
        rig.cloud.answerMachines([Samples.machine("m1", name: "Studio", repos: [Samples.shop])])
        let link = rig.link()

        let machines = try await link.call { try await $0.machines() }
        XCTAssertEqual(machines.map(\.machineID), ["m1"])
        XCTAssertEqual(rig.auth.refreshes, ["ghr_old"], "one refresh, with the stored refresh token")
        XCTAssertEqual(rig.cloud.calls, ["machines ghu_old", "machines ghu_new"])
        XCTAssertEqual(rig.credentials.tokens, Samples.freshTokens, "the new tokens are stored")
        XCTAssertTrue(rig.signedOut.isEmpty)

        _ = try await link.call { try await $0.machines() }
        XCTAssertEqual(rig.auth.refreshes.count, 1, "the new token goes on working")
    }

    func testCallsRefusedTogetherShareOneRefresh() async throws {
        let rig = Rig(self)
        rig.cloud.refuse("ghu_old")
        rig.auth.holdRefreshes()
        let link = rig.link()
        let first = Task { try await link.call { try await $0.machines() } }
        let second = Task { try await link.call { try await $0.machines() } }
        await eventually("both calls refused") { rig.cloud.calls.filter { $0 == "machines ghu_old" }.count == 2 }
        await eventually("the refresh asked") { rig.auth.refreshes.count == 1 }
        rig.auth.releaseRefreshes()
        _ = try await first.value
        _ = try await second.value
        XCTAssertEqual(rig.auth.refreshes, ["ghr_old"])
        XCTAssertEqual(rig.cloud.calls.filter { $0 == "machines ghu_new" }.count, 2)
    }

    func testATokenDueToExpireIsRefreshedBeforeTheCall() async throws {
        let rig = Rig(self)
        try rig.credentials.saveTokens(GitHubTokens(accessToken: "ghu_old", refreshToken: "ghr_old",
                                                    expiresAt: rig.now.addingTimeInterval(60)))
        _ = try await rig.link().call { try await $0.machines() }
        XCTAssertEqual(rig.auth.refreshes, ["ghr_old"])
        XCTAssertEqual(rig.cloud.calls, ["machines ghu_new"], "the old token is never sent")
    }

    func testARefreshGitHubTurnsDownEndsTheSignIn() async {
        let rig = Rig(self)
        rig.cloud.refuse("ghu_old")
        rig.auth.answerRefresh(.failure(GitHubSignInError.refreshRejected))
        let link = rig.link()
        do {
            _ = try await link.call { try await $0.machines() }
            XCTFail("the call went through")
        } catch {
            XCTAssertEqual(error as? GitHubSignInError, .refreshRejected)
        }
        XCTAssertEqual(rig.signedOut, ["Your GitHub sign-in has ended. Sign in again."])
        XCTAssertNil(rig.credentials.tokens)
        XCTAssertEqual(rig.credentials.cloudURL, Samples.cloudURL, "signing in again needs no retyping")

        _ = try? await link.call { try await $0.machines() }
        XCTAssertEqual(rig.signedOut.count, 1, "the person is sent back once")
    }

    func testARefusalWithTheNewTokenEndsTheSignIn() async {
        let rig = Rig(self)
        rig.cloud.refuse("ghu_old")
        rig.cloud.refuse("ghu_new")
        _ = try? await rig.link().call { try await $0.machines() }
        XCTAssertEqual(rig.auth.refreshes.count, 1, "no second refresh")
        XCTAssertEqual(rig.signedOut, ["Sign in with GitHub again."])
        XCTAssertNil(rig.credentials.tokens)
    }

    func testARefreshThatCannotReachGitHubKeepsTheSignIn() async {
        let rig = Rig(self)
        rig.cloud.refuse("ghu_old")
        rig.auth.answerRefresh(.failure(URLError(.notConnectedToInternet)))
        do {
            _ = try await rig.link().call { try await $0.machines() }
            XCTFail("the call went through")
        } catch {
            XCTAssertEqual((error as? URLError)?.code, .notConnectedToInternet)
        }
        XCTAssertTrue(rig.signedOut.isEmpty)
        XCTAssertEqual(rig.credentials.tokens, Samples.tokens, "the tokens stay for the next try")
    }

    func testWithoutARefreshTokenARefusalMeansSigningInAgain() async throws {
        let rig = Rig(self)
        try rig.credentials.saveTokens(GitHubTokens(accessToken: "ghu_old"))
        rig.cloud.refuse("ghu_old")
        _ = try? await rig.link().call { try await $0.machines() }
        XCTAssertTrue(rig.auth.refreshes.isEmpty)
        XCTAssertEqual(rig.signedOut, ["Sign in with GitHub again."])
    }

    func testOtherFailuresPassThroughWithoutARefresh() async {
        let rig = Rig(self)
        rig.cloud.failMachines(CloudError.unreachable("offline"))
        do {
            _ = try await rig.link().call { try await $0.machines() }
            XCTFail("the call went through")
        } catch {
            XCTAssertEqual(CloudLink.text(error), "Can't reach Guild cloud.")
        }
        XCTAssertTrue(rig.auth.refreshes.isEmpty)
        XCTAssertTrue(rig.signedOut.isEmpty)
    }

    func testARefreshAnsweredAfterTheAppMovedOnStoresNothing() async throws {
        let rig = Rig(self)
        rig.cloud.refuse("ghu_old")
        rig.auth.holdRefreshes()
        let link = rig.link()
        let call = Task { try await link.call { try await $0.machines() } }
        await eventually("the refresh asked") { rig.auth.refreshes.count == 1 }
        link.stop()
        let someoneElse = GitHubTokens(accessToken: "ghu_other", refreshToken: "ghr_other")
        try rig.credentials.saveTokens(someoneElse)
        rig.auth.releaseRefreshes()
        do {
            _ = try await call.value
            XCTFail("the call went through")
        } catch {
            XCTAssertTrue(error is CancellationError, "\(error)")
        }
        XCTAssertEqual(rig.credentials.tokens, someoneElse, "the new sign-in stays")
        XCTAssertTrue(rig.signedOut.isEmpty)
    }

    func testTheClientIsMadeOncePerToken() async throws {
        let rig = Rig(self)
        let link = rig.link()
        _ = try await link.call { try await $0.machines() }
        _ = try await link.call { try await $0.machines() }
        XCTAssertEqual(rig.cloud.clientTokens, ["ghu_old"])
    }
}

/// A Keychain that holds nothing and refuses every write.
private struct RefusingSecrets: SecretStore {
    struct Refused: Error {}

    func secret(_ key: SecretKey) -> String? { nil }
    func setSecret(_ value: String, _ key: SecretKey) throws { throw Refused() }
    func removeSecret(_ key: SecretKey) {}
}
