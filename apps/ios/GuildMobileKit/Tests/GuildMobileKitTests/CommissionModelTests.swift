import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class CommissionModelTests: XCTestCase {
    private var transport: StubTransport!
    private var model: CommissionModel!

    static let question: JSON = [
        "id": 7, "kind": "owner_question", "body": "Which payment provider?",
        "data": ["questions": [["question": "Which provider?", "options": [["label": "Stripe"], ["label": "Adyen"]]]]],
    ]
    static let approval: JSON = ["id": 8, "kind": "approval_request", "title": "Plan v2", "data": ["kind": "plan", "version": 2]]
    static let budget: JSON = ["id": 9, "kind": "approval_request", "data": ["kind": "budget", "version": 2]]
    static let progress: JSON = ["id": 3, "kind": "progress", "body": "Started the checkout piece"]

    static func page(phase: String = "awaiting_approval", open: [JSON] = [question, approval, budget]) -> JSON {
        ["work": ["id": "w1", "title": "Checkout", "phase": phase, "plan_version": 2],
         "plan": ["version": 1, "body": "# Old plan", "state": "approved"],
         "proposed_plan": ["version": 2, "body": "# New plan", "state": "proposed"],
         "open_items": open + [["id": 10, "kind": "consult", "body": "for the master"]], "needs_you": open.count]
    }

    override func setUp() async throws {
        transport = StubTransport()
        transport.answer("GET", "/v1/work/w1", Self.page())
        transport.answer("GET", "/v1/work/w1/entries", ["entries": [Self.progress], "last": 3])
        model = CommissionModel(id: "w1", connection: connection(transport))
        await model.load()
    }

    func testItShowsThePlanWaitingForApprovalAndWhatWaitsOnThePerson() {
        XCTAssertNil(model.error)
        XCTAssertEqual(model.plan?.body, "# New plan")
        XCTAssertEqual(model.waiting.map(\.id), [7, 8, 9], "the master's own items are left out")
        XCTAssertEqual(model.waiting.map(CommissionModel.decision), [.answer, .approvePlan, .onMac])
        XCTAssertEqual(model.activity.map(\.headline).count, 1)
        XCTAssertEqual(transport.requests.map(\.path), ["/v1/work/w1", "/v1/work/w1/entries?after=0&limit=200"])
    }

    func testTheLedgerIsFetchedFromWhereItLeftOff() async {
        await model.load()
        XCTAssertEqual(transport.requests.last?.path, "/v1/work/w1/entries?after=3&limit=200")
        XCTAssertEqual(model.feed.entries.count, 1, "an entry fetched twice is held once")
    }

    func testAClosedCommissionWaitsOnNobody() async {
        transport.answer("GET", "/v1/work/w1", Self.page(phase: "cancelled"))
        await model.load()
        XCTAssertTrue(model.waiting.isEmpty)
    }

    func testAnsweringWithAnOptionPostsTheAnswerKeyedByQuestion() async throws {
        let entry = try XCTUnwrap(model.waiting.first)
        var choices = ChatAnswers()
        choices.pick(entry.questions[0], "Stripe")
        let done = await model.answer(entry, choices: choices)
        XCTAssertTrue(done)
        XCTAssertEqual(transport.posts, [.init(method: "POST", path: "/v1/work/w1/answer",
                                               body: #"{"answers":{"Which provider?":"Stripe"},"entry":7}"#)])
    }

    func testAnsweringInOwnWordsPostsTheText() async throws {
        let entry = try XCTUnwrap(model.waiting.first)
        let empty = await model.answer(entry, text: "  \n")
        XCTAssertFalse(empty)
        XCTAssertTrue(transport.posts.isEmpty, "an empty answer is not sent")
        await model.answer(entry, text: "  Use whichever is cheaper ")
        XCTAssertEqual(transport.posts, [.init(method: "POST", path: "/v1/work/w1/answer",
                                               body: #"{"entry":7,"text":"Use whichever is cheaper"}"#)])
    }

    func testLeavingTheChoiceToTheMasterPostsYouDecide() async throws {
        await model.leaveToMaster(try XCTUnwrap(model.waiting.first))
        XCTAssertEqual(transport.posts, [.init(method: "POST", path: "/v1/work/w1/answer", body: #"{"entry":7,"you_decide":true}"#)])
    }

    func testApprovingPostsThePlanVersion() async {
        transport.answer("POST", "/v1/work/w1/approve", Self.page(phase: "ready", open: []))
        let done = await model.approve(model.waiting[1])
        XCTAssertTrue(done)
        XCTAssertEqual(transport.posts, [.init(method: "POST", path: "/v1/work/w1/approve", body: #"{"version":2}"#)])
        XCTAssertTrue(model.waiting.isEmpty, "the page the Mac answers with replaces the old one")
    }

    func testRejectingPostsTheVersionAndTheReason() async {
        await model.reject(model.waiting[1], reason: " Keep the old checkout \n")
        XCTAssertEqual(transport.posts, [.init(method: "POST", path: "/v1/work/w1/reject",
                                               body: #"{"reason":"Keep the old checkout","version":2}"#)])
    }

    func testSendingBackNeedsAReason() async {
        let done = await model.reject(model.waiting[1], reason: " \n ")
        XCTAssertFalse(done)
        XCTAssertTrue(transport.posts.isEmpty, "an empty reason is not sent")
    }

    func testAFailedActionSaysWhyAndReportsFailure() async {
        transport.fail("POST", "/v1/work/w1/approve", DaemonError.http(409, "this plan was already approved", Data()))
        let done = await model.approve(model.waiting[1])
        XCTAssertFalse(done)
        XCTAssertEqual(model.error, "this plan was already approved")
        XCTAssertFalse(model.acting)
    }

    func testOnlyItsOwnWorkEventsReloadIt() async {
        let before = transport.requests.count
        model.receive(MacEvent(Events.event("work", ["id": "other"]))!)
        XCTAssertNil(model.reloader.running)
        model.receive(MacEvent(Events.event("work", ["id": "w1"]))!)
        await model.reloader.running?.value
        XCTAssertEqual(transport.requests.count, before + 2)
    }
}
