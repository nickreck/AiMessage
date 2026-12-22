import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class CommissionModelTests: XCTestCase {
    private var rig: Rig!
    private var home: HomeModel!
    private var model: CommissionModel!

    static func checkout(seq: Int64 = 1, phase: String = "awaiting_approval", status: String = "open") -> RawRecord {
        Samples.work("w1", seq: seq, title: "Checkout", phase: phase, status: status,
                     questions: [Samples.question(entry: 7, "Which provider?", options: ["Stripe", "Adyen"]),
                                 Samples.question(entry: 7, "Which currency?", options: ["EUR", "USD"]),
                                 Samples.question(entry: 9, "Anything else?")],
                     plan: 2,
                     entries: [["id": 3, "kind": "progress", "title": "Planned", "body": "Three pieces"],
                               ["id": 4, "kind": "owner_question", "body": "Which provider?"]])
    }

    override func setUp() async throws {
        rig = Rig(self)
        home = await rig.loadedHome(records: [Self.checkout()])
        model = CommissionModel(repo: Samples.shop, id: "w1", home: home)
    }

    func testItShowsThePlanWaitingAndTheQuestionsByEntry() {
        XCTAssertEqual(model.work?.title, "Checkout")
        XCTAssertEqual(model.planWaiting?.version, 2)
        XCTAssertEqual(model.questions.map(\.entry), [7, 9])
        XCTAssertEqual(model.questions[0].parts.map(\.text), ["Which provider?", "Which currency?"])
        XCTAssertEqual(model.questions[0].context, "For checkout")
        XCTAssertFalse(model.questions[0].isFreeText)
        XCTAssertTrue(model.questions[1].isFreeText)
        XCTAssertEqual(model.activity.map(\.id), [4, 3], "newest first")
        XCTAssertFalse(model.isReadOnly)
    }

    func testAClosedCommissionWaitsOnNobody() async throws {
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Self.checkout(seq: 2, phase: "cancelled").record))
        await eventually("cancelled") { self.model.isReadOnly }
        XCTAssertTrue(model.questions.isEmpty)
        XCTAssertNil(model.planWaiting)
    }

    func testAMissingCommissionIsReadOnly() {
        let gone = CommissionModel(repo: Samples.shop, id: "nope", home: home)
        XCTAssertNil(gone.work)
        XCTAssertTrue(gone.isReadOnly)
        XCTAssertTrue(gone.questions.isEmpty)
    }

    func testAnsweringWithOptionsSendsTheAnswersKeyedByQuestion() async throws {
        let incomplete = await model.answer(model.questions[0], choices: ["Which provider?": "Stripe", "Which currency?": " "])
        XCTAssertFalse(incomplete)
        XCTAssertTrue(rig.cloud.sent.isEmpty, "every part needs an answer")

        let done = await model.answer(model.questions[0], choices: ["Which provider?": "Stripe", "Which currency?": " EUR "])
        XCTAssertTrue(done)
        let sent = try XCTUnwrap(rig.cloud.sent.first)
        XCTAssertEqual(sent.action, .workAnswer(entry: 7, answers: ["Which provider?": "Stripe", "Which currency?": "EUR"]))
        XCTAssertEqual(sent.target, "w1")
        XCTAssertEqual(sent.repo, Samples.shop)
        XCTAssertFalse(sent.idemKey.isEmpty)
        XCTAssertEqual(model.lastCommand?.title, "Answer a question on Checkout")
        XCTAssertEqual(model.lastCommand?.statusText, "Waiting for the Mac that runs it…")
    }

    func testAnsweringInOwnWordsSendsTheText() async {
        let empty = await model.answer(model.questions[1], text: " \n ")
        XCTAssertFalse(empty)
        await model.answer(model.questions[1], text: "  Use whichever is cheaper ")
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workAnswer(entry: 9, text: "Use whichever is cheaper")])
    }

    func testLeavingTheChoiceToTheMasterSendsYouDecide() async {
        await model.leaveToMaster(model.questions[0])
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workAnswer(entry: 7, youDecide: true)])
    }

    func testApprovingAndSendingBackNameThePlanVersion() async throws {
        let plan = try XCTUnwrap(model.planWaiting)
        let noReason = await model.reject(plan, reason: " \n ")
        XCTAssertFalse(noReason)
        XCTAssertTrue(rig.cloud.sent.isEmpty, "sending back needs a reason")
        await model.reject(plan, reason: " Keep the old checkout \n")
        await model.approve(plan)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workReject(version: 2, reason: "Keep the old checkout"),
                                                     .workApprove(version: 2)])
        XCTAssertNotEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey, "two actions are two commands")
    }

    func testMessagingTheMasterSendsTheText() async {
        let empty = await model.message("  ")
        XCTAssertFalse(empty)
        await model.message(" Please hurry ")
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workMessage(text: "Please hurry")])
        XCTAssertEqual(model.lastCommand?.title, "Message the master of Checkout")
    }

    func testADoubleTapSendsOneCommand() async throws {
        let plan = try XCTUnwrap(model.planWaiting)
        rig.cloud.holdSends()
        let first = Task { await self.model.approve(plan) }
        let second = Task { await self.model.approve(plan) }
        await eventually("both taps reach the cloud") { self.rig.cloud.sent.count == 2 }
        rig.cloud.releaseSends()
        _ = await (first.value, second.value)

        XCTAssertEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey, "the second tap reuses the key")
        XCTAssertEqual(home.sent.count, 1, "the cloud keeps one command, and so does the list")
    }

    func testARetryAfterALostAnswerReusesTheKeyButOneAfterTheResultDoesNot() async throws {
        let plan = try XCTUnwrap(model.planWaiting)
        rig.cloud.failNextSend(CloudError.unreachable("offline"))
        let lost = await model.approve(plan)
        XCTAssertFalse(lost)
        XCTAssertEqual(model.error, "Can't reach Guild cloud.")
        await model.approve(plan)
        XCTAssertNil(model.error)
        XCTAssertEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey, "the cloud may have the first one")

        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish(try XCTUnwrap(model.lastCommand).id, .done)))
        await eventually("done") { self.model.lastCommand?.status == .done }
        await model.approve(plan)
        XCTAssertNotEqual(rig.cloud.sent[2].idemKey, rig.cloud.sent[1].idemKey, "a finished command is not sent again")
    }

    func testARefusedCommandSaysWhyAndTheNextTryIsANewOne() async throws {
        let plan = try XCTUnwrap(model.planWaiting)
        rig.cloud.failNextSend(CloudError.noRepoAccess("needs push"))
        let refused = await model.approve(plan)
        XCTAssertFalse(refused)
        XCTAssertEqual(model.error, "Your GitHub account can't do this in that repo.")
        XCTAssertFalse(model.acting)
        await model.approve(plan)
        XCTAssertNotEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey)
    }
}
