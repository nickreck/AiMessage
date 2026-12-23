import AgentKit
import XCTest
@testable import GuildMobileKit

/// Push registration lives for 30 days after its last put, so these check that every moment
/// that should put again does, and that signing out takes the phone off first.
@MainActor
final class PushRegistrarTests: XCTestCase {
    /// The repos followed and every call, as "register <repo> <teammates>" and "unregister <repo>".
    @MainActor
    final class FakeCloud: PushCloud {
        var repos: [CloudRepo] = [Samples.shop, Samples.docs]
        var calls: [String] = []
        var devices: [CloudPushDevice] = []
        var failing: Set<CloudRepo> = []
        var hangOn: Set<CloudRepo> = []

        func register(_ repo: CloudRepo, _ device: CloudPushDevice) async throws {
            if failing.contains(repo) { throw CloudError.unreachable("down") }
            calls.append("register \(repo.slug) \(device.teammates)")
            devices.append(device)
        }

        func unregister(_ repo: CloudRepo, deviceID: String) async throws {
            if hangOn.contains(repo) { try await Task.sleep(for: .seconds(3600)) }
            if failing.contains(repo) { throw CloudError.unreachable("down") }
            calls.append("unregister \(repo.slug) \(deviceID)")
        }
    }

    private let token = Data([0xab, 0x01, 0xff])

    private func make(_ centre: StubCentre = StubCentre(), cloud: FakeCloud = FakeCloud(), teammates: Bool = false,
                      ticker: StubTicker = StubTicker()) -> (PushRegistrar, FakeCloud, StubCentre, StubTicker) {
        let registrar = PushRegistrar(cloud: cloud, centre: centre, defaults: isolatedDefaults(self), deviceID: { "phone-1" },
                                      teammates: teammates, environment: .sandbox, wait: ticker.wait)
        return (registrar, cloud, centre, ticker)
    }

    func testTheTokenIsPutInEveryFollowedRepoWithTheDeviceAndTheTeammatesFlag() async {
        let (registrar, cloud, _, _) = make(teammates: true)
        await registrar.didRegister(deviceToken: token)
        XCTAssertEqual(cloud.calls, ["register octo/shop true", "register octo/docs true"])
        XCTAssertEqual(cloud.devices.first, CloudPushDevice(deviceID: "phone-1", token: "ab01ff", environment: .sandbox, teammates: true))
    }

    func testNothingIsPutBeforeIOSHandsOverATokenOrWithoutPermission() async {
        let (registrar, cloud, _, _) = make(StubCentre(.denied))
        await registrar.becameActive()
        XCTAssertEqual(cloud.calls, [])
        XCTAssertEqual(registrar.permission, .denied)
    }

    func testEveryLaunchAndForegroundAsksForTheTokenAndPutsAgain() async {
        let (registrar, cloud, centre, _) = make()
        await registrar.didRegister(deviceToken: token)
        cloud.calls = []
        await registrar.becameActive()
        await registrar.becameActive()
        XCTAssertEqual(centre.tokenRequests, 2)
        XCTAssertEqual(cloud.calls.count, 4)
    }

    func testANewRepoOrAChangedSettingPutsAgain() async {
        let (registrar, cloud, _, _) = make()
        await registrar.didRegister(deviceToken: token)
        cloud.calls = []
        cloud.repos.append(CloudRepo("octo/new")!)
        await registrar.register()
        XCTAssertEqual(cloud.calls, ["register octo/shop false", "register octo/docs false", "register octo/new false"])
        cloud.calls = []
        await registrar.setTeammates(true)
        XCTAssertEqual(cloud.calls, ["register octo/shop true", "register octo/docs true", "register octo/new true"])
        await registrar.setTeammates(false)
        XCTAssertEqual(cloud.devices.last?.teammates, false)
    }

    func testARepoThatRefusesDoesNotStopTheOthers() async {
        let (registrar, cloud, _, _) = make()
        cloud.failing = [Samples.shop]
        await registrar.didRegister(deviceToken: token)
        XCTAssertEqual(cloud.calls, ["register octo/docs false"])
    }

    func testUnregisteringTakesThePhoneOffEveryRepoAndFailuresDoNotStopIt() async {
        let (registrar, cloud, _, _) = make()
        cloud.failing = [Samples.shop]
        await registrar.unregister()
        XCTAssertEqual(cloud.calls, ["unregister octo/docs phone-1"])
    }

    func testHangingUnregistersEndAtOneDeadlineForAllRepos() async {
        let (registrar, cloud, _, ticker) = make()
        cloud.repos = [Samples.shop, Samples.docs, CloudRepo("octo/a")!, CloudRepo("octo/b")!]
        cloud.hangOn = [Samples.shop, CloudRepo("octo/a")!, CloudRepo("octo/b")!]
        let done = Task { await registrar.unregister() }
        await eventually("the deadline wait") { ticker.held >= 1 }
        await eventually("the repo that answers") { cloud.calls.count == 1 }
        ticker.tick()
        await done.value
        XCTAssertEqual(cloud.calls, ["unregister octo/docs phone-1"])
        XCTAssertEqual(ticker.waits, [.seconds(3)], "one deadline, not one per repo")
    }

    // MARK: Asking

    func testTheExplanationShowsFirstAndIOSIsAskedOnlyAfterAYes() async {
        let (registrar, _, centre, _) = make(StubCentre(.notAsked))
        await registrar.becameActive()
        XCTAssertTrue(registrar.explaining)
        XCTAssertEqual(centre.asks, 0)
        await registrar.answerExplanation(allow: true)
        XCTAssertFalse(registrar.explaining)
        XCTAssertEqual(centre.asks, 1)
        XCTAssertEqual(registrar.permission, .granted)
        XCTAssertEqual(centre.tokenRequests, 1)
    }

    func testANoToTheExplanationIsNeverAskedAgain() async {
        let (registrar, _, centre, _) = make(StubCentre(.notAsked))
        await registrar.becameActive()
        await registrar.answerExplanation(allow: false)
        await registrar.becameActive()
        XCTAssertFalse(registrar.explaining)
        XCTAssertEqual(centre.asks, 0)
        XCTAssertEqual(centre.tokenRequests, 0)
    }

    func testAfterNotNowSettingsOffersToAskAndIOSIsAskedOnce() async {
        let (registrar, _, centre, _) = make(StubCentre(.notAsked))
        XCTAssertFalse(registrar.canAskFromSettings, "the explanation has not been seen")
        await registrar.becameActive()
        await registrar.answerExplanation(allow: false)
        XCTAssertTrue(registrar.canAskFromSettings)
        XCTAssertNil(registrar.deniedNotice)
        await registrar.answerExplanation(allow: true)
        XCTAssertEqual(centre.asks, 1)
        XCTAssertFalse(registrar.canAskFromSettings)
    }

    func testAnIOSNoLeavesPermissionDeniedForSettingsToSay() async {
        let (registrar, _, centre, _) = make(StubCentre(.notAsked))
        centre.allows = false
        await registrar.becameActive()
        await registrar.answerExplanation(allow: true)
        XCTAssertEqual(registrar.permission, .denied)
        XCTAssertEqual(registrar.deniedNotice, "Notifications are off for Guild. Turn them on in iOS Settings.")
        XCTAssertFalse(registrar.canAskFromSettings)
        XCTAssertEqual(centre.tokenRequests, 0)
    }

    // MARK: Taps and banners

    func testATapOpensTheCommissionOrErrandItNames() {
        let (registrar, _, _, _) = make()
        var opened: [Destination] = []
        registrar.onOpen = { opened.append($0) }
        registrar.tapped(["repo": "octo/shop", "kind": "work", "id": "w1"])
        registrar.tapped(["repo": "octo/docs", "kind": "session", "id": "s9"])
        XCTAssertEqual(opened, [.commission(repo: Samples.shop, id: "w1"), .errand(repo: Samples.docs, id: "s9")])
    }

    func testAMalformedPayloadOpensNothing() {
        let (registrar, _, _, _) = make()
        var opened: [Destination] = []
        registrar.onOpen = { opened.append($0) }
        registrar.tapped([:])
        registrar.tapped(["repo": "not a repo", "kind": "work", "id": "w1"])
        registrar.tapped(["repo": "octo/shop", "kind": "chat", "id": "w1"])
        registrar.tapped(["repo": "octo/shop", "kind": "work", "id": ""])
        registrar.tapped(["repo": "octo/shop", "kind": "work", "id": 7])
        XCTAssertEqual(opened, [])
    }

    func testNoBannerWhileThatItemIsOpenButOtherItemsShowOne() {
        let (registrar, _, _, _) = make()
        registrar.viewing = { .commission(repo: Samples.shop, id: "w1") }
        XCTAssertFalse(registrar.showsBanner(["repo": "octo/shop", "kind": "work", "id": "w1"]))
        XCTAssertTrue(registrar.showsBanner(["repo": "octo/shop", "kind": "work", "id": "w2"]))
        XCTAssertTrue(registrar.showsBanner(["repo": "octo/shop", "kind": "session", "id": "w1"]))
    }

    // MARK: The app

    private func makeApp(_ rig: Rig, centre: StubCentre) -> GuildApp {
        GuildApp(credentials: rig.credentials, settings: SettingsModel(defaults: rig.defaults),
                 configuration: AppConfiguration(info: ["GuildGitHubClientID": "Ov23liOfjQH7D9QrL8J9"]),
                 auth: rig.auth, makeClient: rig.cloud.makeClient, pulls: StubPulls(), centre: centre,
                 defaults: rig.defaults)
    }

    func testSigningOutPutsTheFaceAwayAndUnregistersBeforeTheTokensGo() async throws {
        let rig = Rig(self)
        rig.cloud.answerMachines([Samples.machine("m1", name: "Studio", repos: [Samples.shop])])
        let app = makeApp(rig, centre: StubCentre())
        guard case .home(let home) = app.screen else { return XCTFail("expected home") }
        addTeardownBlock { @MainActor in home.stop() }
        await home.reload()
        await app.push.didRegister(deviceToken: token)
        home.look(at: .commission(repo: Samples.shop, id: "w1"))
        await eventually("the first put") { !rig.cloud.presencePuts.isEmpty }

        await app.signOut()

        XCTAssertEqual(rig.cloud.presencePuts.last?.items, [])
        XCTAssertEqual(rig.cloud.pushCalls.last, "unregister octo/shop \(rig.credentials.phoneID)")
        XCTAssertNil(rig.credentials.tokens)
    }

    func testTheTeammatesSettingAndANewRepoPutTheRegistrationAgain() async throws {
        let rig = Rig(self)
        rig.cloud.answerMachines([Samples.machine("m1", name: "Studio", repos: [Samples.shop])])
        let app = makeApp(rig, centre: StubCentre())
        guard case .home(let home) = app.screen else { return XCTFail("expected home") }
        addTeardownBlock { @MainActor in home.stop() }
        await home.reload()
        await app.push.didRegister(deviceToken: token)
        let before = rig.cloud.pushCalls.count

        app.settings.notifyTeammates = true
        await eventually("the put for the setting") { rig.cloud.pushCalls.count > before }

        let afterSetting = rig.cloud.pushCalls.count
        let problem = await home.addRepo("octo/docs")
        XCTAssertNil(problem)
        await eventually("the put for the new repo") { rig.cloud.pushCalls.contains("register octo/docs \(rig.credentials.phoneID)") }
        XCTAssertGreaterThan(rig.cloud.pushCalls.count, afterSetting)
    }

    func testATapOpensItsItemOnlyOnHome() async throws {
        let rig = Rig(self)
        let app = makeApp(rig, centre: StubCentre())
        guard case .home(let home) = app.screen else { return XCTFail("expected home") }
        addTeardownBlock { @MainActor in home.stop() }
        app.push.tapped(["repo": "octo/shop", "kind": "work", "id": "w1"])
        XCTAssertEqual(app.opening, .commission(repo: Samples.shop, id: "w1"))

        let signedOut = makeApp(Rig(self, signedIn: false), centre: StubCentre())
        signedOut.push.tapped(["repo": "octo/shop", "kind": "work", "id": "w1"])
        XCTAssertNil(signedOut.opening)
    }

    func testTheItemOnScreenGetsNoBanner() async throws {
        let rig = Rig(self)
        let app = makeApp(rig, centre: StubCentre())
        guard case .home(let home) = app.screen else { return XCTFail("expected home") }
        addTeardownBlock { @MainActor in home.stop() }
        home.look(at: .errand(repo: Samples.shop, id: "s1"))
        XCTAssertFalse(app.push.showsBanner(["repo": "octo/shop", "kind": "session", "id": "s1"]))
        XCTAssertTrue(app.push.showsBanner(["repo": "octo/shop", "kind": "work", "id": "s1"]))
    }
}
