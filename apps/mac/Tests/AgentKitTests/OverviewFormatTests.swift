import Foundation
import XCTest
@testable import AgentKit

final class OverviewFormatTests: XCTestCase {
    func testStartedFormatsInTheGivenZone() {
        let utc = TimeZone(identifier: "UTC")!
        XCTAssertEqual(OverviewFormat.started("2026-12-17T01:20:57Z", timeZone: utc), "Dec 17, 2026 · 1:20 AM")
        let eastern = TimeZone(identifier: "America/New_York")!
        XCTAssertEqual(OverviewFormat.started("2026-12-17T01:20:57Z", timeZone: eastern), "Dec 16, 2026 · 8:20 PM")
    }

    func testStartedAcceptsFractionalSecondsAndRejectsEmpty() {
        let utc = TimeZone(identifier: "UTC")!
        XCTAssertEqual(OverviewFormat.started("2026-12-16T20:20:57.123Z", timeZone: utc), "Dec 16, 2026 · 8:20 PM")
        XCTAssertNil(OverviewFormat.started("", timeZone: utc))
        XCTAssertNil(OverviewFormat.started("not a time", timeZone: utc))
    }

    func testActivityCountsLeavesOutZeroAndPluralises() {
        XCTAssertEqual(OverviewFormat.activityCounts(commits: 6, prs: 1, comments: 1), "6 commits · 1 PR · 1 comment")
        XCTAssertEqual(OverviewFormat.activityCounts(commits: 1, prs: 2, comments: 0), "1 commit · 2 PRs")
        XCTAssertEqual(OverviewFormat.activityCounts(commits: 0, prs: 0, comments: 0), "Nothing recorded yet")
    }

    func testChangeSizeIsNilWithoutCounts() {
        XCTAssertNil(OverviewFormat.changeSize(additions: 0, deletions: 0, files: 0))
        XCTAssertEqual(OverviewFormat.changeSize(additions: 12, deletions: 3, files: 4), "+12 −3 · 4 files")
        XCTAssertEqual(OverviewFormat.changeSize(additions: 1, deletions: 0, files: 1), "+1 −0 · 1 file")
    }

    func testCheckTallyCountsStatesInOrderAndSkipsEmpty() {
        XCTAssertNil(OverviewFormat.checkTally(states: []))
        XCTAssertEqual(OverviewFormat.checkTally(states: ["passing", "failing", "passing", "pending"]),
                       "1 failing · 1 pending · 2 passing")
        XCTAssertNil(OverviewFormat.checkTally(states: ["skipped"]))
    }
}
