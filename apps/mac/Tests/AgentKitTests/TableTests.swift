import XCTest
@testable import AgentKit

final class TableTests: XCTestCase {
    func testNumericCells() {
        for cell in ["1h 20m", "$1.20", "+120 −30", "42", "-3", "~12%", "#42", "2026-12-09", "(7)"] {
            XCTAssertTrue(looksNumeric(cell), cell)
        }
        for cell in ["", "-", "none / none tokens", "Merged", "api", "Typed"] {
            XCTAssertFalse(looksNumeric(cell), cell)
        }
    }

    func testNumericColumnIgnoresBlanksAndDashes() {
        XCTAssertTrue(isNumericColumn(["1h", "", "-", "20m"]))
        XCTAssertFalse(isNumericColumn(["1h", "api", "20m"]))
        XCTAssertFalse(isNumericColumn(["", "-"]), "a column with no values is not numeric")
    }

    func testPullRequestStateWords() {
        XCTAssertEqual(pullRequestState("MERGED", draft: false), "Merged")
        XCTAssertEqual(pullRequestState("OPEN", draft: true), "Draft")
        XCTAssertEqual(pullRequestState("OPEN", draft: false), "Open")
        XCTAssertEqual(pullRequestState("CLOSED", draft: false), "Closed")
        XCTAssertEqual(pullRequestState("", draft: false), "-", "older daemons send no state")
        XCTAssertEqual(pullRequestStateTone("MERGED", draft: false), .good)
        XCTAssertEqual(pullRequestStateTone("", draft: false), .quiet)
    }

    func testPullRequestReviewAndCI() {
        XCTAssertEqual(pullRequestReview("CHANGES_REQUESTED"), "Changes requested")
        XCTAssertEqual(pullRequestReview("REVIEW_REQUIRED"), "Review needed")
        XCTAssertEqual(pullRequestReview(""), "-")
        XCTAssertEqual(pullRequestCI("failing"), "Failing")
        XCTAssertEqual(pullRequestCI("none"), "None")
        XCTAssertEqual(pullRequestCI(""), "-")
    }

    func testPullRequestChanges() {
        XCTAssertEqual(pullRequestChanges(additions: 120, deletions: 30, files: 4), "+120 −30 · 4 files")
        XCTAssertEqual(pullRequestChanges(additions: 1, deletions: 0, files: 1), "+1 −0 · 1 file")
        XCTAssertEqual(pullRequestChanges(additions: 0, deletions: 0, files: 0), "-")
    }
}
