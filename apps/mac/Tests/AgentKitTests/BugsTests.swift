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
        XCTAssertEqual(labels, ["Open", "Being fixed", "Waiting for a deploy", "Fixed", "Won't fix", "Duplicate"])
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
        let open = bug(), fixing = bug(["status": "fixing"]), waiting = bug(["status": "awaiting_deploy"])
        let fixed = bug(["status": "fixed"]), wont = bug(["status": "wont_fix"]), dup = bug(["status": "duplicate", "duplicate_of": "b2"])
        let all = [open, fixing, waiting, fixed, wont, dup]
        XCTAssertEqual(all.map(\.canStart), [true, false, false, false, false, false])
        XCTAssertEqual(all.map(\.canClose), [true, true, true, false, false, false])
        XCTAssertEqual(all.map(\.canReopen), [false, false, true, true, true, true])
        XCTAssertEqual(all.map(\.canChangeFields), [true, true, true, true, true, false])
        XCTAssertEqual(all.map(\.canMarkDeployed), [false, false, true, false, false, false])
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

    // MARK: Category, impact and area

    func testEveryCategoryAndImpactParsesAndHasWords() {
        for c in BugCategory.allCases {
            XCTAssertEqual(bug(["category": c.rawValue]).category, c)
            XCTAssertFalse(c.label.isEmpty)
            XCTAssertFalse(c.meaning.isEmpty)
        }
        XCTAssertEqual(BugCategory.allCases.map(\.label), ["User-facing", "Deployment", "Data", "Security", "Performance", "Developer"])
        for i in BugImpact.allCases {
            XCTAssertEqual(bug(["impact": i.rawValue]).impact, i)
            XCTAssertFalse(i.meaning.isEmpty)
        }
        XCTAssertEqual(BugImpact.allCases.map(\.label), ["One person", "Some people", "Everyone"])
    }

    func testAnUnknownCategoryOrImpactIsNotSet() {
        let b = bug(["category": "weird", "impact": "many"])
        XCTAssertNil(b.category)
        XCTAssertNil(b.impact)
        XCTAssertEqual(b.categoryText, "Not set")
        XCTAssertEqual(b.impactText, "Not set")
        XCTAssertEqual(b.categoryNote, "")
    }

    func testOldBugsHaveNoClassification() {
        let b = bug()
        XCTAssertNil(b.category)
        XCTAssertEqual(b.categoryText, "Not set")
        XCTAssertEqual(b.impactText, "Not set")
        XCTAssertEqual(b.areaText, "Not set")
        XCTAssertEqual(b.classificationNote, "")
    }

    func testClassificationNotesSayWhoChoseEachValue() {
        let b = bug(["category": "deployment", "category_source": "owner", "impact": "everyone", "impact_source": "haiku",
                     "area": "Release workflow", "area_source": "haiku"])
        XCTAssertEqual(b.categoryNote, "Set by you")
        XCTAssertEqual(b.impactNote, "Suggested by the assistant")
        XCTAssertEqual(b.areaText, "Release workflow")
        XCTAssertEqual(b.classificationNote, "Kind: set by you · Who it hits: suggested by the assistant · Area: suggested by the assistant")
        XCTAssertEqual(bug(["category": "data", "category_source": "haiku"]).classificationNote,
                       "Kind: suggested by the assistant", "only the fields that are set are named")
    }

    func testSuggestedCategoryAndImpactAreRead() {
        let b = bug(["suggested_category": "deployment", "suggested_impact": "one", "suggested_area": "Cloud sync"])
        XCTAssertEqual(b.suggestedCategory, .deployment)
        XCTAssertEqual(b.suggestedImpact, .one)
        XCTAssertEqual(b.suggestedArea, "Cloud sync")
    }

    func testDeployFieldsAreRead() {
        let b = bug(["status": "awaiting_deploy", "fix_pr_number": 9, "fix_pr_url": "https://github.com/o/r/pull/9",
                     "deploy_failures": 2, "deploy_run_url": "https://github.com/o/r/actions/runs/5"])
        XCTAssertEqual(b.status, .awaitingDeploy)
        XCTAssertEqual(b.fixPRNumber, 9)
        XCTAssertEqual(b.deployFailures, 2)
        XCTAssertEqual(b.deployRunURL, "https://github.com/o/r/actions/runs/5")
        XCTAssertEqual(bug().deployFailures, 0)
        XCTAssertEqual(bug().deployRunURL, "")
    }

    func testDeployFailureWording() {
        XCTAssertEqual(bug(["status": "awaiting_deploy"]).deployFailureText, "")
        XCTAssertEqual(bug(["status": "awaiting_deploy", "deploy_failures": 1]).deployFailureText,
                       "The deploy failed once. Still waiting for one that works.")
        XCTAssertEqual(bug(["status": "awaiting_deploy", "deploy_failures": 3]).deployFailureText,
                       "The deploy failed 3 times. Still waiting for one that works.")
    }

    func testAFixThatMergedIsFixedWhileItWaitsForADeploy() {
        let waiting = bug(["status": "awaiting_deploy", "fix_kind": "errand", "fix_session_id": "s9"])
        XCTAssertEqual(waiting.fixText, "Fixed by an errand")
        XCTAssertEqual(bug(["status": "fixing", "fix_kind": "errand", "fix_session_id": "s9"]).fixText, "Being fixed by an errand")
    }

    func testListSummaryCountsTheBugsWaitingForADeploy() {
        let list = BugList(["bugs": [
            ["id": "a", "status": "open"], ["id": "b", "status": "awaiting_deploy"], ["id": "c", "status": "awaiting_deploy"],
            ["id": "d", "status": "fixed"], ["id": "e", "status": "wont_fix"],
        ] as [JSON]])
        XCTAssertEqual(list.unsettled, 1)
        XCTAssertEqual(list.summary, "1 to fix, 2 waiting for a deploy, 1 fixed, 1 closed without a fix")
    }

    func testFilteringByCategoryKeepsTheOrder() {
        let list = BugList(bugs: [
            bug(["id": "a", "category": "deployment"]), bug(["id": "b", "category": "user_facing"]),
            bug(["id": "c", "category": "deployment"]), bug(["id": "d"]),
        ])
        XCTAssertEqual(list.filtered(category: nil).bugs.map(\.id), ["a", "b", "c", "d"])
        XCTAssertEqual(list.filtered(category: .deployment).bugs.map(\.id), ["a", "c"])
        XCTAssertEqual(list.filtered(category: .security).bugs.map(\.id), [])
    }

    func testAreaIsCleanedLikeTheDaemonCleansIt() {
        XCTAssertEqual(BugArea.clean("  Mac app:   settings \n page "), "Mac app: settings page")
        XCTAssertTrue(BugArea.isValid("cloud sync"))
        XCTAssertTrue(BugArea.isValid(String(repeating: "a", count: 60)), "60 characters is the most")
        XCTAssertFalse(BugArea.isValid(String(repeating: "a", count: 61)))
        XCTAssertFalse(BugArea.isValid("   "), "an empty area is refused")
        XCTAssertFalse(BugArea.isValid(""))
        XCTAssertTrue(BugArea.isValid(String(repeating: "é", count: 60)), "the limit counts characters, not bytes")
    }

    func testClassificationRequestBodies() {
        XCTAssertEqual(BugRequests.category(.deployment)["category"] as? String, "deployment")
        XCTAssertEqual(BugRequests.impact(.everyone)["impact"] as? String, "everyone")
        XCTAssertEqual(BugRequests.area("  Mac app:  settings ")?["area"] as? String, "Mac app: settings")
        XCTAssertNil(BugRequests.area("   "), "an empty area is not sent")
        XCTAssertNil(BugRequests.area(String(repeating: "x", count: 61)), "a too-long area is not sent")
        XCTAssertEqual(BugRequests.area(String(repeating: "x", count: 60))?.keys.sorted(), ["area"])
    }

    func testMarkDeployedPath() {
        XCTAssertEqual(BugRequests.deployed("b1"), "/v1/bugs/b1/deployed")
    }

    func testDeployWorkflowRequest() {
        XCTAssertEqual(Projects.deployWorkflowPath("shop"), "/v1/repos/shop/deploy")
        XCTAssertEqual(Projects.deployWorkflowPath("my shop"), "/v1/repos/my%20shop/deploy", "the name is encoded in the path")
        XCTAssertEqual(Projects.deployWorkflowBody("  cloud-deploy.yml \n")?["workflow"] as? String, "cloud-deploy.yml")
        XCTAssertEqual(Projects.deployWorkflowBody("")?["workflow"] as? String, "", "an empty workflow clears it")
        XCTAssertNil(Projects.deployWorkflowBody(String(repeating: "w", count: Projects.maxDeployWorkflow + 1)))
        XCTAssertNotNil(Projects.deployWorkflowBody(String(repeating: "w", count: Projects.maxDeployWorkflow)))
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

    // MARK: Attach bug (filed on its own)

    func testReportBodyNeedsTextAndProject() {
        let body = BugRequests.report(description: "  Cart is wrong \n", repo: " web ")
        XCTAssertEqual(body?["description"] as? String, "Cart is wrong")
        XCTAssertEqual(body?["repo"] as? String, "web")
        XCTAssertEqual(body?.count, 2)
        XCTAssertNil(BugRequests.report(description: "", repo: "web"))
        XCTAssertNil(BugRequests.report(description: " \n ", repo: "web"))
        XCTAssertNil(BugRequests.report(description: "Cart is wrong", repo: ""))
        XCTAssertNil(BugRequests.report(description: "Cart is wrong", repo: "  "))
        XCTAssertEqual(BugRequests.all, "/v1/bugs")
    }

    func testLinkFieldsOfABugFiledInACommission() {
        let b = bug()
        XCTAssertEqual(b.workID, "w1")
        XCTAssertEqual(b.sessionID, "")
        XCTAssertEqual(b.linkState, "")
        XCTAssertFalse(b.isLinking)
        XCTAssertFalse(b.isUnlinked)
        XCTAssertEqual(b.linkText, "", "nothing to say about a bug that was filed in its commission")
    }

    func testLinkTextForEveryState() {
        let pending = bug(["work_id": "", "link_state": "pending"])
        XCTAssertTrue(pending.isLinking)
        XCTAssertTrue(pending.isUnlinked)
        XCTAssertEqual(pending.linkText, "Looking for where it came from…")

        let linked = bug(["link_state": "linked", "link_reason": " It changed the cart total. "])
        XCTAssertFalse(linked.isLinking)
        XCTAssertFalse(linked.isUnlinked)
        XCTAssertEqual(linked.linkText, "It changed the cart total.")
        XCTAssertEqual(bug(["link_state": "linked", "link_reason": " "]).linkText, "The assistant linked it to where it came from.")

        let none = bug(["work_id": "", "link_state": "none", "link_reason": "Nothing matches"])
        XCTAssertTrue(none.isUnlinked)
        XCTAssertFalse(none.isLinking)
        XCTAssertEqual(none.linkText, "Not linked. No commission or errand looked like the cause.")

        let failed = bug(["work_id": "", "link_state": "failed"])
        XCTAssertTrue(failed.isUnlinked)
        XCTAssertEqual(failed.linkText, "Not linked. Couldn't check where it came from.")
        for state in ["pending", "linked", "none", "failed"] {
            let text = bug(["link_state": state]).linkText
            XCTAssertFalse(text.lowercased().contains("failed"), "plain words, no jargon: \(text)")
        }
    }

    func testErrandLinkedBugIsNotUnlinked() {
        let b = bug(["work_id": "", "session_id": "s1", "link_state": "linked", "link_reason": "Same screen"])
        XCTAssertEqual(b.sessionID, "s1")
        XCTAssertFalse(b.isUnlinked)
    }

    // MARK: Grouping

    private func list(_ rows: [JSON]) -> BugList {
        BugList(bugs: rows.enumerated().map { i, extra in bug(["id": "b\(i)"].merging(extra) { _, new in new }) })
    }

    func testGroupsPutUnlinkedFirstThenCommissionsThenErrands() {
        let l = list([
            ["work_id": "w2"],
            ["work_id": "", "session_id": "s1", "link_state": "linked"],
            ["work_id": "", "link_state": "none"],
            ["work_id": "w1"],
            ["work_id": "w2"],
            ["work_id": "", "link_state": "pending"],
        ])
        let groups = l.groups(commissions: ["w1": "Checkout", "w2": "Cart"], errands: ["s1": "Fix totals"])
        XCTAssertEqual(groups.map(\.title), ["Not linked to anything", "Found in commission Cart", "Found in commission Checkout", "Found in errand Fix totals"])
        XCTAssertEqual(groups.map(\.home), [.unlinked, .commission("w2"), .commission("w1"), .errand("s1")])
        XCTAssertEqual(groups.map { $0.bugs.map(\.id) }, [["b2", "b5"], ["b0", "b4"], ["b3"], ["b1"]], "each group keeps the order the bugs came in")
        XCTAssertEqual(Set(groups.map(\.id)).count, groups.count)
    }

    func testAClosedErrandKeepsItsNameInTheGroupTitle() {
        let l = list([["work_id": "", "session_id": "s-closed", "link_state": "linked"], ["work_id": "", "session_id": "s-open", "link_state": "linked"]])
        let names = BugGroup.names([(id: "s-open", name: "Open one")] + [(id: "s-closed", name: "Fix totals"), (id: "s-open", name: "Stale")])
        XCTAssertEqual(names, ["s-open": "Open one", "s-closed": "Fix totals"], "the first name for an id wins")
        XCTAssertEqual(l.groups(commissions: [:], errands: names).map(\.title), ["Found in errand Fix totals", "Found in errand Open one"])
        XCTAssertTrue(BugGroup.names([]).isEmpty)
    }

    func testGroupsSkipEmptyOnesAndNameWhatIsUnknown() {
        XCTAssertTrue(BugList().groups(commissions: [:], errands: [:]).isEmpty)
        let l = list([["work_id": "w9"], ["work_id": "", "session_id": "s9"], ["work_id": "w8"]])
        let groups = l.groups(commissions: ["w8": "  "], errands: [:])
        XCTAssertEqual(groups.map(\.title), ["Found in a commission", "Found in a commission", "Found in an errand"])
        XCTAssertEqual(groups.map(\.home), [.commission("w9"), .commission("w8"), .errand("s9")])
        XCTAssertEqual(groups.count, 3)
    }
}
