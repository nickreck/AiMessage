import AgentKit
import XCTest
@testable import GuildMobileKit

/// Which screen shows, and what sends the person back to signing in.
@MainActor
final class GuildAppTests: XCTestCase {
    private func makeApp(_ rig: Rig, auth: Bool = true) -> GuildApp {
        GuildApp(credentials: rig.credentials, settings: SettingsModel(defaults: rig.defaults),
                 configuration: AppConfiguration(info: ["GuildGitHubClientID": "Ov23liOfjQH7D9QrL8J9"]),
                 auth: auth ? rig.auth : nil, makeClient: rig.cloud.makeClient, pulls: StubPulls())
    }

    private func home(_ app: GuildApp, file: StaticString = #filePath, line: UInt = #line) -> HomeModel? {
        guard case .home(let home) = app.screen else {
            XCTFail("expected home, got \(app.screen)", file: file, line: line)
            return nil
        }
        addTeardownBlock { @MainActor in home.stop() }
        return home
    }

    private func signIn(_ app: GuildApp, file: StaticString = #filePath, line: UInt = #line) -> SignInModel? {
        guard case .signIn(let model) = app.screen else {
            XCTFail("expected sign in, got \(app.screen)", file: file, line: line)
            return nil
        }
        return model
    }

    func testTheScreenFollowsWhatIsStored() throws {
        let rig = Rig(self, signedIn: false)
        XCTAssertNotNil(signIn(makeApp(rig)), "nothing stored")
        try rig.credentials.saveTokens(Samples.tokens)
        XCTAssertNotNil(signIn(makeApp(rig)), "tokens but no address")
        rig.credentials.saveCloudURL(Samples.cloudURL)
        XCTAssertNotNil(home(makeApp(rig)), "both")
        XCTAssertNotNil(signIn(makeApp(rig, auth: false)), "no GitHub App to renew the tokens with")
    }

    func testSigningInOpensHome() async throws {
        let rig = Rig(self, signedIn: false)
        let app = makeApp(rig)
        let model = try XCTUnwrap(signIn(app))
        XCTAssertNil(model.notice)
        model.cloudAddress = Samples.cloudURL.absoluteString
        model.begin()
        rig.auth.resolve(.success(Samples.tokens))
        await eventually("home") { if case .home = app.screen { true } else { false } }
        _ = home(app)
    }

    func testSigningOutForgetsEverythingAndLetsGoOfTheFeeds() async throws {
        let rig = Rig(self)
        rig.credentials.saveAddedRepos([Samples.docs])
        rig.cloud.answerMachines([Samples.machine("m1", name: "Studio", repos: [Samples.shop])])
        let app = makeApp(rig)
        let home = try XCTUnwrap(home(app))
        await home.reload()
        let feeds = home.feeds.values.map(\.task)
        XCTAssertEqual(feeds.count, 2)

        await app.signOut()
        XCTAssertNotNil(signIn(app))
        for feed in feeds { await feed.value }
        XCTAssertTrue(home.feeds.isEmpty)
        XCTAssertNil(rig.credentials.tokens)
        XCTAssertNil(rig.credentials.cloudURL)
        XCTAssertEqual(rig.credentials.addedRepos, [])
    }

    func testARefreshGitHubTurnsDownGoesBackToSignInWithTheAddressKept() async throws {
        let rig = Rig(self)
        rig.cloud.refuse("ghu_old")
        rig.auth.answerRefresh(.failure(GitHubSignInError.refreshRejected))
        let app = makeApp(rig)
        let home = try XCTUnwrap(home(app))
        await home.reload()

        let model = try XCTUnwrap(signIn(app))
        XCTAssertEqual(model.notice, "Your GitHub sign-in has ended. Sign in again.")
        XCTAssertEqual(model.cloudAddress, Samples.cloudURL.absoluteString)
        XCTAssertNil(rig.credentials.tokens)
        XCTAssertEqual(rig.auth.refreshes, ["ghr_old"], "one refresh")
    }

    func testTheAudienceSettingReachesTheCommissionAndErrandPages() throws {
        let rig = Rig(self)
        let app = makeApp(rig)
        let home = try XCTUnwrap(home(app))
        app.settings.audience = .domainExpert

        guard case .commission(let commission) = app.page(.commission(repo: Samples.shop, id: "w1"), in: home) else {
            return XCTFail("expected the commission page")
        }
        XCTAssertEqual(commission.audience, .domainExpert)
        XCTAssertFalse(commission.isEngineer)
        guard case .errand(let errand) = app.page(.errand(repo: Samples.shop, id: "s1"), in: home) else {
            return XCTFail("expected the errand page")
        }
        XCTAssertEqual(errand.audience, .domainExpert)
        XCTAssertEqual(errand.sessionID, "s1")

        app.settings.audience = .engineer
        guard case .commission(let again) = app.page(.commission(repo: Samples.shop, id: "w1"), in: home) else {
            return XCTFail("expected the commission page")
        }
        XCTAssertEqual(again.audience, .engineer, "a page opened after the change")
    }

    func testSigningOutKeepsThePhonesOwnSettings() async throws {
        let rig = Rig(self)
        let app = makeApp(rig)
        app.settings.audience = .domainExpert
        app.settings.notifyTeammates = true
        await app.signOut()
        XCTAssertNotNil(signIn(app))
        let relaunched = SettingsModel(defaults: rig.defaults)
        XCTAssertEqual(relaunched.audience, .domainExpert)
        XCTAssertTrue(relaunched.notifyTeammates)
    }

    func testResumingOnSignInDoesNothing() async {
        let rig = Rig(self, signedIn: false)
        let app = makeApp(rig)
        await app.resume()
        XCTAssertTrue(rig.cloud.calls.isEmpty)
    }

    /// The app's own Info.plist: Guild's GitHub OAuth app id, the shipped cloud address, and nothing left of
    /// pairing (no URL scheme, camera or local network).
    func testTheInfoPlistIsSetUpForTheCloud() throws {
        let plist = URL(fileURLWithPath: #filePath)
            .deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent().deletingLastPathComponent()
            .appending(path: "GuildMobile/Info.plist")
        let info = try XCTUnwrap(NSDictionary(contentsOf: plist) as? [String: Any], "\(plist.path)")
        XCTAssertEqual(info["GuildGitHubClientID"] as? String, "Ov23liOfjQH7D9QrL8J9")
        XCTAssertEqual(info["GuildCloudURL"] as? String, "https://dfqo02a99dqm8.cloudfront.net")
        for gone in ["CFBundleURLTypes", "NSCameraUsageDescription", "NSLocalNetworkUsageDescription", "NSAppTransportSecurity"] {
            XCTAssertNil(info[gone], gone)
        }
        XCTAssertNotNil(AppConfiguration(info: info).auth)
    }
}
