import XCTest
@testable import AgentKit

/// The payloads below are the shapes the daemon sends (docs/work.md, "Hardening").
final class WorkSupervisionTests: XCTestCase {
    private func entry(_ kind: String, _ data: JSON, body: String = "", title: String = "") -> WorkEntry {
        WorkEntry(["id": 7, "kind": kind, "title": title, "body": body, "data": data])!
    }

    private func round(_ id: Int, _ kind: String, _ summary: String) -> JSON {
        ["entry": id, "kind": kind, "at": "2026-12-17T10:00:00Z", "summary": summary]
    }

    private func loop(rounds: Int = 6, last: [JSON]) -> WorkEntry {
        entry("stalled", ["cause": "loop", "rounds": rounds, "fingerprint": "ab12", "last": last],
              body: "6 rounds in a row", title: "The manager and the worker are going back and forth")
    }

    // MARK: Loop guard

    func testLoopRoundsKeepTheLastFiveOldestFirst() {
        let last = (1...8).map { round(40 + $0, "consult_answer", "answer \($0)") }
        let e = loop(rounds: 8, last: last)
        XCTAssertTrue(WorkSupervision.isLoop(e))
        XCTAssertEqual(WorkSupervision.loopLast(e).count, 8)
        XCTAssertEqual(WorkSupervision.loopLast(e).first?.entry, 41)
        XCTAssertEqual(WorkSupervision.loopRounds(e).first, "Master answered the journeyman: answer 4")
        XCTAssertEqual(WorkSupervision.loopRounds(e).last, "Master answered the journeyman: answer 8")
        XCTAssertEqual(WorkSupervision.loopRounds(e, limit: 2).count, 2)
        XCTAssertEqual(WorkSupervision.loopRoundCount(e), 8)
    }

    func testRoundKindsReadAsWords() {
        let e = loop(last: [round(1, "consult_answer", "Yes"), round(2, "worker_idle", ""), round(3, "worker_done", "Tests pass"), round(4, "something_new", "x")])
        XCTAssertEqual(WorkSupervision.loopRounds(e), [
            "Master answered the journeyman: Yes", "Journeyman stopped without reporting",
            "Journeyman reported done: Tests pass", "Something new: x",
        ])
    }

    func testOtherStallsAndMissingFieldsAreQuiet() {
        let send = entry("stalled", ["cause": "send", "role": "worker", "last": [round(1, "worker_idle", "x")]])
        XCTAssertFalse(WorkSupervision.isLoop(send))
        XCTAssertEqual(WorkSupervision.loopRounds(send), [])
        XCTAssertNil(WorkSupervision.loopRoundCount(send))
        XCTAssertFalse(WorkSupervision.isLoop(entry("stalled", ["cause": "panic"])))
        let bare = entry("stalled", ["cause": "loop"])
        XCTAssertEqual(WorkSupervision.loopRounds(bare), [])
        XCTAssertNil(WorkSupervision.loopRoundCount(bare))
    }

    func testStalledLoopFeedRowListsTheRounds() {
        let e = loop(last: [round(1, "consult_answer", "a"), round(2, "worker_idle", "")])
        let row = WorkFeedView.row(e)
        XCTAssertEqual(row.headline, "Stalled: The manager and the worker are going back and forth", "the daemon's own title is shown as it is")
        XCTAssertEqual(row.detail, "6 rounds in a row\nMaster answered the journeyman: a\nJourneyman stopped without reporting")
        XCTAssertEqual(WorkFeedView.row(entry("stalled", [:], body: "Stuck")).detail, "Stuck")
    }

    func testLoopGuardQuestionIsRecognised() {
        let q = entry("owner_question", ["kind": "loop_guard", "rounds": 6, "stalled": 5, "context": "6 rounds without a change in the worker's branch.",
                                         "questions": [["question": "Continue, redirect, or cancel the work?", "header": "Stalled",
                                                        "options": [["label": "Continue"], ["label": "Redirect"], ["label": "Cancel the work"]] as [JSON]] as JSON]])
        XCTAssertTrue(q.isLoopGuard)
        XCTAssertFalse(q.isSessionClosed)
        XCTAssertEqual(q.questions.first?.options.map(\.label), ["Continue", "Redirect", "Cancel the work"])
        XCTAssertFalse(entry("owner_question", ["kind": "session_closed"]).isLoopGuard)
    }

    // MARK: Cost cap

    func testCapText() {
        let full: JSON = ["cap_usd": 5.0, "cost_usd": 5.12]
        XCTAssertEqual(WorkSupervision.capText(entry("approval_request", full)), "Cap $5.00 · spent $5.12")
        XCTAssertEqual(WorkSupervision.capText(entry("approval_request", ["cap_usd": 5.0, "cost_usd": 5.12, "lower_bound": true])), "Cap $5.00 · spent at least $5.12")
        XCTAssertEqual(WorkSupervision.capText(entry("approval_request", ["cap_usd": 5])), "Cap $5.00")
        XCTAssertEqual(WorkSupervision.capText(entry("approval_request", ["cost_usd": 1.5])), "Spent $1.50")
        XCTAssertNil(WorkSupervision.capText(entry("approval_request", ["kind": "budget"])))
        // The old guess, `spent_usd`, is not what the daemon sends.
        XCTAssertEqual(WorkSupervision.capText(entry("approval_request", ["cap_usd": 5, "spent_usd": 9])), "Cap $5.00")
    }

    func testCostCapEntries() {
        let request = entry("approval_request", ["kind": "budget", "cost_cap": true, "version": 2, "warning": "The work reached its cap",
                                                 "cap_micros": 5_000_000, "cap_usd": 5.0, "cost_micros": 5_100_000, "cost_usd": 5.1])
        XCTAssertTrue(request.isBudgetRequest)
        XCTAssertTrue(request.isCostCapRequest)
        XCTAssertEqual(request.version, 2)
        let row = WorkFeedView.row(request)
        XCTAssertEqual(row.headline, "The cost cap was reached")
        XCTAssertEqual(row.detail, "The work reached its cap\nCap $5.00 · spent $5.10")
        // A budget approval that is not the cost cap keeps its own headline.
        let monthly = entry("approval_request", ["kind": "budget", "warning": "Over the monthly budget"])
        XCTAssertFalse(monthly.isCostCapRequest)
        XCTAssertEqual(WorkFeedView.row(monthly).headline, "Asked you to approve starting the journeyman")

        let warn = entry("checkpoint", ["checkpoint_kind": "cost_cap", "notify": true, "cap_micros": 5_000_000, "cap_usd": 5.0,
                                        "cost_micros": 4_000_000, "cost_usd": 4.0], body: "80% of the cap", title: "80% of the cost cap")
        XCTAssertTrue(warn.isCostCapWarning)
        let w = WorkFeedView.row(warn)
        XCTAssertEqual(w.headline, "Cost cap: 80% of the cost cap")
        XCTAssertEqual(w.detail, "80% of the cap\nCap $5.00 · spent $4.00")
        XCTAssertEqual(WorkFeedView.row(entry("checkpoint", ["checkpoint_kind": "cost_cap"])).headline, "Cost cap")
    }

    func testRaiseSuggestionAndParsing() {
        XCTAssertEqual(WorkCostCap.suggestedRaise(cap: 5), 7.5)
        XCTAssertEqual(WorkCostCap.suggestedRaise(cap: 3.33), 5.0)
        XCTAssertEqual(WorkCostCap.raiseText(7.5), "7.50")
        XCTAssertEqual(WorkCostCap.parseRaise("", cap: 5), .unchanged)
        XCTAssertEqual(WorkCostCap.parseRaise(" 7.5 ", cap: 5), .to(7.5))
        XCTAssertEqual(WorkCostCap.parseRaise("5", cap: 5), .invalid("Must be above the current cap of $5.00."))
        XCTAssertEqual(WorkCostCap.parseRaise("2", cap: 5), .invalid("Must be above the current cap of $5.00."))
        XCTAssertEqual(WorkCostCap.parseRaise("abc", cap: 5), .invalid("Use a number of dollars."))
        XCTAssertEqual(WorkCostCap.parseRaise("-1", cap: nil), .invalid("Use a number of dollars."))
        XCTAssertEqual(WorkCostCap.parseRaise("0", cap: nil), .invalid("Must be above zero."))
        XCTAssertEqual(WorkCostCap.parseRaise("3", cap: nil), .to(3))
    }

    func testParseCap() {
        XCTAssertEqual(WorkCostCap.parseCap("5"), 5)
        XCTAssertEqual(WorkCostCap.parseCap("0"), 0)
        XCTAssertEqual(WorkCostCap.parseCap("2.5"), 2.5)
        XCTAssertNil(WorkCostCap.parseCap("-1"))
        XCTAssertNil(WorkCostCap.parseCap("lots"))
        XCTAssertNil(WorkCostCap.parseCap(""))
    }

    func testCostCapOnTheDetail() {
        let base: JSON = ["work": ["id": "w1", "title": "t", "phase": "planning"] as JSON]
        let none = WorkDetail(base.merging(["cost": ["cost": "$1.20", "cost_micros": 1_200_000] as JSON]) { $1 })!
        XCTAssertNil(none.costCapLine)
        XCTAssertNil(none.capPercent)
        XCTAssertNil(none.capUSD)
        let capped = WorkDetail(base.merging(["cost": ["cost": "$1.20", "cost_micros": 1_200_000, "cap_micros": 5_000_000, "cap": "$5.00", "percent": 24] as JSON]) { $1 })!
        XCTAssertEqual(capped.costCapLine, "$1.20 of $5.00 (24%)")
        XCTAssertEqual(capped.capUSD, 5)
        XCTAssertEqual(capped.capPercent, 24)
        let low = WorkDetail(base.merging(["cost": ["cost": "$1.20", "lower_bound": true, "cap_micros": 5_000_000, "cap": "$5.00", "percent": 24] as JSON]) { $1 })!
        XCTAssertEqual(low.costCapLine, "at least $1.20 of $5.00 (24%)")
        XCTAssertEqual(WorkCostCap.fraction(percent: 24), 0.24, accuracy: 0.0001)
        XCTAssertEqual(WorkCostCap.fraction(percent: 130), 1)
        XCTAssertEqual(WorkCostCap.fraction(percent: nil), 0)
        XCTAssertEqual(WorkCostCap.line(cost: "$1.00", cap: "$2.00", percent: nil), "$1.00 of $2.00")
        XCTAssertNil(WorkCostCap.line(cost: "$1.00", cap: "", percent: 10))
    }

    // MARK: Mirrored messages and refreshes

    func testMirroredOwnerMessage() {
        let e = WorkEntry(["id": 9, "kind": "directive", "from_role": "owner", "to_role": "manager",
                           "body": "The owner told the worker: use the v2 endpoint",
                           "data": ["mirrored": true, "worker_session": "s-w"] as JSON])!
        XCTAssertTrue(e.isMirroredOwnerMessage)
        let row = WorkFeedView.row(e)
        XCTAssertEqual(row.headline, "You told the journeyman, and the master was told")
        XCTAssertEqual(row.detail, "use the v2 endpoint")
        // An ordinary directive from the owner is unchanged.
        let plain = WorkEntry(["id": 10, "kind": "directive", "from_role": "owner", "body": "hi", "data": [:] as JSON])!
        XCTAssertFalse(plain.isMirroredOwnerMessage)
        XCTAssertEqual(WorkFeedView.row(plain).headline, "You to the master")
    }

    func testRefreshRow() {
        let e = entry("progress", ["refreshed": true, "sha": "0123456789abcdef", "ref": "agent/work-x"], title: "Refreshed")
        XCTAssertTrue(e.isRefresh)
        let row = WorkFeedView.row(e)
        XCTAssertEqual(row.headline, "Master refreshed its checkout to 0123456")
        XCTAssertEqual(row.detail, "agent/work-x")
        XCTAssertEqual(WorkFeedView.row(entry("progress", ["refreshed": true])).headline, "Master refreshed its checkout")
    }

    // MARK: Health

    func testHealth() {
        XCTAssertNil(WorkSupervision.Health([:]))
        let h = WorkSupervision.Health(["rounds": 3, "restarts": 1, "send_failures": 2, "panics": 0, "last_reconcile_at": "2026-12-17T10:00:00Z"])
        XCTAssertEqual(h?.rounds, 3)
        XCTAssertEqual(h?.sendFailures, 2)
        XCTAssertEqual(h?.panics, 0)
        let now = SessionOrder.date("2026-12-17T10:05:00Z")!
        let lines = h!.lines(now: now)
        XCTAssertEqual(lines.map(\.label), ["Rounds without a change", "Agent restarts", "Send failures", "Panics", "Last checked"])
        XCTAssertEqual(lines.map(\.value), ["3", "1", "2", "0", "5m ago"])
        // Before the first reconcile the daemon omits the time.
        let fresh = WorkSupervision.Health(["rounds": 0, "restarts": 0, "send_failures": 0, "panics": 0])!
        XCTAssertEqual(fresh.lines().last?.value, "not yet")
    }

    func testDetailWithoutHealthParses() {
        XCTAssertNil(WorkDetail(["work": ["id": "w1", "title": "t", "phase": "planning"] as JSON])?.health)
        let d = WorkDetail(["work": ["id": "w1", "title": "t", "phase": "planning"] as JSON, "health": ["rounds": 2, "restarts": 0, "send_failures": 0, "panics": 0] as JSON])
        XCTAssertEqual(d?.health?.rounds, 2)
    }
}
