import Foundation
import XCTest
@testable import AgentKit

final class MendTests: XCTestCase {
    private func prompt(_ fix: MendFix, note: String = "") -> String {
        MendPrompt.build(number: 42, title: "Speed up the import", url: "https://github.com/o/r/pull/42",
                         head: "feature/import", base: "main", fix: fix, note: note)
    }

    // MARK: build

    func testEveryFocusNamesThePRBranchAndPush() {
        for fix in MendFix.allCases {
            let p = prompt(fix)
            XCTAssertTrue(p.contains("#42"), "\(fix)")
            XCTAssertTrue(p.contains("feature/import (base main)"), "\(fix)")
            XCTAssertTrue(p.contains("https://github.com/o/r/pull/42"), "\(fix)")
            XCTAssertTrue(p.contains("Commit and push to feature/import"), "\(fix)")
            XCTAssertTrue(p.contains("Run the relevant tests"), "\(fix)")
        }
    }

    func testEveryFocusForbidsForcePushNewPRMergeAndBaseChange() {
        for fix in MendFix.allCases {
            let p = prompt(fix)
            XCTAssertTrue(p.contains("Never force-push"), "\(fix)")
            XCTAssertTrue(p.contains("never open a new pull request"), "\(fix)")
            XCTAssertTrue(p.contains("never merge"), "\(fix)")
            XCTAssertTrue(p.contains("never change the base branch"), "\(fix)")
        }
    }

    func testBothCoversCIAndComments() {
        let p = prompt(.both)
        XCTAssertTrue(p.contains("gh pr checks 42"))
        XCTAssertTrue(p.contains("--log-failed"))
        XCTAssertTrue(p.contains("gh pr view 42 --comments"))
        XCTAssertTrue(p.contains("reviewThreads"))
        XCTAssertTrue(p.contains("addPullRequestReviewThreadReply"))
        XCTAssertTrue(p.contains("resolveReviewThread"))
        XCTAssertTrue(p.contains("each failing check and each review comment or thread"))
    }

    func testCIOnlyHasNoThreadInstructions() {
        let p = prompt(.ci)
        XCTAssertTrue(p.contains("gh pr checks 42"))
        XCTAssertTrue(p.contains("--log-failed"))
        XCTAssertFalse(p.contains("--comments"))
        XCTAssertFalse(p.contains("reviewThreads"))
        XCTAssertFalse(p.contains("addPullRequestReviewThreadReply"))
        XCTAssertFalse(p.contains("resolveReviewThread"))
        XCTAssertFalse(p.contains("resolved"))
        XCTAssertTrue(p.contains("Fix only the failing checks."))
    }

    func testCommentsOnlyHasNoCILogInstructions() {
        let p = prompt(.comments)
        XCTAssertFalse(p.contains("gh pr checks"))
        XCTAssertFalse(p.contains("--log-failed"))
        XCTAssertFalse(p.contains("each failing check"))
        XCTAssertTrue(p.contains("gh pr view 42 --comments"))
        XCTAssertTrue(p.contains("Fix only the unresolved review comments."))
    }

    func testReplyAndResolveRuleOnlyForFixedThreads() {
        for fix in [MendFix.both, .comments] {
            let p = prompt(fix)
            XCTAssertTrue(p.contains("for each review thread you actually fixed"), "\(fix)")
            XCTAssertTrue(p.contains("commit sha"), "\(fix)")
            XCTAssertTrue(p.contains("then resolve it (resolveReviewThread)"), "\(fix)")
            XCTAssertTrue(p.contains("Don't reply to or resolve threads you didn't fix or disagree with."), "\(fix)")
            XCTAssertTrue(p.contains("Don't post a general comment"), "\(fix)")
        }
    }

    func testNoteIsAppended() {
        let p = prompt(.both, note: "  The flaky test is known.\n")
        XCTAssertTrue(p.hasSuffix("Note from the owner:\nThe flaky test is known."))
    }

    func testBlankNoteIsIgnored() {
        for note in ["", "   ", "\n\t \n"] {
            let p = prompt(.ci, note: note)
            XCTAssertFalse(p.contains("Note from the owner"))
            XCTAssertEqual(p, prompt(.ci))
        }
    }

    func testMissingURLAndTitleLeaveNoGaps() {
        let p = MendPrompt.build(number: 7, title: "  ", url: "", head: "fix", base: "main", fix: .ci, note: "")
        XCTAssertTrue(p.hasPrefix("Mend pull request #7: make its failing CI checks pass."))
        XCTAssertTrue(p.contains("You are on its branch fix (base main).\n"))
    }

    // MARK: status

    func testStatusCI() {
        XCTAssertEqual(MendPrompt.status(ci: "failing", review: "", draft: false), "CI failing")
        XCTAssertEqual(MendPrompt.status(ci: "pending", review: "", draft: false), "Checks running")
        XCTAssertEqual(MendPrompt.status(ci: "passing", review: "", draft: false), "All green")
        XCTAssertEqual(MendPrompt.status(ci: "none", review: "", draft: false), "No checks")
        XCTAssertEqual(MendPrompt.status(ci: "", review: "", draft: false), "No checks")
    }

    func testStatusReview() {
        XCTAssertEqual(MendPrompt.status(ci: "failing", review: "CHANGES_REQUESTED", draft: false), "CI failing · Changes requested")
        XCTAssertEqual(MendPrompt.status(ci: "passing", review: "CHANGES_REQUESTED", draft: false), "Checks pass · Changes requested")
        XCTAssertEqual(MendPrompt.status(ci: "pending", review: "CHANGES_REQUESTED", draft: false), "Checks running · Changes requested")
        XCTAssertEqual(MendPrompt.status(ci: "none", review: "CHANGES_REQUESTED", draft: false), "Changes requested")
        XCTAssertEqual(MendPrompt.status(ci: "passing", review: "APPROVED", draft: false), "All green · Approved")
        XCTAssertEqual(MendPrompt.status(ci: "", review: "APPROVED", draft: false), "Approved")
        XCTAssertEqual(MendPrompt.status(ci: "failing", review: "REVIEW_REQUIRED", draft: false), "CI failing · Waiting for review")
        XCTAssertEqual(MendPrompt.status(ci: "none", review: "REVIEW_REQUIRED", draft: false), "Waiting for review")
    }

    func testStatusDraftComesFirst() {
        XCTAssertEqual(MendPrompt.status(ci: "", review: "", draft: true), "Draft")
        XCTAssertEqual(MendPrompt.status(ci: "none", review: "", draft: true), "Draft")
        XCTAssertEqual(MendPrompt.status(ci: "failing", review: "", draft: true), "Draft · CI failing")
        XCTAssertEqual(MendPrompt.status(ci: "pending", review: "CHANGES_REQUESTED", draft: true), "Draft · Checks running · Changes requested")
        XCTAssertEqual(MendPrompt.status(ci: "passing", review: "APPROVED", draft: true), "Draft · All green · Approved")
    }

    func testStatusIgnoresUnknownValues() {
        XCTAssertEqual(MendPrompt.status(ci: "weird", review: "COMMENTED", draft: false), "No checks")
    }

    // MARK: defaultFix

    func testDefaultFix() {
        XCTAssertEqual(MendPrompt.defaultFix(ci: "failing", review: ""), .ci)
        XCTAssertEqual(MendPrompt.defaultFix(ci: "failing", review: "APPROVED"), .ci)
        XCTAssertEqual(MendPrompt.defaultFix(ci: "passing", review: "CHANGES_REQUESTED"), .comments)
        XCTAssertEqual(MendPrompt.defaultFix(ci: "none", review: "CHANGES_REQUESTED"), .comments)
        XCTAssertEqual(MendPrompt.defaultFix(ci: "failing", review: "CHANGES_REQUESTED"), .both)
        XCTAssertEqual(MendPrompt.defaultFix(ci: "passing", review: "APPROVED"), .both)
        XCTAssertEqual(MendPrompt.defaultFix(ci: "pending", review: ""), .both)
        XCTAssertEqual(MendPrompt.defaultFix(ci: "", review: ""), .both)
    }

    func testFixLabels() {
        XCTAssertEqual(MendFix.allCases.map(\.label), ["CI and comments", "Failing CI", "Review comments"])
    }

    // MARK: name

    func testName() {
        XCTAssertEqual(MendPrompt.name(number: 42, title: "Speed up the import"), "Mend PR #42: Speed up the import")
        XCTAssertEqual(MendPrompt.name(number: 42, title: "  "), "Mend PR #42")
        let long = MendPrompt.name(number: 42, title: String(repeating: "x", count: 100))
        XCTAssertTrue(long.hasPrefix("Mend PR #42: x"))
        XCTAssertTrue(long.hasSuffix("..."))
        XCTAssertLessThanOrEqual(long.count, 60)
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
