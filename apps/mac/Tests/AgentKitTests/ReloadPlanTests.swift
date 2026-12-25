import Foundation
import XCTest
@testable import AgentKit

/// Which lists each daemon event reads again.
final class ReloadPlanTests: XCTestCase {
    func testEveryEventTypeTheAppHandles() {
        let want: [String: ReloadPlan] = [
            "hello": [.sessions, .works],
            "work": [.sessions, .works],
            "session": [.sessions, .works],
            "notify": [.sessions, .works],
            "toast": [.sessions, .works],
            "git": .sessions,
            "progress": .sessions,
            "chat": [],
            "bugs": [],
            "links": [],
            "todos": [],
            "cloud": [],
            "quit": [],
            "_disconnected": [],
        ]
        for (type, plan) in want {
            XCTAssertEqual(ReloadPlan.after(event: type), plan, type)
        }
    }

    func testUnknownEventsReloadNothing() {
        XCTAssertEqual(ReloadPlan.after(event: "something_new"), [])
        XCTAssertEqual(ReloadPlan.after(event: ""), [])
        XCTAssertEqual(ReloadPlan.after(event: "Session"), [], "event types are matched exactly")
    }
}
