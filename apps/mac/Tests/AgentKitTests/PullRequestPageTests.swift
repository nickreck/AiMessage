import Foundation
import XCTest
@testable import AgentKit

final class PullRequestPageTests: XCTestCase {
    private func reply(_ extra: JSON = [:]) -> JSON {
        var j: JSON = ["number": 42, "url": "https://github.com/o/r/pull/42", "title": "Add login", "body": "Adds **login**.",
                       "state": "OPEN", "draft": true, "ci": "passing", "phase": "draft_ready",
                       "labels": ["minor"], "comments": [] as [JSON], "mend_runs": [] as [JSON]]
        for (k, v) in extra { j[k] = v }
        return j
    }

    private func page(_ extra: JSON = [:]) -> PullRequestPage { PullRequestPage(reply(extra))! }

    func testParsesTheReply() {
        let p = page(["comments": [["id": "1", "author": "ann", "kind": "comment", "body": "hi"] as JSON],
                      "review": "APPROVED"])
        XCTAssertEqual(p.number, 42)
        XCTAssertEqual(p.title, "Add login")
        XCTAssertEqual(p.body, "Adds **login**.")
        XCTAssertEqual(p.labels, ["minor"])
        XCTAssertEqual(p.commentCount, 1)
        XCTAssertNil(p.merge)
        XCTAssertNil(p.refreshNote)
    }

    func testNoNumberMeansNoPage() {
        XCTAssertNil(PullRequestPage([:]))
        XCTAssertNil(PullRequestPage(["number": 0, "title": "x"]))
    }

    func testEmptyCommentsAndLabels() {
        let p = PullRequestPage(["number": 7])!
        XCTAssertEqual(p.commentCount, 0)
        XCTAssertEqual(p.labels, [])
        XCTAssertEqual(p.mendRuns, [])
        XCTAssertNil(p.merge)
    }

    func testStateWords() {
        XCTAssertEqual(page().stateWords, "Draft")
        XCTAssertEqual(page(["draft": false]).stateWords, "Ready for review")
        XCTAssertEqual(page(["state": "MERGED", "draft": false]).stateWords, "Merged")
        XCTAssertEqual(page(["state": "closed"]).stateWords, "Closed")
    }

    // MARK: Ready for review

    func testReadyIsOfferedForADraftInThePROpenPhases() {
        XCTAssertTrue(page(["phase": "draft_ready"]).canMarkReady)
        XCTAssertTrue(page(["phase": "pr_open", "ci": "pending"]).canMarkReady)
        XCTAssertFalse(page(["phase": "in_review", "draft": false]).canMarkReady)
        XCTAssertFalse(page(["draft": false]).canMarkReady, "not a draft")
        XCTAssertFalse(page(["state": "MERGED"]).canMarkReady)
        XCTAssertFalse(page(["phase": "done"]).canMarkReady, "the pull request is still being opened")
    }

    func testReadyWarnsUnlessChecksAreGreen() {
        XCTAssertNil(page(["ci": "passing"]).readyWarning)
        XCTAssertNil(page(["ci": "none"]).readyWarning)
        XCTAssertNil(page(["ci": ""]).readyWarning)
        XCTAssertEqual(page(["ci": "failing"]).readyWarning, "Its checks are failing. Mark it ready for review anyway?")
        XCTAssertEqual(page(["ci": "pending"]).readyWarning, "Its checks are still running. Mark it ready for review anyway?")
    }

    // MARK: Merge

    func testMergeIsOfferedInReviewWhenNoneWaits() {
        let inReview: JSON = ["phase": "in_review", "draft": false]
        XCTAssertTrue(page(inReview).canMerge)
        XCTAssertFalse(page(inReview).canCancelMerge)
        XCTAssertFalse(page(["phase": "draft_ready"]).canMerge)
        XCTAssertFalse(page(["phase": "in_review", "draft": false, "state": "MERGED"]).canMerge)
    }

    func testAWaitingMergeShowsItsReasonAndCanBeCancelled() {
        let p = page(["phase": "in_review", "draft": false,
                      "merge": ["entry_id": 9, "at": "2026-12-18T10:00:00Z", "state": "BLOCKED", "reason": "A required check has not passed yet."] as JSON])
        XCTAssertFalse(p.canMerge)
        XCTAssertTrue(p.canCancelMerge)
        XCTAssertEqual(p.merge?.line, "Waiting to merge: A required check has not passed yet.")
    }

    func testAWaitingMergeWithoutAReasonSaysSoPlainly() {
        let p = page(["phase": "in_review", "draft": false, "merge": ["entry_id": 9] as JSON])
        XCTAssertEqual(p.merge?.line, "Waiting to merge. Guild merges it as soon as GitHub allows.")
        XCTAssertTrue(p.canCancelMerge)
    }

    // MARK: Mend

    func testMendRuns() {
        let p = page(["mend_runs": [
            ["session": "s1", "auto": true, "fix": "ci", "started_at": "2026-12-18T10:00:00Z", "finished_at": "2026-12-18T10:20:00Z"] as JSON,
            ["session": "s2", "auto": false, "fix": "comments", "note": "Be brief", "started_at": "2026-12-18T11:00:00Z"] as JSON,
        ]])
        XCTAssertEqual(p.mendRuns.map(\.session), ["s1", "s2"])
        XCTAssertEqual(p.mendRuns[0].summary, "Automatic · Failing CI · finished")
        XCTAssertEqual(p.mendRuns[1].summary, "Started by you · Review comments · running")
        XCTAssertEqual(p.mendRuns[1].note, "Be brief")
        XCTAssertEqual(p.openMendRun?.session, "s2")
        XCTAssertFalse(p.canMend)
        XCTAssertEqual(p.mendBlockedText, "A Mend run is already working on it.")
    }

    func testMendIsOfferedWhenNoRunIsOpen() {
        XCTAssertTrue(page().canMend)
        XCTAssertNil(page().mendBlockedText)
        XCTAssertFalse(page(["state": "MERGED"]).canMend)
        XCTAssertEqual(page(["state": "CLOSED"]).mendBlockedText, "The pull request is no longer open.")
    }

    func testAnUnknownFixReadsAsBoth() {
        XCTAssertEqual(PullRequestMendRun(["session": "s", "fix": "weird"]).fix, .both)
    }

    // MARK: Refresh

    func testAFailedRefreshIsAQuietNote() {
        let p = page(["error": "gh: HTTP 502"])
        XCTAssertEqual(p.refreshNote, "Couldn't refresh from GitHub. This is what was read earlier.")
        XCTAssertEqual(p.number, 42, "the last good read is kept")
    }

    // MARK: Requests

    func testMendBodyForACommission() {
        let body = PullRequestPage.mendBody(model: "m1", fix: .ci, note: "  take care \n")
        XCTAssertEqual(body["fix"] as? String, "ci")
        XCTAssertEqual(body["model"] as? String, "m1")
        XCTAssertEqual(body["note"] as? String, "take care")
        XCTAssertNil(body["repo"])
        XCTAssertNil(body["pr"])
        XCTAssertNil(body["confirm_budget"])
    }

    func testMendBodyForAStandaloneRunLeavesBlanksOut() {
        let body = PullRequestPage.mendBody(repo: "web", pr: 7, model: "", fix: .both, note: "  ", confirmBudget: true)
        XCTAssertEqual(body["repo"] as? String, "web")
        XCTAssertEqual(body["pr"] as? Int, 7)
        XCTAssertEqual(body["fix"] as? String, "both")
        XCTAssertNil(body["model"])
        XCTAssertNil(body["note"])
        XCTAssertEqual(body["confirm_budget"] as? Bool, true)
    }
}
