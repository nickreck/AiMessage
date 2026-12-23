import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class MendModelTests: XCTestCase {
    private var rig: Rig!
    private var home: HomeModel!
    private let tools = CloudRepo("octo/tools")!
    private let footer = MendPR(number: 12, title: "Fix the footer", head: "fix-footer", base: "main",
                                ci: "passing", review: "CHANGES_REQUESTED")
    private let header = MendPR(number: 11, title: "New header", head: "header", base: "main", ci: "failing")

    override func setUp() async throws {
        rig = Rig(self)
        home = await rig.loadedHome(machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop]),
                                               Samples.machine("m2", name: "Laptop", repos: [Samples.shop, tools])])
        rig.pulls.answer(Samples.shop, [footer, header])
    }

    private func loaded(_ repo: CloudRepo? = nil) async -> MendModel {
        let model = MendModel(home: home, pulls: rig.pulls, repo: repo)
        await model.load()
        return model
    }

    func testItListsTheReposOpenPullRequestsReadWithTheSignInToken() async {
        let model = await loaded()
        XCTAssertEqual(model.choice.repo, Samples.shop)
        XCTAssertEqual(rig.pulls.asks, ["octo/shop ghu_old"], "the phone asks GitHub itself, with its own token")
        XCTAssertEqual(model.prs, [footer, header])
        XCTAssertFalse(model.loading)
        XCTAssertNil(model.loadError)
    }

    func testOnlyEngineersSeeTheBranch() {
        XCTAssertTrue(MendModel(home: home, pulls: rig.pulls).showsBranch, "engineer is the default")
        XCTAssertTrue(MendModel(home: home, pulls: rig.pulls, audience: .engineer).showsBranch)
        XCTAssertFalse(MendModel(home: home, pulls: rig.pulls, audience: .domainExpert).showsBranch)
    }

    func testTheSearchNarrowsTheList() async {
        let model = await loaded()
        model.query = "footer"
        XCTAssertEqual(model.shown, [footer])
        model.query = "#11"
        XCTAssertEqual(model.shown, [header])
        model.query = "nothing like it"
        XCTAssertEqual(model.shown, [])
        model.query = ""
        XCTAssertEqual(model.shown, [footer, header])
    }

    func testPickingAPullRequestSetsTheMacsDefaultFix() async {
        let model = await loaded()
        model.pick(footer)
        XCTAssertEqual(model.fix, .comments, "only changes requested")
        model.pick(header)
        XCTAssertEqual(model.fix, .ci, "only CI failing")
        model.pick(MendPR(number: 3, title: "Both", head: "b", base: "main", ci: "failing", review: "CHANGES_REQUESTED"))
        XCTAssertEqual(model.fix, .both)
    }

    func testStartSendsMendStartWithNoRepoToTheChosenMac() async throws {
        let model = await loaded()
        XCTAssertFalse(model.canStart, "it needs a pull request")
        model.choice.machineID = "m2"
        model.pick(footer)
        model.fix = .both
        model.note = "  Keep the old colours \n"
        XCTAssertTrue(model.canStart)

        let sent = try await unwrap(model.start())
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.mendStart(pr: 12, fix: .both, note: "Keep the old colours")])
        XCTAssertEqual(rig.cloud.sent.first?.target, "m2")
        XCTAssertEqual(rig.cloud.sent.first?.repo, Samples.shop, "the command's repo names the repo")
        let action = try XCTUnwrap(rig.cloud.sent.first?.action)
        XCTAssertEqual(action.name, "mend.start")
        XCTAssertEqual(action.targetKind, CloudKind.machine)
        XCTAssertEqual(Set(Samples.args(action).keys), ["pr", "fix", "note"], "no repo in the args")
        XCTAssertEqual(sent.title, "Mend PR #12 on Laptop")
        XCTAssertEqual(home.sent.first?.id, sent.id, "Home follows it")
        XCTAssertNil(model.picked)
        XCTAssertEqual(model.note, "")
        XCTAssertNil(model.error)
    }

    func testARefusalSaysWhyAndKeepsThePick() async {
        let model = await loaded()
        model.pick(header)
        model.note = "Look at the lint job"
        rig.cloud.failNextSend(CloudError.machineRefused("That Mac does not sync octo/shop."))
        let sent = await model.start()
        XCTAssertNil(sent)
        XCTAssertEqual(model.error, "That Mac does not sync octo/shop.")
        XCTAssertEqual(model.picked, header, "the pick stays for another try")
        XCTAssertEqual(model.note, "Look at the lint job")
        XCTAssertFalse(model.busy)
    }

    func testAMacThatDoesNotSyncTheRepoCannotStart() async {
        let model = await loaded()
        model.pick(footer)
        model.choice.machineID = "m-unknown"
        XCTAssertFalse(model.canStart)
        let sent = await model.start()
        XCTAssertNil(sent)
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    func testAGitHubErrorShowsInPlainWordsAndNothingCanStart() async {
        rig.pulls.fail(Samples.shop, GitHubPullsError.noAccess)
        let model = await loaded()
        XCTAssertEqual(model.loadError, GitHubPullsError.noAccess.errorDescription)
        XCTAssertEqual(model.prs, [])
        XCTAssertFalse(model.loading)
        XCTAssertFalse(model.canStart)
    }

    func testAnotherRepoForgetsThePickUntilItsOwnListIsRead() async {
        rig.pulls.answer(tools, [MendPR(number: 4, title: "Tools fix", head: "t", base: "main")])
        let model = await loaded()
        model.pick(footer)
        model.choice.repo = tools
        XCTAssertFalse(model.canStart, "a pull request of octo/shop is never sent to octo/tools")

        await model.load()
        XCTAssertNil(model.picked)
        XCTAssertEqual(model.prs.map(\.number), [4])
        XCTAssertEqual(model.choice.machineID, "m2", "the Mac that syncs octo/tools")
        XCTAssertEqual(rig.pulls.asks, ["octo/shop ghu_old", "octo/tools ghu_old"])
    }

    func testAnOlderReadThatEndsLateChangesNothing() async {
        rig.pulls.answer(tools, [MendPR(number: 4, title: "Tools fix", head: "t", base: "main")])
        rig.pulls.hold(Samples.shop)
        let model = MendModel(home: home, pulls: rig.pulls)
        let first = Task { await model.load() }
        await eventually("the octo/shop read reaches GitHub") { self.rig.pulls.asks.count == 1 }
        XCTAssertTrue(model.loading)

        model.choice.repo = tools
        await model.load()
        rig.pulls.release(Samples.shop)
        await first.value
        XCTAssertEqual(model.prs.map(\.number), [4], "octo/shop's late answer is dropped")
        XCTAssertFalse(model.loading)
    }

    func testWithoutASignInItSaysSo() async {
        rig.credentials.forgetTokens()
        let model = await loaded()
        XCTAssertEqual(model.loadError, CloudError.signInAgain.errorDescription)
        XCTAssertTrue(rig.pulls.asks.isEmpty, "GitHub is never asked without a token")
    }

    private func mender() -> MendModel {
        MendModel(home: home, pulls: rig.pulls, options: MachineOptionsModel(home: home, wait: { _ in }, pollLimit: 2))
    }

    func testTheModelOfTheMacIsSentWithTheMend() async throws {
        rig.cloud.answerOptions()
        let model = mender()
        await model.load()
        await model.loadOptions()
        XCTAssertEqual(model.options.models.map(\.id), ["opus", "sonnet", "grok-4"])
        model.pick(footer)
        model.model = "sonnet"
        _ = try await unwrap(model.start())
        let mend = rig.cloud.sent.first { $0.action.name == "mend.start" }
        XCTAssertEqual(mend?.action, .mendStart(pr: 12, fix: model.fix, note: "", model: "sonnet"))
    }

    func testWithoutAModelTheMacsDefaultIsAsked() async throws {
        let model = mender()
        await model.load()
        await model.loadOptions()
        XCTAssertEqual(model.options.state, .failed("Studio didn't answer."))
        model.pick(footer)
        _ = try await unwrap(model.start())
        XCTAssertEqual(rig.cloud.sent.last?.action, .mendStart(pr: 12, fix: model.fix, note: "", model: ""))
    }

    func testAModelTheOtherMacDoesNotListIsDropped() async {
        rig.cloud.answerOptions()
        let model = mender()
        await model.loadOptions()
        model.model = "opus"
        rig.cloud.answerOptions(models: [["id": "sonnet", "name": "Sonnet", "tool": "claude"]])
        model.choice.machineID = "m2"
        await model.loadOptions()
        XCTAssertEqual(model.model, "")
    }
}
