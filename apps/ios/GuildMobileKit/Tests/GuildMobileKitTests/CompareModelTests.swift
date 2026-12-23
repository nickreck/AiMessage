import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class CompareModelTests: XCTestCase {
    private var rig: Rig!
    private var home: HomeModel!
    private let tools = CloudRepo("octo/tools")!

    override func setUp() async throws {
        rig = Rig(self)
        home = await rig.loadedHome(machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop]),
                                               Samples.machine("m2", name: "Laptop", repos: [Samples.shop, tools])])
    }

    private func compare(pollLimit: Int = 3, wait: @escaping @Sendable (Duration) async throws -> Void = { _ in }) -> CompareModel {
        CompareModel(home: home, options: MachineOptionsModel(home: home, wait: { _ in }, pollLimit: 2), wait: wait,
                     pollLimit: pollLimit)
    }

    /// A pause in which the Mac ends the compare with status, as its result reaches the phone through the feed.
    private func macEnds(_ status: CloudCommandStatus, message: String = "", workID: String = "",
                         feed: StubCloud.Feed) -> @Sendable (Duration) async throws -> Void {
        let home = self.home!
        let cloud = rig.cloud
        return { _ in
            let id = await MainActor.run { home.sent.first?.id }
            if let id { feed.continuation.yield(.commandResult(cloud.finish(id, status, message: message, workID: workID))) }
            while await !MainActor.run(body: { home.sent.first?.isFinished ?? false }) { await Task.yield() }
        }
    }

    func testItSendsTheWordsAndTheBranchToTheChosenMac() async {
        let model = compare()
        XCTAssertFalse(model.canStart, "it needs words")
        model.choice.machineID = "m2"
        model.text = "  Speed up the build \n"
        model.name = " Build speed "
        model.branch = "develop"
        XCTAssertTrue(model.canStart)
        _ = await model.start()
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workCompare(objective: "Speed up the build", title: "Build speed", branch: "develop")])
        XCTAssertEqual(rig.cloud.sent.first?.target, "m2")
        XCTAssertEqual(home.sent.first?.title, "Compare Claude and Grok on Laptop")
    }

    func testBothStartingOpensTheClaudeErrand() async throws {
        let feed = try await unwrap(rig.openFeed())
        let model = compare(wait: macEnds(.done, workID: "s-claude,s-grok", feed: feed))
        model.text = "Speed up the build"
        let opened = await model.start()
        XCTAssertEqual(opened, .errand(repo: Samples.shop, id: "s-claude"))
        XCTAssertNil(model.error)
        XCTAssertEqual(model.text, "")
    }

    func testGrokNotStartingStillOpensTheClaudeErrand() async throws {
        let feed = try await unwrap(rig.openFeed())
        let model = compare(wait: macEnds(.done, workID: "s-claude", feed: feed))
        model.text = "Speed up the build"
        let opened = await model.start()
        XCTAssertEqual(opened, .errand(repo: Samples.shop, id: "s-claude"))
    }

    func testAFailureShowsTheMacsWordsAndOpensNothing() async throws {
        let feed = try await unwrap(rig.openFeed())
        let model = compare(wait: macEnds(.failed, message: "Grok could not start: not installed. The Claude errand started.",
                                          workID: "s-claude", feed: feed))
        model.text = "Speed up the build"
        let opened = await model.start()
        XCTAssertNil(opened)
        XCTAssertEqual(model.error, "Didn't work: Grok could not start: not installed. The Claude errand started.")
        XCTAssertEqual(model.text, "Speed up the build", "the words stay for another try")
        XCTAssertFalse(model.busy)
    }

    func testAMacThatIsSlowLeavesTheCommandToHome() async {
        let model = compare(pollLimit: 2)
        model.text = "Speed up the build"
        let opened = await model.start()
        XCTAssertNil(opened)
        XCTAssertNil(model.error)
        XCTAssertEqual(home.sent.first?.status, .pending, "Home keeps following it")
    }

    func testARefusalSaysWhy() async {
        rig.cloud.failNextSend(CloudError.machineRefused("That Mac does not sync octo/shop."))
        let model = compare()
        model.text = "Speed up the build"
        let opened = await model.start()
        XCTAssertNil(opened)
        XCTAssertEqual(model.error, "That Mac does not sync octo/shop.")
    }

    func testAMacThatDoesNotSyncTheRepoCannotStart() {
        let model = compare()
        model.text = "Speed up the build"
        model.choice.machineID = "m-unknown"
        XCTAssertFalse(model.canStart)
    }

    func testTheMacsBranchesAreOffered() async {
        rig.cloud.answerOptions()
        let model = compare()
        await model.loadOptions()
        XCTAssertEqual(model.options.branches, ["main", "develop"])
        model.branch = "develop"
        model.choice.repo = tools
        rig.cloud.answerOptions(branches: ["trunk"])
        await model.loadOptions()
        XCTAssertEqual(model.branch, "", "a branch the Mac does not list is dropped")
    }
}
