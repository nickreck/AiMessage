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
        XCTAssertEqual(rig.cloud.sent.map(\.action),
                       [.workCreate(kind: .errand, objective: "Tidy the README", options: CloudErrandOptions(mode: .chat))],
                       "the Mac's defaults, in chat, which the phone can follow")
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

    private func errand(_ text: String = "Tidy the README") -> NewRequestModel {
        let model = NewRequestModel(kind: .errand, home: home, options: MachineOptionsModel(home: home, wait: { _ in }, pollLimit: 2))
        model.text = text
        return model
    }

    private var created: CloudAction? { rig.cloud.sent.first { $0.action.name == "work.create" }?.action }

    func testAnErrandSendsEachChoiceOfTheMacsForm() async throws {
        rig.cloud.answerOptions()
        let model = errand()
        await model.loadOptions()
        XCTAssertEqual(rig.cloud.sent.first?.action, .machineOptions(repo: Samples.shop))
        model.pick(model: "opus")
        model.effort = "xhigh"
        model.branch = "develop"
        model.inChat = false
        model.name = "  Readme tidy "
        _ = try await unwrap(model.start())
        XCTAssertEqual(created, .workCreate(kind: .errand, objective: "Tidy the README", title: "Readme tidy",
                                            options: CloudErrandOptions(tool: .claude, model: "opus", effort: "xhigh",
                                                                        branch: "develop", mode: .terminal)))
        XCTAssertEqual(model.name, "", "the next errand starts clean")
    }

    func testANewBranchNeedsAName() async throws {
        let model = errand()
        model.newBranch = true
        XCTAssertFalse(model.canStart, "a new branch needs its name")
        model.branch = " feature/readme "
        XCTAssertTrue(model.canStart)
        _ = try await unwrap(model.start())
        XCTAssertEqual(created, .workCreate(kind: .errand, objective: "Tidy the README",
                                            options: CloudErrandOptions(branch: "feature/readme", newBranch: true, mode: .chat)))
    }

    func testAGrokModelSetsTheToolAndDropsAnEffortItDoesNotTake() async {
        rig.cloud.answerOptions()
        let model = errand()
        await model.loadOptions()
        model.pick(model: "opus")
        model.effort = "xhigh"
        model.pick(model: "grok-4")
        XCTAssertEqual(model.effort, "", "Grok has no extra high")
        XCTAssertEqual(model.errandOptions.tool, .grok)
        model.effort = "high"
        model.pick(model: "")
        XCTAssertEqual(model.effort, "", "the Mac's default model has no effort to choose")
        XCTAssertNil(model.errandOptions.tool)
    }

    func testBranchesAreTypedOnlyWithoutAListOrForANewBranch() async {
        rig.cloud.answerOptions()
        let model = errand()
        XCTAssertTrue(model.typesBranch, "no list before the Mac answers")
        await model.loadOptions()
        XCTAssertFalse(model.typesBranch)
        model.newBranch = true
        XCTAssertTrue(model.typesBranch)
    }

    func testAnotherMacForgetsChoicesItDoesNotOffer() async {
        rig.cloud.answerOptions()
        let model = errand()
        await model.loadOptions()
        model.pick(model: "opus")
        model.branch = "develop"
        rig.cloud.answerOptions(models: [["id": "sonnet", "name": "Sonnet", "tool": "claude"]], branches: ["main"])
        model.choice.machineID = "m2"
        await model.loadOptions()
        XCTAssertEqual(model.model, "", "m2 does not list opus")
        XCTAssertEqual(model.branch, "", "m2 does not list develop")
        XCTAssertEqual(rig.cloud.sent.filter { $0.action.name == "machine.options" }.map(\.target), ["m1", "m2"])
    }

    func testWithoutAnAnswerTheMacsDefaultsAreUsedAndTheFormStillStarts() async throws {
        let model = errand()
        await model.loadOptions()
        XCTAssertEqual(model.options.state, .failed("Studio didn't answer."))
        _ = try await unwrap(model.start())
        XCTAssertEqual(created, .workCreate(kind: .errand, objective: "Tidy the README", options: CloudErrandOptions(mode: .chat)))
    }

    func testACommissionAsksForNothingAndSendsDefaultOptions() async throws {
        rig.cloud.answerOptions()
        let model = NewRequestModel(kind: .commission, home: home)
        await model.loadOptions()
        XCTAssertTrue(rig.cloud.sent.isEmpty, "a commission has no choices to ask for")
        model.pick(model: "opus")
        model.branch = "develop"
        model.newBranch = true
        model.inChat = false
        model.name = "Checkout"
        model.text = "Add a checkout"
        XCTAssertEqual(model.errandOptions, CloudErrandOptions(), "the cloud refuses options on a commission")
        _ = try await unwrap(model.start())
        XCTAssertEqual(created, .workCreate(kind: .commission, objective: "Add a checkout"))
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
