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
        XCTAssertEqual(NotifyText.session(status: "approval").body, "Needs your approval")
        XCTAssertEqual(NotifyText.session(status: "waiting").body, "Waiting for you")
        XCTAssertEqual(NotifyText.session(status: "waiting").kind, .needsMe)
        XCTAssertEqual(NotifyText.session(status: "finished").body, "Ready for review")
        XCTAssertEqual(NotifyText.session(status: "finished").kind, .finished)
        XCTAssertEqual(NotifyText.session(status: "stopped").body, "Stopped")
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
        XCTAssertEqual(NotifyText.text(isWork: true, status: "", entry: delivered, entryKind: "checkpoint").kind, .finished)
    }

    func testJobTextWithoutAnEntry() {
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "owner_question").body, "Needs your decision")
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "approval_request").kind, .needsMe)
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "other").body, "Needs you")
    }
}
