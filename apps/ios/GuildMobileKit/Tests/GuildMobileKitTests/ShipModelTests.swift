import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class ShipModelTests: XCTestCase {
    private var rig: Rig!
    private var home: HomeModel!
    /// The pause between looks for the Mac's text; apart from the rig's presence ticker.
    private var ticker: StubTicker!
    private var model: ShipModel!

    override func setUp() async throws {
        rig = Rig(self)
        ticker = StubTicker()
        home = await rig.loadedHome(records: [Samples.session("s1", seq: 1, name: "Fix the footer", status: "idle")])
        model = ShipModel(repo: Samples.shop, sessionID: "s1", name: "Fix the footer", home: home, wait: ticker.wait, pollEvery: .seconds(2), pollLimit: 3)
        addTeardownBlock { @MainActor [ticker] in ticker?.tick() }
    }

    // MARK: Ship

    func testShipSendsEverySwitchAndTheTexts() async throws {
        model.message = "  Fix the footer  "
        model.title = "Fix the footer"
        model.body = "It overlapped the links.\n"
        model.draft = true
        let shipped = await model.ship()
        XCTAssertTrue(shipped)
        let sent = try XCTUnwrap(rig.cloud.sent.first)
        XCTAssertEqual(sent.target, "s1")
        XCTAssertEqual(Samples.args(sent.action) as NSDictionary, [
            "commit": true, "message": "Fix the footer", "push": true, "open_pr": true,
            "title": "Fix the footer", "body": "It overlapped the links.", "draft": true,
        ])
        XCTAssertEqual(home.latest(for: "s1", in: Samples.shop)?.title, "Ship Fix the footer")
        XCTAssertNil(model.error)
    }

    func testTheSwitchesAreSentAsSetAndDraftOnlyWithAPullRequest() async throws {
        model.commit = false
        model.openPR = false
        model.draft = true
        XCTAssertEqual(model.request, CloudShip(commit: false, push: true, openPR: false, draft: false))
        let shipped = await model.ship()
        XCTAssertTrue(shipped)
        XCTAssertEqual(Samples.args(try XCTUnwrap(rig.cloud.sent.first).action) as NSDictionary,
                       ["commit": false, "push": true, "open_pr": false])
    }

    func testShipWaitsForAtLeastOneSwitch() async {
        model.commit = false
        model.push = false
        model.openPR = false
        XCTAssertEqual(model.blockedReason, "Turn on at least one of Commit, Push or Open pull request.")
        XCTAssertFalse(model.canShip)
        let shipped = await model.ship()
        XCTAssertFalse(shipped)
        XCTAssertTrue(rig.cloud.sent.isEmpty)
        model.push = true
        XCTAssertNil(model.blockedReason)
    }

    func testCommittingNeedsAMessage() async {
        model.message = "  "
        XCTAssertEqual(model.blockedReason, "Write a commit message, or turn off Commit.")
        let shipped = await model.ship()
        XCTAssertFalse(shipped)
        XCTAssertTrue(rig.cloud.sent.isEmpty)
        model.commit = false
        XCTAssertNil(model.blockedReason, "pushing alone needs no message")
    }

    func testARefusedShipSaysWhy() async {
        model.message = "Fix"
        rig.cloud.failNextSend(CloudError.machineRefused("That Mac is offline."))
        let shipped = await model.ship()
        XCTAssertFalse(shipped)
        XCTAssertEqual(model.error, "That Mac is offline.")
    }

    func testNoDiffIsAskedForOrSent() async throws {
        let before = rig.cloud.calls.count
        let (task, id) = try await startDraft()
        rig.cloud.answerReply(id, Samples.shipTextReply(id, title: "Fix the footer", body: "It overlapped."))
        ticker.tick()
        await task.value
        let shipped = await model.ship()
        XCTAssertTrue(shipped)

        let calls = rig.cloud.calls.dropFirst(before).map { $0.split(separator: " ").first.map(String.init) ?? "" }
        XCTAssertTrue(Set(calls).isSubset(of: ["send", "command", "reply"]), "only the commands and their answers: \(calls)")
        XCTAssertTrue(calls.contains("reply"))
        XCTAssertEqual(calls.filter { $0 == "send" }.count, 2)
        XCTAssertEqual(rig.cloud.sent.map(\.action.name), ["session.ship_text", "session.ship"])
        let shipText = Samples.args(rig.cloud.sent[0].action)
        let ship = Samples.args(rig.cloud.sent[1].action)
        XCTAssertTrue(shipText.isEmpty)
        XCTAssertEqual(Set(ship.keys), ["commit", "message", "push", "open_pr", "title", "body"])
        XCTAssertEqual(ShipModel.changesNote, "The changes stay on your Mac; open them there to read them.")
    }

    // MARK: Draft with AI

    /// Starts Draft with AI and waits until the first look for the reply found none.
    private func startDraft() async throws -> (Task<Void, Never>, String) {
        let task = Task { await self.model.draftWithAI() }
        await eventually("the first look") { self.ticker.held == 1 }
        let id = try XCTUnwrap(home.latest(for: "s1", in: Samples.shop)).id
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.sessionShipText])
        XCTAssertEqual(Samples.args(rig.cloud.sent[0].action) as NSDictionary, [:])
        XCTAssertTrue(model.drafting)
        XCTAssertFalse(model.canShip, "Ship waits while the text is drafted")
        return (task, id)
    }

    func testDraftWithAIFillsTheTitleBodyAndAnEmptyMessageFromTheReply() async throws {
        let (task, id) = try await startDraft()
        rig.cloud.answerReply(id, Samples.shipTextReply(id, title: "Fix the footer", body: "It overlapped."))
        ticker.tick()
        await task.value
        XCTAssertEqual(model.title, "Fix the footer")
        XCTAssertEqual(model.body, "It overlapped.")
        XCTAssertEqual(model.message, "Fix the footer")
        XCTAssertNil(model.error)
        XCTAssertFalse(model.drafting)
        XCTAssertEqual(ticker.waits, [.seconds(2)])
        XCTAssertEqual(rig.cloud.calls.filter { $0.hasPrefix("reply \(id)") }.count, 2)
    }

    func testDraftWithAIKeepsAMessageAlreadyWritten() async throws {
        model.message = "My own message"
        let (task, id) = try await startDraft()
        rig.cloud.answerReply(id, Samples.shipTextReply(id, title: "Drafted", body: ""))
        ticker.tick()
        await task.value
        XCTAssertEqual(model.message, "My own message")
        XCTAssertEqual(model.title, "Drafted")
    }

    func testAnErrorReplySaysWhyAndKeepsTheTexts() async throws {
        model.title = "Mine"
        let (task, id) = try await startDraft()
        rig.cloud.answerReply(id, Samples.shipTextReply(id, error: "no changes against main"))
        ticker.tick()
        await task.value
        XCTAssertEqual(model.error, "The Mac couldn't draft the text: no changes against main")
        XCTAssertEqual(model.title, "Mine")
        XCTAssertFalse(model.drafting)
    }

    func testACommandTurnedDownWithNoReplySaysWhy() async throws {
        let (task, id) = try await startDraft()
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish(id, .rejected, message: "the errand is closed")))
        await eventually("turned down") { self.home.latest(for: "s1", in: Samples.shop)?.isFinished == true }
        ticker.tick()
        await task.value
        XCTAssertEqual(model.error, "Turned down: the errand is closed")
    }

    func testACommandDoneWithNoReplySaysSo() async throws {
        let (task, id) = try await startDraft()
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish(id, .done)))
        await eventually("done") { self.home.latest(for: "s1", in: Samples.shop)?.isFinished == true }
        ticker.tick()
        await task.value
        XCTAssertEqual(model.error, "The Mac sent no text. Try again.")
    }

    func testAReplyWrittenJustBeforeTheCommandEndedIsStillRead() async throws {
        let (task, id) = try await startDraft()
        rig.cloud.answerReply(id, Samples.shipTextReply(id, title: "Late", body: "b"))
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish(id, .done)))
        await eventually("done") { self.home.latest(for: "s1", in: Samples.shop)?.isFinished == true }
        ticker.tick()
        await task.value
        XCTAssertNil(model.error)
        XCTAssertEqual(model.title, "Late")
    }

    func testNoAnswerInTimeSaysTheMacDidNotAnswer() async throws {
        let (task, _) = try await startDraft()
        for looks in 2...3 {
            ticker.tick()
            await eventually("look \(looks)") { self.ticker.waits.count == looks }
        }
        ticker.tick()
        await task.value
        XCTAssertEqual(model.error, "The Mac didn't answer. Try again when it is online.")
        XCTAssertEqual(ticker.waits.count, 3, "at most pollLimit pauses")
    }

    func testAFailedLookForTheReplySaysWhy() async throws {
        let (task, id) = try await startDraft()
        rig.cloud.failReply(id, CloudError.machineRefused("The cloud is down."))
        ticker.tick()
        await task.value
        XCTAssertEqual(model.error, "The cloud is down.")
    }

    func testARefusedDraftCommandSaysWhy() async {
        rig.cloud.failNextSend(CloudError.machineRefused("That Mac is offline."))
        await model.draftWithAI()
        XCTAssertEqual(model.error, "That Mac is offline.")
        XCTAssertFalse(model.drafting)
        XCTAssertTrue(ticker.waits.isEmpty)
    }

    func testClosingTheSheetStopsLookingQuietly() async throws {
        let (task, _) = try await startDraft()
        task.cancel()
        await task.value
        XCTAssertNil(model.error)
        XCTAssertFalse(model.drafting)
    }
}
