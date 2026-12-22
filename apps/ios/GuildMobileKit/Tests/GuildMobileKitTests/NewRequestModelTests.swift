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

    func testItOffersOnlyReposAndMacsOfThePersonsOwn() {
        let model = NewRequestModel(kind: .commission, home: home)
        XCTAssertEqual(model.repos, [Samples.shop, tools], "an added repo no Mac of theirs syncs is not offered")
        XCTAssertEqual(model.repo, Samples.shop)
        XCTAssertEqual(model.machines.map(\.machineID), ["m1", "m2"])
        XCTAssertEqual(model.machineID, "m1")

        model.repo = tools
        XCTAssertEqual(model.machines.map(\.machineID), ["m2"])
        XCTAssertEqual(model.machineID, "m2", "choosing a repo picks one of its Macs")
    }

    func testItStartsInTheRepoAskedForWhenItIsOffered() {
        XCTAssertEqual(NewRequestModel(kind: .commission, home: home, repo: tools).repo, tools)
        XCTAssertEqual(NewRequestModel(kind: .commission, home: home, repo: tools).machineID, "m2")
        XCTAssertEqual(NewRequestModel(kind: .commission, home: home, repo: Samples.docs).repo, Samples.shop)
    }

    func testStartingSendsWorkCreateToTheChosenMac() async throws {
        let model = NewRequestModel(kind: .errand, home: home)
        XCTAssertFalse(model.canStart, "it needs words")
        model.machineID = "m2"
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

    func testAMacThatDoesNotSyncTheRepoCannotBeChosen() {
        let model = NewRequestModel(kind: .commission, home: home)
        model.text = "Add a checkout"
        model.machineID = "someone-elses"
        XCTAssertFalse(model.canStart)
        model.repo = tools
        model.machineID = "m1"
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
        XCTAssertEqual(model.repos, [])
        XCTAssertNil(model.repo)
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
