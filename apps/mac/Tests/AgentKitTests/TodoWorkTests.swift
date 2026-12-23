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
        XCTAssertEqual(TodoStyle.workLinkSummary(title: "Search", phase: "implementing", closed: false), "Commission: Search · building")
        XCTAssertEqual(TodoStyle.workLinkSummary(title: "Search", phase: "implementing", closed: true), "Commission: Search · closed")
        XCTAssertEqual(TodoStyle.workLinkSummary(title: "Search", phase: "done", closed: true), "Commission: Search · delivered")
        XCTAssertEqual(TodoStyle.workLinkSummary(title: "Search", phase: "new_phase", closed: false), "Commission: Search · new phase")
        XCTAssertTrue(TodoStyle.canPlanAsWork(done: false, workID: ""))
        XCTAssertFalse(TodoStyle.canPlanAsWork(done: false, workID: "w1"))
        XCTAssertFalse(TodoStyle.canPlanAsWork(done: true, workID: ""))
    }

    func testATodoOffersBothRunAsTaskAndPlanAsJob() {
        XCTAssertEqual(TodoStyle.actions(done: false, workID: "", linkedTaskOpen: false), [.runAsTask, .planAsJob])
        // A task already on it: it can still become a job.
        XCTAssertEqual(TodoStyle.actions(done: false, workID: "", linkedTaskOpen: true), [.planAsJob])
        // Already planned as a job: it can still be run as a task.
        XCTAssertEqual(TodoStyle.actions(done: false, workID: "w1", linkedTaskOpen: false), [.runAsTask])
        XCTAssertEqual(TodoStyle.actions(done: true, workID: "", linkedTaskOpen: false), [])
        XCTAssertTrue(TodoStyle.canRun(done: false, linkedTaskOpen: false))
        XCTAssertFalse(TodoStyle.canRun(done: true, linkedTaskOpen: false))
    }

    func testTodoIconsMatchStartButtons() {
        XCTAssertEqual(TodoStyle.Action.runAsTask.symbol, StartMode.quick.symbol)
        XCTAssertEqual(TodoStyle.Action.runAsTask.symbol, "bolt")
        XCTAssertEqual(TodoStyle.Action.planAsJob.symbol, StartMode.plan.symbol)
        XCTAssertEqual(TodoStyle.Action.planAsJob.symbol, "list.bullet.clipboard")
    }

    func testRunBody() {
        XCTAssertTrue(TodoStyle.runBody(model: "", tool: "claude", confirm: false).isEmpty)
        let chosen = TodoStyle.runBody(model: "m1", tool: "claude", confirm: false)
        XCTAssertEqual(chosen["model"] as? String, "m1")
        XCTAssertEqual(chosen["tool"] as? String, "claude")
        XCTAssertNil(chosen["confirm_budget"])
        let again = TodoStyle.runBody(model: "m1", tool: "", confirm: true)
        XCTAssertEqual(again["confirm_budget"] as? Bool, true)
        XCTAssertNil(again["tool"])
    }

    func testTodoActionWords() {
        XCTAssertEqual(TodoStyle.Action.runAsTask.title, "Run as errand")
        XCTAssertEqual(TodoStyle.Action.planAsJob.title, "Plan as commission…")
        XCTAssertEqual(TodoStyle.Action.runAsTask.key, "⏎")
        XCTAssertEqual(TodoStyle.Action.planAsJob.key, "w")
        XCTAssertTrue(TodoStyle.subtitle.contains("as an errand"))
        XCTAssertTrue(TodoStyle.subtitle.contains("as a commission"))
    }
}

final class PendingRequestTests: XCTestCase {
    func testTakenOnce() {
        var r = PendingRequest()
        XCTAssertFalse(r.take(), "nothing asked")
        r.request()
        XCTAssertTrue(r.take())
        XCTAssertFalse(r.take(), "a request is taken once")
    }

    func testAnUntakenRequestExpires() {
        var r = PendingRequest()
        let t = r.request()
        r.expire(t)
        XCTAssertFalse(r.isPending)
        XCTAssertFalse(r.take(), "a view that appears later does not open the panel")
    }

    func testExpiringAnOldRequestLeavesANewerOne() {
        var r = PendingRequest()
        let old = r.request()
        r.request()
        r.expire(old)
        XCTAssertTrue(r.isPending)
        XCTAssertTrue(r.take())
    }
}

final class TodoCreateIssueTests: XCTestCase {
    func testOpenToDoWithRepoAndNoIssueCanCreateOne() {
        XCTAssertTrue(TodoStyle.canCreateIssue(done: false, repo: "guild", issueNumber: 0))
    }

    func testDoneToDoCannot() {
        XCTAssertFalse(TodoStyle.canCreateIssue(done: true, repo: "guild", issueNumber: 0))
    }

    func testToDoWithoutRepoCannot() {
        XCTAssertFalse(TodoStyle.canCreateIssue(done: false, repo: "", issueNumber: 0))
    }

    func testLinkedToDoCannot() {
        XCTAssertFalse(TodoStyle.canCreateIssue(done: false, repo: "guild", issueNumber: 7))
    }
}

final class TodoRowSlotTests: XCTestCase {
    private func slots(done: Bool = false, workID: String = "", linkedTaskOpen: Bool = false, canCreateIssue: Bool = true) -> Set<TodoStyle.RowButton> {
        TodoStyle.filledSlots(done: done, workID: workID, linkedTaskOpen: linkedTaskOpen, canCreateIssue: canCreateIssue)
    }

    func testSlotOrderIsFixed() {
        XCTAssertEqual(TodoStyle.RowButton.allCases, [.run, .plan, .createIssue, .edit, .delete])
    }

    func testOpenToDoFillsEverySlot() {
        XCTAssertEqual(slots(), Set(TodoStyle.RowButton.allCases))
    }

    func testLinkedErrandEmptiesRunOnly() {
        XCTAssertEqual(slots(linkedTaskOpen: true), [.plan, .createIssue, .edit, .delete])
    }

    func testLinkedWorkEmptiesPlanOnly() {
        XCTAssertEqual(slots(workID: "w1"), [.run, .createIssue, .edit, .delete])
    }

    func testIssueOrNoRepoEmptiesCreateIssueOnly() {
        XCTAssertEqual(slots(canCreateIssue: false), [.run, .plan, .edit, .delete])
    }

    func testDoneToDoKeepsOnlyEditAndDelete() {
        XCTAssertEqual(slots(done: true, canCreateIssue: false), [.edit, .delete])
    }

    func testEveryRowReservesAllSlotsWhateverIsFilled() {
        let rows = [slots(), slots(linkedTaskOpen: true), slots(workID: "w1"), slots(canCreateIssue: false), slots(done: true, canCreateIssue: false)]
        for filled in rows {
            XCTAssertEqual(TodoStyle.RowButton.allCases.count, 5)
            XCTAssertTrue(filled.isSubset(of: Set(TodoStyle.RowButton.allCases)))
            XCTAssertTrue(filled.isSuperset(of: [.edit, .delete]))
        }
    }
}
