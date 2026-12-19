import XCTest
@testable import AgentKit

final class TodoWorkTests: XCTestCase {
    func testPrefill() {
        let p = TodoStyle.workPrefill(title: " Speed up search ", notes: "n1", prompt: "", repo: "app")
        XCTAssertEqual(p, TodoStyle.WorkPrefill(title: "Speed up search", objective: "Speed up search\n\nn1", repo: "app"))
        // The prompt wins over the notes.
        XCTAssertEqual(TodoStyle.workPrefill(title: "t", notes: "n", prompt: "do p", repo: "").objective, "t\n\ndo p")
        XCTAssertEqual(TodoStyle.workPrefill(title: "t", notes: "", prompt: "", repo: "").objective, "t")
        let issue = TodoStyle.workPrefill(title: "t", notes: "", prompt: "", repo: "r", issueNumber: 7, issueURL: "https://x/7").objective
        XCTAssertTrue(issue.hasSuffix("This is GitHub issue #7 (https://x/7)."), issue)
    }

    func testWorkLink() {
        XCTAssertEqual(TodoStyle.workLinkSummary(title: "Search", phase: "implementing", closed: false), "Job: Search · building")
        XCTAssertEqual(TodoStyle.workLinkSummary(title: "Search", phase: "implementing", closed: true), "Job: Search · closed")
        XCTAssertEqual(TodoStyle.workLinkSummary(title: "Search", phase: "done", closed: true), "Job: Search · delivered")
        XCTAssertEqual(TodoStyle.workLinkSummary(title: "Search", phase: "new_phase", closed: false), "Job: Search · new phase")
        XCTAssertTrue(TodoStyle.canPlanAsWork(done: false, workID: ""))
        XCTAssertFalse(TodoStyle.canPlanAsWork(done: false, workID: "w1"))
        XCTAssertFalse(TodoStyle.canPlanAsWork(done: true, workID: ""))
    }
}
