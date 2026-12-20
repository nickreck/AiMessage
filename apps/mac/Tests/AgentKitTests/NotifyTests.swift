import XCTest
@testable import AgentKit

final class NotifyTests: XCTestCase {
    func testRoute() {
        XCTAssertEqual(NotifyRoute.route(enabled: false, windowShowing: true, viewingTarget: false), .none)
        XCTAssertEqual(NotifyRoute.route(enabled: false, windowShowing: false, viewingTarget: false), .none)
        XCTAssertEqual(NotifyRoute.route(enabled: true, windowShowing: true, viewingTarget: true), .none)
        XCTAssertEqual(NotifyRoute.route(enabled: true, windowShowing: true, viewingTarget: false), .inApp)
        XCTAssertEqual(NotifyRoute.route(enabled: true, windowShowing: false, viewingTarget: false), .system)
    }

    func testSessionText() {
        let cases: [(String, NotifyKind, String)] = [
            ("approval", .needsMe, "Needs your approval"), ("waiting", .done, "Finished, ready for review"),
            ("finished", .done, "Ready for review"), ("stopped", .needsMe, "Stopped"),
        ]
        for (status, kind, body) in cases {
            XCTAssertEqual(NotifyText.session(status: status).kind, kind, status)
            XCTAssertEqual(NotifyText.session(status: status).body, body, status)
            XCTAssertEqual(NotifyText.session(status: status, closed: true).kind, .closed, status)
            XCTAssertEqual(NotifyText.session(status: status, closed: true).body, "Closed", status)
        }
    }

    func testKinds() {
        XCTAssertEqual(Set(NotifyKind.allCases.map(\.symbol)).count, NotifyKind.allCases.count)
        for kind in NotifyKind.allCases { XCTAssertEqual(kind.opensOnClick, kind != .closed) }
    }

    func testClosedUndelivered() {
        XCTAssertTrue(NotifyText.isClosedUndelivered(closed: true, phase: "implementing"))
        XCTAssertTrue(NotifyText.isClosedUndelivered(closed: false, phase: "cancelled"))
        XCTAssertFalse(NotifyText.isClosedUndelivered(closed: true, phase: "done"))
        XCTAssertFalse(NotifyText.isClosedUndelivered(closed: false, phase: "implementing"))
    }

    func testWordingFollowsTheItemKind() {
        XCTAssertEqual(NotifyText.fallbackTitle(isWork: true), "Commission")
        XCTAssertEqual(NotifyText.fallbackTitle(isWork: false), "Errand")
        // A task that finished is ready for review; a job with the same status is worded by its entry.
        XCTAssertEqual(NotifyText.text(isWork: false, status: "finished", entry: nil, entryKind: "").body, "Ready for review")
        XCTAssertEqual(NotifyText.text(isWork: true, status: "finished", entry: nil, entryKind: "owner_question").body, "Needs your decision")
        XCTAssertEqual(NotifyText.text(isWork: true, status: "", entry: nil, entryKind: "checkpoint").body, "Update on your commission")
        let delivered = WorkEntry(["id": 3, "kind": "checkpoint", "title": "Done", "data": ["completion": true] as JSON])
        XCTAssertEqual(NotifyText.text(isWork: true, status: "", entry: delivered, entryKind: "checkpoint").body, "Delivered")
        XCTAssertEqual(NotifyText.text(isWork: true, status: "", entry: delivered, entryKind: "checkpoint").kind, .done)
    }

    func testJobTextWithoutAnEntry() {
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "owner_question").body, "Needs your decision")
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "approval_request").kind, .needsMe)
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "other").body, "Needs you")
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "other").kind, .needsMe)
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "owner_question").kind, .needsMe)
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "stalled").kind, .needsMe)
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "violation").kind, .needsMe)
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "checkpoint").kind, .update)
    }

    func testJobTextWithAnEntry() {
        let completion = WorkEntry(["id": 1, "kind": "checkpoint", "title": "Done", "data": ["completion": true] as JSON])
        let cap = WorkEntry(["id": 2, "kind": "checkpoint", "title": "Cap", "data": ["checkpoint_kind": "cost_cap"] as JSON])
        let generic = WorkEntry(["id": 3, "kind": "checkpoint", "title": "PR opened"])
        let plan = WorkEntry(["id": 4, "kind": "approval_request", "title": "Plan"])
        XCTAssertEqual(NotifyText.job(entry: completion, entryKind: "checkpoint").kind, .done)
        XCTAssertEqual(NotifyText.job(entry: cap, entryKind: "checkpoint").kind, .needsMe)
        XCTAssertEqual(NotifyText.job(entry: generic, entryKind: "checkpoint").kind, .update)
        XCTAssertEqual(NotifyText.job(entry: plan, entryKind: "approval_request").kind, .needsMe)
        // Closed without a delivery wins; a delivery stays done.
        XCTAssertEqual(NotifyText.job(entry: generic, entryKind: "checkpoint", closedUndelivered: true).kind, .closed)
        XCTAssertEqual(NotifyText.job(entry: generic, entryKind: "checkpoint", closedUndelivered: true).body, "Closed")
        XCTAssertEqual(NotifyText.job(entry: completion, entryKind: "checkpoint", closedUndelivered: false).kind, .done)
    }
}
