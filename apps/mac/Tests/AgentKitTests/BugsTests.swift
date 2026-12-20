import Foundation
import XCTest
@testable import AgentKit

final class BugsTests: XCTestCase {
    private func bug(_ extra: JSON = [:]) -> BugItem {
        var j: JSON = ["id": "b1", "work_id": "w1", "repo": "web", "title": "Cart total is wrong", "description": "The cart adds tax twice.",
                       "status": "open", "source": "owner", "reopen_count": 0, "triage_state": "done", "triage_kind": "errand",
                       "triage_reason": "One file, clear fix.", "severity": "medium", "severity_source": "haiku",
                       "suggested_severity": "medium", "found_at": "2026-12-01T10:00:00Z"]
        for (k, v) in extra { j[k] = v }
        return BugItem(j)!
    }

    // MARK: Parsing

    func testParsesAnOpenBug() {
        let b = bug()
        XCTAssertEqual(b.id, "b1")
        XCTAssertEqual(b.displayTitle, "Cart total is wrong")
        XCTAssertEqual(b.status, .open)
        XCTAssertEqual(b.severity, .medium)
        XCTAssertEqual(b.severityText, "Medium")
        XCTAssertEqual(b.severityNote, "Suggested by the assistant")
        XCTAssertEqual(b.sourceText, "Described by you")
        XCTAssertNil(b.fix)
        XCTAssertEqual(b.fixText, "")
    }

    func testRejectsWhatIsNotABug() {
        XCTAssertNil(BugItem([:]))
        XCTAssertNil(BugItem(["id": "b1", "status": "weird"]))
        XCTAssertNil(BugItem(["status": "open"]), "no id")
    }

    func testEveryStatusHasAPlainLabel() {
        let labels = BugStatus.allCases.map(\.label)
        XCTAssertEqual(labels, ["Open", "Being fixed", "Fixed", "Won't fix", "Duplicate"])
        for s in BugStatus.allCases { XCTAssertEqual(bug(["status": s.rawValue]).status, s) }
    }

    func testEverySeverityParsesAndHasMeaning() {
        for s in BugSeverity.allCases {
            XCTAssertEqual(bug(["severity": s.rawValue]).severity, s)
            XCTAssertFalse(s.meaning.isEmpty)
        }
        XCTAssertEqual(BugSeverity.allCases.map(\.label), ["Low", "Medium", "High", "Critical"])
    }

    func testSeverityBySource() {
        XCTAssertEqual(bug(["severity_source": "owner"]).severityNote, "Set by you")
        let unrated = bug(["severity": "", "severity_source": "", "triage_state": "failed"])
        XCTAssertNil(unrated.severity)
        XCTAssertEqual(unrated.severityText, "Not rated")
        XCTAssertEqual(unrated.severityNote, "")
        XCTAssertEqual(bug(["severity": "", "triage_state": "pending"]).severityText, "Rating…")
    }

    // MARK: Issues

    func testIssueSourcedBugLinksToItsIssue() {
        let b = bug(["source": "github_issue", "issue_number": 12, "issue_url": "https://github.com/o/r/issues/12"])
        XCTAssertEqual(b.issueNumber, 12)
        XCTAssertEqual(b.sourceText, "GitHub issue #12")
        XCTAssertEqual(b.issueURL, "https://github.com/o/r/issues/12")
        XCTAssertNil(bug(["issue_number": 0]).issueNumber)
    }

    // MARK: Triage

    func testPendingTriageIsSortingWithNoSuggestion() {
        let b = bug(["triage_state": "pending", "triage_kind": "", "triage_reason": "", "title": "", "severity": ""])
        XCTAssertTrue(b.isSorting)
        XCTAssertFalse(b.triageFailed)
        XCTAssertNil(b.suggestion)
        XCTAssertTrue(b.canStart, "a fix can start while triage is pending")
    }

    func testFailedTriageHasNoSuggestion() {
        let b = bug(["triage_state": "failed", "triage_failed": true, "triage_kind": "", "triage_reason": ""])
        XCTAssertTrue(b.triageFailed)
        XCTAssertFalse(b.isSorting)
        XCTAssertNil(b.suggestion)
    }

    func testSuggestionCarriesKindAndReason() {
        XCTAssertEqual(bug().suggestion, BugSuggestion(kind: .errand, reason: "One file, clear fix."))
        XCTAssertEqual(bug(["triage_kind": "commission"]).suggestion?.kind, .commission)
        XCTAssertNil(bug(["triage_kind": "nonsense"]).suggestion)
    }

    func testNoSuggestionOnceAFixIsUnderWay() {
        XCTAssertNil(bug(["status": "fixing", "fix_session_id": "s1"]).suggestion)
        XCTAssertNil(bug(["status": "fixed"]).suggestion)
    }

    func testSuggestionLine() {
        XCTAssertEqual(bug().suggestion?.line, "Suggested: an errand. One file, clear fix.")
        XCTAssertEqual(bug(["triage_kind": "commission", "triage_reason": ""]).suggestion?.line, "Suggested: a commission.")
    }

    func testKindsFlipAndTitleTheStartButtons() {
        XCTAssertEqual(BugFixKind.errand.other, .commission)
        XCTAssertEqual(BugFixKind.commission.other, .errand)
        XCTAssertEqual(BugFixKind.errand.startLabel, "Start as errand")
        XCTAssertEqual(BugFixKind.commission.startLabel, "Start as commission")
    }

    func testDisplayTitleFallsBackToTheFirstWords() {
        let b = bug(["title": "", "description": "The cart adds the tax twice when a coupon is used and more words follow here"])
        XCTAssertEqual(b.displayTitle, "The cart adds the tax twice when a")
        XCTAssertEqual(bug(["title": " ", "description": ""]).displayTitle, "Untitled bug")
    }

    // MARK: Fixes and actions

    func testAnErrandFix() {
        let b = bug(["status": "fixing", "fix_kind": "errand", "fix_session_id": "s9"])
        XCTAssertEqual(b.fix, .errand(session: "s9"))
        XCTAssertEqual(b.fixText, "Being fixed by an errand")
        XCTAssertEqual(bug(["status": "fixed", "fix_session_id": "s9", "fix_pr_number": 7]).fixText, "Fixed by an errand")
        XCTAssertEqual(bug(["status": "fixed", "fix_session_id": "s9", "fix_pr_number": 7]).fixPRNumber, 7)
    }

    func testACommissionFix() {
        let b = bug(["status": "fixing", "fix_kind": "commission", "fix_work_id": "w2"])
        XCTAssertEqual(b.fix, .commission(work: "w2"))
        XCTAssertEqual(b.fixText, "Being fixed by a commission")
    }

    func testWhatTheOwnerMayDoPerStatus() {
        let open = bug(), fixing = bug(["status": "fixing"]), fixed = bug(["status": "fixed"])
        let wont = bug(["status": "wont_fix"]), dup = bug(["status": "duplicate", "duplicate_of": "b2"])
        XCTAssertEqual([open, fixing, fixed, wont, dup].map(\.canStart), [true, false, false, false, false])
        XCTAssertEqual([open, fixing, fixed, wont, dup].map(\.canClose), [true, false, false, false, false])
        XCTAssertEqual([open, fixing, fixed, wont, dup].map(\.canReopen), [false, false, true, true, true])
        XCTAssertEqual([open, fixing, fixed, wont, dup].map(\.canChangeSeverity), [true, true, true, true, false])
    }

    func testReopenText() {
        XCTAssertEqual(bug().reopenText, "")
        XCTAssertEqual(bug(["reopen_count": 1]).reopenText, "Reopened once")
        XCTAssertEqual(bug(["reopen_count": 3]).reopenText, "Reopened 3 times")
    }

    // MARK: The list

    func testListSkipsUnreadableRowsAndSummarises() {
        let list = BugList(["bugs": [
            ["id": "a", "status": "open"], ["id": "b", "status": "fixing"], ["id": "c", "status": "fixed"],
            ["id": "d", "status": "wont_fix"], ["id": "e", "status": "duplicate"], ["status": "open"],
        ] as [JSON]])
        XCTAssertEqual(list.bugs.count, 5)
        XCTAssertEqual(list.unsettled, 2)
        XCTAssertEqual(list.summary, "2 to fix, 1 fixed, 2 closed without a fix")
        XCTAssertTrue(BugList([:]).isEmpty)
        XCTAssertEqual(BugList([:]).summary, "")
    }

    func testDuplicateCandidatesAreTheOthersThatAreNotDuplicates() {
        let list = BugList(["bugs": [
            ["id": "a", "status": "open"], ["id": "b", "status": "fixed"], ["id": "c", "status": "duplicate"],
        ] as [JSON]])
        XCTAssertEqual(list.duplicateCandidates(of: list.bugs[0]).map(\.id), ["b"])
        XCTAssertEqual(list.duplicateCandidates(of: list.bugs[2]).map(\.id), ["a", "b"])
    }

    // MARK: Requests

    func testFilingByDescriptionTrimsAndRefusesEmpty() {
        XCTAssertEqual(BugRequests.file(description: "  Cart is wrong \n")?["description"] as? String, "Cart is wrong")
        XCTAssertNil(BugRequests.file(description: "  \n "))
    }

    func testFilingByIssueNumber() {
        XCTAssertEqual(BugRequests.file(issue: "12")?["issue_number"] as? Int, 12)
        XCTAssertEqual(BugRequests.file(issue: " #34 ")?["issue_number"] as? Int, 34)
        for bad in ["", "#", "0", "-3", "abc", "1.5", "12 13"] { XCTAssertNil(BugRequests.file(issue: bad), bad) }
    }

    func testStartBody() {
        XCTAssertEqual(BugRequests.start(as: .errand, model: "").keys.sorted(), ["as"])
        let full = BugRequests.start(as: .commission, model: "m1", confirmBudget: true)
        XCTAssertEqual(full["as"] as? String, "commission")
        XCTAssertEqual(full["model"] as? String, "m1")
        XCTAssertEqual(full["confirm_budget"] as? Bool, true)
    }

    func testPatchBodiesAndPaths() {
        XCTAssertEqual(BugRequests.severity(.high)["severity"] as? String, "high")
        XCTAssertEqual(BugRequests.wontFix["status"] as? String, "wont_fix")
        let dup = BugRequests.duplicate(of: "b2")
        XCTAssertEqual(dup["status"] as? String, "duplicate")
        XCTAssertEqual(dup["duplicate_of"] as? String, "b2")
        XCTAssertEqual(BugRequests.list(work: "w1"), "/v1/work/w1/bugs")
        XCTAssertEqual(BugRequests.patch("b1"), "/v1/bugs/b1")
        XCTAssertEqual(BugRequests.start("b1"), "/v1/bugs/b1/start")
        XCTAssertEqual(BugRequests.reopen("b1"), "/v1/bugs/b1/reopen")
    }
}
