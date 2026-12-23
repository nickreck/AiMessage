import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class ChatModelTests: XCTestCase {
    private var rig: Rig!
    private var home: HomeModel!
    private var model: ChatModel!

    override func setUp() async throws {
        rig = Rig(self)
        home = await rig.loadedHome(records: [
            Samples.session("s1", seq: 1, name: "Fix the footer"),
            Samples.chat("s1", 1, seq: 2, parts: [["type": "text", "text": "On it."], ["type": "attachment", "name": "shot.png"]]),
            Samples.chat("s1", 0, seq: 3, role: "user", parts: [["type": "text", "text": "Fix the footer"]]),
            Samples.chat("s2", 0, seq: 4, parts: [["type": "text", "text": "another errand"]]),
        ])
        model = ChatModel(repo: Samples.shop, sessionID: "s1", home: home)
    }

    func testItShowsTheSessionsMessagesInOrder() {
        XCTAssertEqual(model.name, "Fix the footer")
        XCTAssertEqual(model.statusText, "Working")
        XCTAssertEqual(model.messages.map(\.index), [0, 1])
        XCTAssertEqual(model.messages[1].parts, [.text("On it."), .attachment(name: "shot.png")])
        XCTAssertTrue(model.canSend)
        XCTAssertTrue(model.permissions.isEmpty)
        XCTAssertFalse(model.answersOnTheMac)
    }

    func testNewAndDeletedMessagesArriveByTheFeed() async throws {
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.chat("s1", 2, seq: 5, parts: [["type": "text", "text": "Done."]]).record))
        await eventually("the new message") { self.model.messages.count == 3 }
        feed.continuation.yield(.record(Samples.record("chat", "s1/1", seq: 6, body: nil).record))
        await eventually("the deleted message goes") { self.model.messages.map(\.index) == [0, 2] }
    }

    func testASessionMadePrivateIsNoLongerShown() async throws {
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.record("session", "s1", seq: 5, body: nil).record))
        await eventually("gone") { self.model.session == nil }
        XCTAssertFalse(model.canSend)
        XCTAssertEqual(model.name, "Errand")
    }

    func testAWaitNotListedIsAnsweredOnTheMac() async throws {
        // A question to the person (AskUserQuestion) is never in pending_permissions.
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.session("s1", seq: 5, status: "approval").record))
        await eventually("waiting") { self.model.answersOnTheMac }
        XCTAssertTrue(model.permissions.isEmpty)
    }

    // MARK: Permission requests

    /// Puts the errand in wait for the steps given, by the feed, as its Mac sends them.
    private func waitFor(_ permissions: [[String: Any]], seq: Int64 = 5) async throws {
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.session("s1", seq: seq, status: "approval", permissions: permissions).record))
        await eventually("the requests") { self.model.permissions.map(\.id) == permissions.map { $0["id"] as! String } }
    }

    private func permission(_ id: String) throws -> CloudPermission {
        try XCTUnwrap(model.permissions.first { $0.id == id })
    }

    func testTheListedStepsAreShownInsteadOfTheMacNote() async throws {
        try await waitFor([Samples.permission("p1"), Samples.permission("p2", tool: "Edit", summary: "src/app.swift")])
        XCTAssertEqual(model.permissions.map(\.tool), ["Bash", "Edit"])
        XCTAssertEqual(model.permissions.map(\.summary), ["ls", "src/app.swift"])
        XCTAssertFalse(model.answersOnTheMac)
        XCTAssertFalse(model.isAnswering(try permission("p1")))
    }

    func testAllowPostsTheRequestsIdWithAKey() async throws {
        try await waitFor([Samples.permission("p1")])
        await model.answer(try permission("p1"), allow: true)
        let sent = try XCTUnwrap(rig.cloud.sent.first)
        XCTAssertEqual(rig.cloud.sent.count, 1)
        XCTAssertEqual(sent.action, .chatPermission(id: "p1", allow: true))
        XCTAssertEqual(Samples.args(sent.action) as NSDictionary, ["id": "p1", "allow": true])
        XCTAssertEqual(sent.target, "s1")
        XCTAssertEqual(sent.repo, Samples.shop)
        XCTAssertFalse(sent.idemKey.isEmpty)
        XCTAssertEqual(model.lastCommand?.title, "Allow Bash: ls")
        XCTAssertEqual(model.lastCommand?.statusText, "Waiting for the Mac that runs it…")
        XCTAssertNil(model.error)
    }

    func testDenyPostsAllowFalse() async throws {
        try await waitFor([Samples.permission("p1")])
        await model.answer(try permission("p1"), allow: false)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.chatPermission(id: "p1", allow: false)])
        XCTAssertEqual(Samples.args(rig.cloud.sent[0].action) as NSDictionary, ["id": "p1", "allow": false])
        XCTAssertEqual(model.lastCommand?.title, "Deny Bash: ls")
    }

    func testTheButtonsNameTheStep() throws {
        let bare: CloudPermission = Samples.decode(["id": "p1", "tool": "", "summary": ""])
        let toolOnly: CloudPermission = Samples.decode(["id": "p2", "tool": "WebFetch"])
        XCTAssertEqual(ChatModel.answerTitle(bare, allow: true), "Allow the step")
        XCTAssertEqual(ChatModel.answerTitle(toolOnly, allow: false), "Deny WebFetch")
    }

    func testADoubleTapSendsOneAnswer() async throws {
        try await waitFor([Samples.permission("p1")])
        let request = try permission("p1")
        rig.cloud.holdSends()
        let first = Task { await self.model.answer(request, allow: true) }
        await eventually("the first tap reaches the cloud") { self.rig.cloud.sent.count == 1 }
        XCTAssertTrue(model.isAnswering(request))
        // Run apart, so a tap that does get sent waits at the held cloud and fails the wait.
        var laterTapsReturned = false
        Task {
            await self.model.answer(request, allow: true)
            await self.model.answer(request, allow: false)
            laterTapsReturned = true
        }
        await eventually("the later taps return without sending") { laterTapsReturned }
        rig.cloud.releaseSends()
        await first.value
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.chatPermission(id: "p1", allow: true)])
        XCTAssertEqual(home.sent.count, 1)
    }

    func testAnAnswerWaitingForTheMacIsNotSentAgain() async throws {
        try await waitFor([Samples.permission("p1"), Samples.permission("p2")])
        await model.answer(try permission("p1"), allow: true)
        XCTAssertTrue(model.isAnswering(try permission("p1")), "pending on the Mac")
        await model.answer(try permission("p1"), allow: false)
        XCTAssertEqual(rig.cloud.sent.count, 1)

        XCTAssertFalse(model.isAnswering(try permission("p2")), "each request is answered on its own")
        await model.answer(try permission("p2"), allow: true)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.chatPermission(id: "p1", allow: true), .chatPermission(id: "p2", allow: true)])
        XCTAssertNotEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey)
    }

    func testAnAnswerSomeoneElseGaveFirstSaysSo() async throws {
        try await waitFor([Samples.permission("p1")])
        await model.answer(try permission("p1"), allow: true)
        let command = try XCTUnwrap(model.lastCommand)
        try XCTUnwrap(rig.cloud.feed(Samples.shop)).continuation
            .yield(.commandResult(rig.cloud.finish(command.id, .rejected, message: "already answered")))
        await eventually("turned down") { self.model.lastCommand?.status == .rejected }
        XCTAssertEqual(model.lastCommand?.statusText, "Turned down: already answered")
        XCTAssertFalse(model.isAnswering(try permission("p1")))
    }

    func testAnAnswerThatFailedSaysWhyAndCanBeSentAgain() async throws {
        try await waitFor([Samples.permission("p1")])
        await model.answer(try permission("p1"), allow: true)
        let command = try XCTUnwrap(model.lastCommand)
        try XCTUnwrap(rig.cloud.feed(Samples.shop)).continuation
            .yield(.commandResult(rig.cloud.finish(command.id, .failed, message: "the session is not running")))
        await eventually("failed") { self.model.lastCommand?.status == .failed }
        XCTAssertEqual(model.lastCommand?.statusText, "Didn't work: the session is not running")
        XCTAssertFalse(model.isAnswering(try permission("p1")))

        await model.answer(try permission("p1"), allow: true)
        XCTAssertEqual(rig.cloud.sent.count, 2)
        XCTAssertNotEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey, "a finished answer is not reused")
    }

    func testARefusedAnswerSaysWhyAndFreesTheButtons() async throws {
        try await waitFor([Samples.permission("p1")])
        rig.cloud.failNextSend(CloudError.notOwner("another Mac"))
        await model.answer(try permission("p1"), allow: true)
        XCTAssertEqual(model.error, "Another Mac runs this item.")
        XCTAssertFalse(model.isAnswering(try permission("p1")))
        XCTAssertTrue(home.sent.isEmpty)
    }

    func testAStepNoLongerListedLosesItsButtons() async throws {
        try await waitFor([Samples.permission("p1"), Samples.permission("p2")])
        let answered = try permission("p1")
        try XCTUnwrap(rig.cloud.feed(Samples.shop)).continuation
            .yield(.record(Samples.session("s1", seq: 6, status: "approval", permissions: [Samples.permission("p2")]).record))
        await eventually("p1 goes") { self.model.permissions.map(\.id) == ["p2"] }
        await model.answer(answered, allow: true)
        XCTAssertTrue(rig.cloud.sent.isEmpty, "a request no longer waiting is not answered")

        try XCTUnwrap(rig.cloud.feed(Samples.shop)).continuation
            .yield(.record(Samples.session("s1", seq: 7, permissions: []).record))
        await eventually("all answered") { self.model.permissions.isEmpty }
        XCTAssertFalse(model.answersOnTheMac)
    }

    func testSendingPostsTheMessageAndClearsTheDraft() async throws {
        model.draft = "  Make it blue \n"
        await model.send()
        let sent = try XCTUnwrap(rig.cloud.sent.first)
        XCTAssertEqual(sent.action, .chatSend(text: "Make it blue"))
        XCTAssertEqual(sent.target, "s1")
        XCTAssertEqual(sent.repo, Samples.shop)
        XCTAssertFalse(sent.idemKey.isEmpty)
        XCTAssertEqual(model.draft, "")
        XCTAssertEqual(model.lastCommand?.title, "Message to Fix the footer")
        XCTAssertNil(model.error)

        await model.send()
        XCTAssertEqual(rig.cloud.sent.count, 1, "an empty draft is not sent")
    }

    func testADoubleTapSendsOneMessage() async {
        model.draft = "Make it blue"
        rig.cloud.holdSends()
        let first = Task { await self.model.send() }
        let second = Task { await self.model.send() }
        await eventually("both taps reach the cloud") { self.rig.cloud.sent.count == 2 }
        rig.cloud.releaseSends()
        _ = await (first.value, second.value)
        XCTAssertEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey)
        XCTAssertEqual(home.sent.count, 1)
        XCTAssertEqual(model.draft, "")
    }

    func testTheSameWordsSentAgainLaterAreANewMessage() async throws {
        model.draft = "yes"
        await model.send()
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish(try XCTUnwrap(model.lastCommand).id, .done)))
        await eventually("done") { self.model.lastCommand?.status == .done }
        model.draft = "yes"
        await model.send()
        XCTAssertNotEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey)
    }

    func testAFailedSendKeepsTheDraftAndSaysWhy() async {
        rig.cloud.failNextSend(CloudError.notOwner("another Mac"))
        model.draft = "Make it blue"
        await model.send()
        XCTAssertEqual(model.error, "Another Mac runs this item.")
        XCTAssertEqual(model.draft, "Make it blue")
        XCTAssertFalse(model.sending)
    }

    func testAFinishedErrandTakesNoMessages() async throws {
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.session("s1", seq: 5, status: "finished").record))
        await eventually("finished") { !self.model.canSend }
        model.draft = "more"
        await model.send()
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    // MARK: Status strip, Stop and Close, read-only

    private func show(_ record: RawRecord) async throws {
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(record.record))
    }

    private func richSession(status: String = "working", closed: Bool = false, workID: String = "") -> RawRecord {
        Samples.session("s1", seq: 9, status: status, workID: workID, closed: closed,
                        extra: ["cost_usd": 1.5, "context_left_pct": 40, "branch": "fix-footer",
                                "pr_url": "https://github.com/octo/shop/pull/7"])
    }

    func testTheStripShowsCostAndPullRequestToEveryoneAndTheRestToEngineers() async throws {
        try await show(richSession())
        await eventually("the cost") { self.model.strip.first == "$1.50" }
        XCTAssertEqual(model.strip, ["$1.50", "sonnet", "fix-footer", "40% context left"])
        XCTAssertEqual(model.pullRequest?.absoluteString, "https://github.com/octo/shop/pull/7")

        model.audience = .domainExpert
        XCTAssertEqual(model.strip, ["$1.50"], "no model, branch or context for a domain expert")
        XCTAssertNotNil(model.pullRequest)
    }

    func testStopSendsChatInterruptWhileWorking() async throws {
        XCTAssertTrue(model.canStop)
        let stopped = await model.stop()
        XCTAssertTrue(stopped)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.chatInterrupt])
        XCTAssertEqual(rig.cloud.sent.first?.target, "s1")
    }

    func testStopIsHiddenWhenTheAgentIsNotWorking() async throws {
        try await show(richSession(status: "idle"))
        await eventually("idle") { self.model.session?.status == "idle" }
        XCTAssertFalse(model.canStop)
    }

    func testCloseSendsSessionClose() async {
        let closed = await model.close()
        XCTAssertTrue(closed)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.sessionClose])
    }

    func testARefusedStopSaysWhy() async {
        rig.cloud.failNextSend(CloudError.machineRefused("That Mac is offline."))
        let stopped = await model.stop()
        XCTAssertFalse(stopped)
        XCTAssertEqual(model.error, "That Mac is offline.")
    }

    func testAClosedErrandIsReadOnly() async throws {
        try await show(richSession(status: "finished", closed: true))
        await eventually("closed") { self.model.isReadOnly }
        XCTAssertFalse(model.canSend)
        XCTAssertFalse(model.canStop)
        let stopped = await model.stop()
        let closed = await model.close()
        XCTAssertFalse(stopped || closed)
        model.draft = "more"
        await model.send()
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    func testACommissionsAgentIsReadOnly() async throws {
        try await show(richSession(workID: "w1"))
        await eventually("an agent") { self.model.isReadOnly }
        XCTAssertFalse(model.canSend)
        XCTAssertFalse(model.canStop)
        let closed = await model.close()
        XCTAssertFalse(closed)
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    func testAnErrandIsNotReadOnly() {
        XCTAssertFalse(model.isReadOnly)
    }

    func testTheStripHasNoPullRequestOrContextWhenTheMacSentNone() {
        XCTAssertNil(model.pullRequest, "no pr_url, no Pull request row")
        XCTAssertEqual(model.strip, ["$0.00", "sonnet"])
        XCTAssertFalse(model.strip.contains { $0.contains("context left") })
    }

    func testARefusedCloseSaysWhyAndChangesNothingElse() async {
        rig.cloud.failNextSend(CloudError.machineRefused("That Mac is offline."))
        let closed = await model.close()
        XCTAssertFalse(closed)
        XCTAssertEqual(model.error, "That Mac is offline.")
        XCTAssertFalse(model.isReadOnly)
        XCTAssertTrue(model.canSend)
    }

    func testTypingMarksTheItemActive() async throws {
        home.look(at: .errand(repo: Samples.shop, id: "s1"))
        await eventually("the first put") { self.rig.cloud.presencePuts.count == 1 }
        XCTAssertEqual(rig.cloud.presencePuts.last?.items, [CloudPresenceItem(kind: CloudKind.session, id: "s1")])
        await eventually("waiting") { self.rig.ticker.held == 1 }
        model.noteTyping()
        rig.ticker.tick()
        await eventually("the next put") { self.rig.cloud.presencePuts.count == 2 }
        XCTAssertEqual(rig.cloud.presencePuts.last?.items, [CloudPresenceItem(kind: CloudKind.session, id: "s1", active: true)])
    }
    // MARK: Reopen, Ship and Merge

    private func prSession(state: String, closed: Bool = false, workID: String = "") -> RawRecord {
        Samples.session("s1", seq: 9, status: "idle", workID: workID, closed: closed,
                        extra: ["pr_url": "https://github.com/octo/shop/pull/7", "pr_state": state])
    }

    func testAClosedErrandOffersReopenAndSendsSessionReopen() async throws {
        XCTAssertFalse(model.canReopen, "an open errand has nothing to reopen")
        let early = await model.reopen()
        XCTAssertFalse(early)
        XCTAssertTrue(rig.cloud.sent.isEmpty)

        try await show(richSession(status: "finished", closed: true))
        await eventually("closed") { self.model.canReopen }
        XCTAssertTrue(model.isReadOnly)
        XCTAssertFalse(model.canShip)
        let reopened = await model.reopen()
        XCTAssertTrue(reopened)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.sessionReopen])
        XCTAssertEqual(Samples.args(rig.cloud.sent[0].action) as NSDictionary, [:])
        XCTAssertEqual(rig.cloud.sent.first?.target, "s1")
        XCTAssertEqual(model.lastCommand?.title, "Reopen Fix the footer")
    }

    func testAnErrandWithNoNameIsCalledErrand() {
        let unnamed: CloudSession = Samples.decode(["id": "s9", "name": "", "status": "idle"])
        XCTAssertEqual(ChatModel.errandName(unnamed), "Errand")
        XCTAssertEqual(ChatModel.errandName(nil), "Errand")
        XCTAssertEqual(HistoryEntry(repo: Samples.shop, session: unnamed).name, "Errand")
    }

    func testAClosedCommissionAgentCannotBeReopened() async throws {
        try await show(richSession(status: "finished", closed: true, workID: "w1"))
        await eventually("an agent") { self.model.session?.closed == true }
        XCTAssertFalse(model.canReopen)
        let reopened = await model.reopen()
        XCTAssertFalse(reopened)
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    func testARefusedReopenSaysWhy() async throws {
        try await show(richSession(status: "finished", closed: true))
        await eventually("closed") { self.model.canReopen }
        rig.cloud.failNextSend(CloudError.machineRefused("That Mac is offline."))
        let reopened = await model.reopen()
        XCTAssertFalse(reopened)
        XCTAssertEqual(model.error, "That Mac is offline.")
    }

    func testShipShowsOnlyOnAnErrandThePersonDirects() async throws {
        XCTAssertTrue(model.canShip)
        XCTAssertEqual(model.shipSheet().sessionID, "s1")
        XCTAssertEqual(model.shipSheet().name, "Fix the footer")
        try await show(richSession(workID: "w1"))
        await eventually("an agent") { self.model.isReadOnly }
        XCTAssertFalse(model.canShip)
    }

    func testMergeShowsForAnOpenPullRequestAndSendsSessionMerge() async throws {
        XCTAssertFalse(model.canMerge, "no pull request, no Merge")
        try await show(prSession(state: "OPEN"))
        await eventually("the pull request") { self.model.canMerge }
        let merged = await model.merge()
        XCTAssertTrue(merged)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.sessionMerge])
        XCTAssertEqual(Samples.args(rig.cloud.sent[0].action) as NSDictionary, [:])
        XCTAssertEqual(model.lastCommand?.title, "Merge the pull request of Fix the footer")
    }

    func testMergeIsHiddenWhenThePullRequestIsNotOpenOrTheErrandIsReadOnly() async throws {
        let feed = try await unwrap(rig.openFeed())
        let cases: [(RawRecord, String)] = [
            (prSession(state: "MERGED"), "merged"),
            (prSession(state: "CLOSED"), "closed without merging"),
            (prSession(state: "OPEN", closed: true), "a closed errand"),
            (prSession(state: "OPEN", workID: "w1"), "a commission's agent"),
        ]
        for (seq, (record, why)) in cases.enumerated() {
            var json = record.json
            json["seq"] = Int64(20 + seq)
            json["version"] = Int64(20 + seq)
            feed.continuation.yield(.record(RawRecord(json: json).record))
            await eventually(why) { self.home.mirrors[Samples.shop]?.seq == Int64(20 + seq) }
            XCTAssertFalse(model.canMerge, why)
            let merged = await model.merge()
            XCTAssertFalse(merged, why)
        }
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    func testARefusedMergeSaysWhy() async throws {
        try await show(prSession(state: "OPEN"))
        await eventually("the pull request") { self.model.canMerge }
        rig.cloud.failNextSend(CloudError.machineRefused("The pull request has conflicts."))
        let merged = await model.merge()
        XCTAssertFalse(merged)
        XCTAssertEqual(model.error, "The pull request has conflicts.")
    }
}
