import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class MachineOptionsModelTests: XCTestCase {
    private var rig: Rig!
    private var home: HomeModel!
    private var model: MachineOptionsModel!
    private let tools = CloudRepo("octo/tools")!

    override func setUp() async throws {
        rig = Rig(self)
        home = await rig.loadedHome(machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop, tools]),
                                               Samples.machine("m2", name: "Laptop", repos: [Samples.shop])])
        model = MachineOptionsModel(home: home, wait: { _ in }, pollEvery: .seconds(1), pollLimit: 2)
    }

    private func mac(_ id: String) -> CloudMachine { home.machines.first { $0.machineID == id }! }

    private var asked: [String] { rig.cloud.sent.filter { $0.action.name == "machine.options" }.map(\.target) }

    func testItAsksTheMacForTheRepoAndReadsItsLists() async {
        rig.cloud.answerOptions()
        await model.load(mac: mac("m1"), repo: Samples.shop)
        XCTAssertEqual(model.state, .loaded)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.machineOptions(repo: Samples.shop)])
        XCTAssertEqual(rig.cloud.sent.first?.target, "m1")
        XCTAssertEqual(model.models.map(\.id), ["opus", "sonnet", "grok-4"], "Claude first, then Grok")
        XCTAssertEqual(model.branches, ["main", "develop"])
        XCTAssertEqual(model.efforts(of: "opus"), ["low", "medium", "high", "xhigh"])
        XCTAssertEqual(model.efforts(of: "grok-4"), ["low", "high"], "the efforts of the model's own tool")
        XCTAssertEqual(model.efforts(of: ""), [], "the Mac's default model has no list")
        XCTAssertEqual(model.efforts(of: "unknown"), [])
    }

    func testModelsAndEffortsAreListedPerTool() async {
        rig.cloud.answerOptions()
        await model.load(mac: mac("m1"), repo: Samples.shop)
        XCTAssertEqual(model.models(of: .claude).map(\.id), ["opus", "sonnet"])
        XCTAssertEqual(model.models(of: .grok).map(\.id), ["grok-4"])
        XCTAssertEqual(model.models(of: .auto), [])
        XCTAssertEqual(model.efforts(for: .grok), ["low", "high"])
        XCTAssertEqual(model.efforts(for: .auto), [])
    }

    func testAnAnswerIsKeptPerMacAndRepo() async {
        rig.cloud.answerOptions()
        await model.load(mac: mac("m1"), repo: Samples.shop)
        await model.load(mac: mac("m1"), repo: Samples.shop)
        XCTAssertEqual(asked, ["m1"], "the second look uses what is kept")
        XCTAssertEqual(model.state, .loaded)

        await model.load(mac: mac("m1"), repo: tools)
        await model.load(mac: mac("m2"), repo: Samples.shop)
        XCTAssertEqual(asked, ["m1", "m1", "m2"], "another repo or another Mac asks again")
        await model.load(mac: mac("m1"), repo: Samples.shop)
        XCTAssertEqual(asked.count, 3)
        XCTAssertEqual(model.branches, ["main", "develop"])
    }

    func testNoMacOrRepoLeavesNothingToChoose() async {
        rig.cloud.answerOptions()
        await model.load(mac: mac("m1"), repo: Samples.shop)
        await model.load(mac: nil, repo: Samples.shop)
        XCTAssertEqual(model.state, .idle)
        XCTAssertNil(model.options)
        XCTAssertEqual(model.models, [])
        await model.load(mac: mac("m1"), repo: nil)
        XCTAssertEqual(model.state, .idle)
        XCTAssertEqual(asked, ["m1"])
    }

    func testAnErrorReplyIsShownAndIsNotKept() async {
        rig.cloud.answerEachCommand { Samples.optionsReply($0.id, error: "no models installed") }
        await model.load(mac: mac("m1"), repo: Samples.shop)
        XCTAssertEqual(model.state, .failed("Studio could not list its choices: no models installed"))
        XCTAssertNil(model.options)

        let command = "cmd-\(rig.cloud.sent[0].idemKey)"
        rig.cloud.answerReply(command, Samples.optionsReply(command, models: Samples.models))
        await model.load(mac: mac("m1"), repo: Samples.shop)
        XCTAssertEqual(model.state, .loaded, "asking again tries again")
        XCTAssertEqual(model.models.count, 3)
    }

    func testAMacThatDoesNotAnswerLeavesTheDefaults() async {
        await model.load(mac: mac("m1"), repo: Samples.shop)
        XCTAssertEqual(model.state, .failed("Studio didn't answer."))
        XCTAssertEqual(model.models, [])
        XCTAssertEqual(model.branches, [])
    }

    func testACommandTheMacEndedWithoutAReplyFails() async throws {
        let feed = try await unwrap(rig.openFeed())
        let home = self.home!
        let cloud = rig.cloud
        model = MachineOptionsModel(home: home, wait: { _ in
            let id = await MainActor.run { home.sent.first?.id }
            if let id { feed.continuation.yield(.commandResult(cloud.finish(id, .failed, message: "the Mac restarted"))) }
            while await !MainActor.run(body: { home.sent.first?.isFinished ?? false }) { await Task.yield() }
        }, pollEvery: .seconds(1), pollLimit: 5)
        await model.load(mac: mac("m1"), repo: Samples.shop)
        XCTAssertEqual(model.state, .failed("Didn't work: the Mac restarted"))
    }

    func testACancelledLoadIsNotLeftLoading() async {
        model = MachineOptionsModel(home: home, wait: { _ in throw CancellationError() }, pollEvery: .seconds(1), pollLimit: 2)
        await model.load(mac: mac("m1"), repo: Samples.shop)
        XCTAssertEqual(model.state, .idle)
        XCTAssertNil(model.options)
    }

    func testAnOlderAskThatEndsLateChangesNothing() async {
        rig.cloud.answerOptions(branches: ["shop-branch"])
        rig.cloud.holdSends()
        let first = Task { await model.load(mac: mac("m1"), repo: Samples.shop) }
        await eventually("the first ask reaches the cloud") { self.rig.cloud.sent.count == 1 }
        await model.load(mac: nil, repo: nil)
        rig.cloud.releaseSends()
        await first.value
        XCTAssertEqual(model.state, .idle, "the late answer is dropped")
        XCTAssertNil(model.options)
    }

    func testLabelsAreInThePersonsWords() {
        XCTAssertEqual(MachineOptionsModel.effortLabel("xhigh"), "Extra high")
        XCTAssertEqual(MachineOptionsModel.effortLabel("medium"), "Medium")
        let opus: CloudModel = Samples.decode(["id": "opus", "name": "Opus", "tool": "claude"])
        XCTAssertEqual(MachineOptionsModel.label(opus), "Claude · Opus")
        let bare: CloudModel = Samples.decode(["id": "x"])
        XCTAssertEqual(MachineOptionsModel.label(bare), "x")
    }
}
