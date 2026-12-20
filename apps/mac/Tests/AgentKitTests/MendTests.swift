import Foundation
import XCTest
@testable import AgentKit

final class MendTests: XCTestCase {
    // MARK: status

    func testStatusCI() {
        XCTAssertEqual(MendStatus.status(ci: "failing", review: "", draft: false), "CI failing")
        XCTAssertEqual(MendStatus.status(ci: "pending", review: "", draft: false), "Checks running")
        XCTAssertEqual(MendStatus.status(ci: "passing", review: "", draft: false), "All green")
        XCTAssertEqual(MendStatus.status(ci: "none", review: "", draft: false), "No checks")
        XCTAssertEqual(MendStatus.status(ci: "", review: "", draft: false), "No checks")
    }

    func testStatusReview() {
        XCTAssertEqual(MendStatus.status(ci: "failing", review: "CHANGES_REQUESTED", draft: false), "CI failing · Changes requested")
        XCTAssertEqual(MendStatus.status(ci: "passing", review: "CHANGES_REQUESTED", draft: false), "Checks pass · Changes requested")
        XCTAssertEqual(MendStatus.status(ci: "pending", review: "CHANGES_REQUESTED", draft: false), "Checks running · Changes requested")
        XCTAssertEqual(MendStatus.status(ci: "none", review: "CHANGES_REQUESTED", draft: false), "Changes requested")
        XCTAssertEqual(MendStatus.status(ci: "passing", review: "APPROVED", draft: false), "All green · Approved")
        XCTAssertEqual(MendStatus.status(ci: "", review: "APPROVED", draft: false), "Approved")
        XCTAssertEqual(MendStatus.status(ci: "failing", review: "REVIEW_REQUIRED", draft: false), "CI failing · Waiting for review")
        XCTAssertEqual(MendStatus.status(ci: "none", review: "REVIEW_REQUIRED", draft: false), "Waiting for review")
    }

    func testStatusDraftComesFirst() {
        XCTAssertEqual(MendStatus.status(ci: "", review: "", draft: true), "Draft")
        XCTAssertEqual(MendStatus.status(ci: "none", review: "", draft: true), "Draft")
        XCTAssertEqual(MendStatus.status(ci: "failing", review: "", draft: true), "Draft · CI failing")
        XCTAssertEqual(MendStatus.status(ci: "pending", review: "CHANGES_REQUESTED", draft: true), "Draft · Checks running · Changes requested")
        XCTAssertEqual(MendStatus.status(ci: "passing", review: "APPROVED", draft: true), "Draft · All green · Approved")
    }

    func testStatusIgnoresUnknownValues() {
        XCTAssertEqual(MendStatus.status(ci: "weird", review: "COMMENTED", draft: false), "No checks")
    }

    // MARK: defaultFix

    func testDefaultFix() {
        XCTAssertEqual(MendStatus.defaultFix(ci: "failing", review: ""), .ci)
        XCTAssertEqual(MendStatus.defaultFix(ci: "failing", review: "APPROVED"), .ci)
        XCTAssertEqual(MendStatus.defaultFix(ci: "passing", review: "CHANGES_REQUESTED"), .comments)
        XCTAssertEqual(MendStatus.defaultFix(ci: "none", review: "CHANGES_REQUESTED"), .comments)
        XCTAssertEqual(MendStatus.defaultFix(ci: "failing", review: "CHANGES_REQUESTED"), .both)
        XCTAssertEqual(MendStatus.defaultFix(ci: "passing", review: "APPROVED"), .both)
        XCTAssertEqual(MendStatus.defaultFix(ci: "pending", review: ""), .both)
        XCTAssertEqual(MendStatus.defaultFix(ci: "", review: ""), .both)
    }

    func testFixLabels() {
        XCTAssertEqual(MendFix.allCases.map(\.label), ["CI and comments", "Failing CI", "Review comments"])
    }

    // MARK: MendPR

    func testParsesTheDaemonReply() {
        let reply: JSON = ["prs": [
            ["number": 3, "title": "Fix", "url": "u", "head": "fix", "base": "main", "ci": "failing",
             "review": "CHANGES_REQUESTED", "draft": true],
            ["number": 4, "title": "Plain", "head": "plain", "base": "main", "ci": "none"],
            ["number": 0, "title": "No number", "head": "x", "base": "main"],
            ["number": 5, "title": "No head", "head": "", "base": "main"],
            ["title": "Missing number", "head": "y"],
        ]]
        let prs = MendPR.list(reply)
        XCTAssertEqual(prs, [
            MendPR(number: 3, title: "Fix", url: "u", head: "fix", base: "main", ci: "failing", review: "CHANGES_REQUESTED", draft: true),
            MendPR(number: 4, title: "Plain", head: "plain", base: "main", ci: "none"),
        ])
        XCTAssertEqual(MendPR.list([:]), [])
        XCTAssertEqual(MendPR.list(["prs": [], "error": "gh: not logged in"]), [])
    }

    func testSearchMatchesNumberTitleAndBranch() {
        let pr = MendPR(number: 12, title: "Speed up Import", head: "feature/fast", base: "main")
        XCTAssertTrue(pr.matches(""))
        XCTAssertTrue(pr.matches("   "))
        XCTAssertTrue(pr.matches("#12"))
        XCTAssertTrue(pr.matches("import speed"))
        XCTAssertTrue(pr.matches("FAST"))
        XCTAssertFalse(pr.matches("import slow"))
        XCTAssertFalse(pr.matches("#13"))
    }
}
