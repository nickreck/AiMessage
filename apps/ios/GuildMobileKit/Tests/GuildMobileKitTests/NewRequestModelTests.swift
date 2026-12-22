import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class NewRequestModelTests: XCTestCase {
    private var rig: Rig!
    private var home: HomeModel!
    private let tools = CloudRepo("octo/tools")!

    override func setUp() async throws {
        rig = Rig(self)
        rig.credentials.saveAddedRepos([Samples.docs])
        home = await rig.loadedHome(machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop]),
                                               Samples.machine("m2", name: "Laptop", repos: [Samples.shop, tools])])
    }

    func testItStartsOnTheMacItsChoiceHolds() async throws {
        let model = NewRequestModel(kind: .commission, home: home, repo: tools)
        XCTAssertEqual(model.choice.repo, tools, "the repo asked for")
        model.text = "Add a checkout"
        _ = try await unwrap(model.start())
        XCTAssertEqual(rig.cloud.sent.first?.target, "m2")
        XCTAssertEqual(rig.cloud.sent.first?.repo, tools)
    }

    func testStartingSendsWorkCreateToTheChosenMac() async throws {
        let model = NewRequestModel(kind: .errand, home: home)
        XCTAssertFalse(model.canStart, "it needs words")
        model.choice.machineID = "m2"
        model.text = "  Tidy the README \n"
        XCTAssertTrue(model.canStart)

        let started = try await unwrap(model.start())
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workCreate(kind: .errand, objective: "Tidy the README")])
        XCTAssertEqual(rig.cloud.sent.first?.target, "m2")
        XCTAssertEqual(rig.cloud.sent.first?.repo, Samples.shop)
        XCTAssertEqual(started.title, "Start an errand on Laptop")
        XCTAssertEqual(started.status, .pending)
        XCTAssertEqual(home.sent.first?.id, started.id, "Home follows it")
        XCTAssertEqual(model.text, "")
        XCTAssertNil(model.error)
    }

    func testACommissionIsTheDefault() async throws {
        let model = NewRequestModel(kind: .commission, home: home)
        model.text = "Add a checkout"
        _ = try await unwrap(model.start())
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workCreate(kind: .commission, objective: "Add a checkout")])
        XCTAssertEqual(rig.cloud.sent.first?.target, "m1")
    }

    func testAMacThatDoesNotSyncTheRepoCannotStart() {
        let model = NewRequestModel(kind: .commission, home: home)
        model.text = "Add a checkout"
        model.choice.repo = tools
        model.choice.machineID = "m1"
        XCTAssertFalse(model.canStart, "m1 does not sync octo/tools")
    }

    func testADoubleTapStartsOnce() async {
        let model = NewRequestModel(kind: .commission, home: home)
        model.text = "Add a checkout"
        rig.cloud.holdSends()
        let first = Task { await model.start() }
        await eventually("the first tap reaches the cloud") { self.rig.cloud.sent.count == 1 }
        XCTAssertFalse(model.canStart, "Start waits for the first")
        let second = await model.start()
        XCTAssertNil(second)
        rig.cloud.releaseSends()
        _ = await first.value
        XCTAssertEqual(rig.cloud.sent.count, 1)
    }

    func testARefusalSaysWhy() async {
        rig.cloud.failNextSend(CloudError.machineRefused("That Mac does not sync octo/shop."))
        let model = NewRequestModel(kind: .commission, home: home)
        model.text = "Add a checkout"
        let started = await model.start()
        XCTAssertNil(started)
        XCTAssertEqual(model.error, "That Mac does not sync octo/shop.")
        XCTAssertEqual(model.text, "Add a checkout", "the words stay for another try")
        XCTAssertFalse(model.busy)
    }

    func testWithoutMacsThereIsNothingToStart() async {
        let rig = Rig(self)
        let home = await rig.loadedHome(machines: [])
        let model = NewRequestModel(kind: .commission, home: home)
        model.text = "Add a checkout"
        XCTAssertEqual(model.choice.repos, [])
        XCTAssertNil(model.choice.repo)
        XCTAssertFalse(model.canStart)
    }

    func testEachMenuItemHasItsKindAndWords() async throws {
        let commission = NewRequestModel(kind: .commission, home: home)
        XCTAssertEqual(commission.title, "New commission")
        XCTAssertEqual(commission.prompt, "What should be done?")
        let errand = NewRequestModel(kind: .errand, home: home)
        XCTAssertEqual(errand.title, "Quick errand")
        XCTAssertEqual(errand.prompt, "What should the agent do?")

        commission.text = "Add a checkout"
        _ = try await unwrap(commission.start())
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workCreate(kind: .commission, objective: "Add a checkout")])
        XCTAssertEqual(rig.cloud.sent.first?.target, "m1")
    }
}

/// Which of the person's own Macs, for which repo: what New and New to-do offer.
@MainActor
final class MacChoiceTests: XCTestCase {
    private var home: HomeModel!
    private let tools = CloudRepo("octo/tools")!

    override func setUp() async throws {
        let rig = Rig(self)
        rig.credentials.saveAddedRepos([Samples.docs])
        home = await rig.loadedHome(machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop]),
                                               Samples.machine("m2", name: "Laptop", repos: [Samples.shop, tools])])
    }

    func testItOffersOnlyReposAndMacsOfThePersonsOwn() {
        let choice = MacChoice(home: home)
        XCTAssertEqual(choice.repos, [Samples.shop, tools], "an added repo no Mac of theirs syncs is not offered")
        XCTAssertEqual(choice.repo, Samples.shop)
        XCTAssertEqual(choice.machines.map(\.machineID), ["m1", "m2"])
        XCTAssertEqual(choice.machineID, "m1", "the first Mac")
        XCTAssertEqual(choice.machine?.name, "Studio")

        choice.repo = tools
        XCTAssertEqual(choice.machines.map(\.machineID), ["m2"])
        XCTAssertEqual(choice.machineID, "m2", "choosing a repo picks one of its Macs")
    }

    func testItStartsInTheRepoAskedForWhenItIsOffered() {
        XCTAssertEqual(MacChoice(home: home, repo: tools).repo, tools)
        XCTAssertEqual(MacChoice(home: home, repo: tools).machineID, "m2")
        XCTAssertEqual(MacChoice(home: home, repo: Samples.docs).repo, Samples.shop, "no Mac of theirs syncs it")
    }

    func testAMacThatDoesNotSyncTheRepoIsNoChoice() {
        let choice = MacChoice(home: home)
        choice.machineID = "someone-elses"
        XCTAssertNil(choice.machine)
        choice.repo = tools
        choice.machineID = "m1"
        XCTAssertNil(choice.machine, "m1 does not sync octo/tools")
    }

    func testWithoutMacsThereIsNoChoice() async {
        let rig = Rig(self)
        let choice = MacChoice(home: await rig.loadedHome(machines: []))
        XCTAssertEqual(choice.repos, [])
        XCTAssertNil(choice.repo)
        XCTAssertEqual(choice.machineID, "")
        XCTAssertNil(choice.machine)
    }
}
