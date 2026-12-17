import XCTest
@testable import AgentKit

final class WorkSupervisionTests: XCTestCase {
    private func entry(_ kind: String, _ data: JSON, body: String = "") -> WorkEntry {
        WorkEntry(["id": 7, "kind": kind, "body": body, "data": data])!
    }

    func testLoopRoundsAsStringsKeepTheLastFive() {
        let rounds = (1...7).map { "round \($0)" }
        let e = entry("stalled", ["cause": "loop", "rounds": rounds])
        XCTAssertTrue(WorkSupervision.isLoop(e))
        XCTAssertEqual(WorkSupervision.loopRounds(e), ["round 3", "round 4", "round 5", "round 6", "round 7"])
        XCTAssertEqual(WorkSupervision.loopRounds(e, limit: 2), ["round 6", "round 7"])
        XCTAssertEqual(WorkSupervision.loopRoundCount(e), 7)
    }

    func testLoopRoundsAsObjectsReadWhateverTextTheyCarry() {
        let e = entry("stalled", ["cause": "loop", "rounds": [
            ["from": "worker", "summary": "Is the cache keyed by user?"],
            ["role": "manager", "text": "Yes."],
            ["round": 9, "body": "Same question again"],
            ["unrelated": 1],
        ] as [JSON]])
        XCTAssertEqual(WorkSupervision.loopRounds(e), [
            "Round 1, worker: Is the cache keyed by user?",
            "Round 2, manager: Yes.",
            "Round 9: Same question again",
        ])
    }

    func testOtherStallsAndMissingFieldsAreQuiet() {
        XCTAssertFalse(WorkSupervision.isLoop(entry("stalled", ["cause": "restarts"])))
        XCTAssertEqual(WorkSupervision.loopRounds(entry("stalled", ["cause": "restarts", "rounds": ["a"]])), [])
        let bare = entry("stalled", ["cause": "loop"])
        XCTAssertEqual(WorkSupervision.loopRounds(bare), [])
        XCTAssertNil(WorkSupervision.loopRoundCount(bare))
        XCTAssertEqual(WorkSupervision.loopRoundCount(entry("stalled", ["cause": "loop", "round_count": 6])), 6)
        XCTAssertEqual(WorkSupervision.loopRoundCount(entry("stalled", ["cause": "loop", "rounds": 4])), 4)
    }

    func testStalledLoopFeedRowShowsTheRounds() {
        let e = entry("stalled", ["cause": "loop", "rounds": ["a", "b"]], body: "No progress")
        let row = WorkFeedView.row(e)
        XCTAssertEqual(row.detail, "No progress\na\nb")
        // An older stall renders exactly as before.
        XCTAssertEqual(WorkFeedView.row(entry("stalled", [:], body: "Stuck")).detail, "Stuck")
    }

    func testCapText() {
        XCTAssertEqual(WorkSupervision.capText(entry("approval_request", ["cap_usd": 5.0, "spent_usd": 5.12])), "Cap $5.00 · spent $5.12")
        XCTAssertEqual(WorkSupervision.capText(entry("approval_request", ["cap_usd": 5])), "Cap $5.00")
        XCTAssertEqual(WorkSupervision.capText(entry("approval_request", ["spent_usd": 1.5])), "Spent $1.50")
        XCTAssertNil(WorkSupervision.capText(entry("approval_request", ["kind": "budget"])))
    }

    func testBudgetFeedRowCarriesTheCap() {
        let e = entry("approval_request", ["kind": "budget", "warning": "Over the monthly budget", "cap_usd": 5.0, "spent_usd": 6.0])
        XCTAssertEqual(WorkFeedView.row(e).detail, "Over the monthly budget\nCap $5.00 · spent $6.00")
    }

    func testHealth() {
        XCTAssertNil(WorkSupervision.Health([:]))
        let h = WorkSupervision.Health(["rounds": 3, "restarts": 1, "last_reconcile_at": "2026-12-17T10:00:00Z"])
        XCTAssertEqual(h?.rounds, 3)
        XCTAssertEqual(h?.restarts, 1)
        let now = SessionOrder.date("2026-12-17T10:05:00Z")!
        let lines = h!.lines(now: now)
        XCTAssertEqual(lines.map(\.label), ["Manager and worker rounds", "Agent restarts", "Last checked"])
        XCTAssertEqual(lines.map(\.value), ["3", "1", "5m ago"])
        XCTAssertEqual(WorkSupervision.Health(["rounds": 1])!.lines().count, 2)
    }

    func testDetailWithoutHealthParses() {
        XCTAssertNil(WorkDetail(["work": ["id": "w1", "title": "t", "phase": "planning"] as JSON])?.health)
        let d = WorkDetail(["work": ["id": "w1", "title": "t", "phase": "planning"] as JSON, "health": ["rounds": 2] as JSON])
        XCTAssertEqual(d?.health?.rounds, 2)
    }
}
