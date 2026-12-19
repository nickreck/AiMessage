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
        XCTAssertEqual(NotifyText.session(status: "approval", developer: true).body, "Needs your approval")
        XCTAssertEqual(NotifyText.session(status: "waiting", developer: true).body, "Waiting for you")
        XCTAssertEqual(NotifyText.session(status: "waiting", developer: false).kind, .needsMe)
        XCTAssertEqual(NotifyText.session(status: "finished", developer: true).body, "Finished")
        XCTAssertEqual(NotifyText.session(status: "finished", developer: false).body, "Delivered")
        XCTAssertEqual(NotifyText.session(status: "finished", developer: false).kind, .finished)
    }

    func testJobTextWithoutAnEntry() {
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "owner_question").body, "Needs your decision")
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "approval_request").kind, .needsMe)
        XCTAssertEqual(NotifyText.job(entry: nil, entryKind: "other").body, "Needs you")
    }
}
