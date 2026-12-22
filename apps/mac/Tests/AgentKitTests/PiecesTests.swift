import Foundation
import XCTest
@testable import AgentKit

final class PiecesTests: XCTestCase {
    private func piece(_ id: String, status: String = "planned", deps: [String] = [], extra: JSON = [:]) -> JSON {
        var p: JSON = ["id": id, "title": id.capitalized, "kind": "backend", "status": status, "grade": 3, "tier": 4,
                       "model": "claude-sonnet-4-5", "effort": "high", "depends_on": deps,
                       "est_low_micros": 400_000, "est_high_micros": 1_320_000, "cost_micros": 210_000]
        for (k, v) in extra { p[k] = v }
        return p
    }

    private func detail(_ pieces: [JSON], extra: JSON = [:]) -> JSON {
        var j: JSON = ["graph": ["pieces": pieces, "est_low_micros": 800_000, "est_high_micros": 2_640_000] as JSON, "plan_grade": 4]
        for (k, v) in extra { j[k] = v }
        return j
    }

    func testStatusWording() {
        XCTAssertEqual(PieceText.status("planned"), "Waiting on others")
        XCTAssertEqual(PieceText.status("planned", waitingOn: ["Api", "Tests"]), "Waiting on 2 pieces")
        XCTAssertEqual(PieceText.status("planned", waitingOn: ["Api"]), "Waiting on 1 piece")
        XCTAssertEqual(PieceText.status("planned", waitingOn: []), "Waiting on others")
        XCTAssertEqual(PieceText.status("ready"), "Ready to build")
        XCTAssertEqual(PieceText.status("building"), "Building")
        XCTAssertEqual(PieceText.status("verifying"), "Master is deciding")
        XCTAssertEqual(PieceText.status("reviewing"), "Being reviewed")
        XCTAssertEqual(PieceText.tone("reviewing"), .wait)
        XCTAssertEqual(PieceText.status("merged"), "Merged")
        XCTAssertEqual(PieceText.status("blocked"), "Blocked")
        XCTAssertEqual(PieceText.status("failed"), "Failed")
        XCTAssertEqual(PieceText.status("skipped"), "Skipped")
        XCTAssertEqual(PieceText.status("some_new_state"), "Some new state")
        XCTAssertEqual(PieceText.tone("failed"), .bad)
        XCTAssertEqual(PieceText.tone("merged"), .good)
    }

    func testCostRange() {
        XCTAssertEqual(PieceText.costRange(lowMicros: 400_000, highMicros: 1_320_000), "$0.40 to $1.32")
        XCTAssertEqual(PieceText.costRange(lowMicros: 500_000, highMicros: 500_000), "$0.50")
        XCTAssertEqual(PieceText.costRange(lowMicros: 0, highMicros: 0), "")
        XCTAssertEqual(PieceText.money(1), "<$0.01")
        XCTAssertEqual(PieceText.money(0), "$0.00")
    }

    func testBuilderInPlainWords() {
        XCTAssertEqual(PieceText.builder(model: "claude-opus-5-5", effort: "xhigh"), "Opus 5.5, extra careful")
        XCTAssertEqual(PieceText.builder(model: "sonnet", effort: ""), "Sonnet")
        XCTAssertEqual(PieceText.builder(model: "", effort: "high"), "No builder yet")
    }

    func testPlannedPieceWithAllDependenciesFinishedWaitsOnNoOne() throws {
        let board = try XCTUnwrap(PieceBoard(detail: detail([
            piece("api", status: "merged"),
            piece("docs", status: "skipped"),
            piece("ui", status: "planned", deps: ["api", "docs"]),
        ])))
        let ui = try XCTUnwrap(board.piece("ui"))
        XCTAssertEqual(board.waitingHelp(ui), "")
        XCTAssertEqual(board.statusText(ui), "Waiting on others")
    }

    func testBoardReadsPiecesAndWordsThem() throws {
        let board = try XCTUnwrap(PieceBoard(detail: detail([
            piece("api", status: "merged"),
            piece("ui", status: "planned", deps: ["api", "docs"]),
            piece("docs", status: "building"),
        ])))
        XCTAssertEqual(board.pieces.count, 3)
        XCTAssertEqual(board.planGrade, 4)
        XCTAssertEqual(board.estimateText, "$0.80 to $2.64")
        let ui = try XCTUnwrap(board.piece("ui"))
        XCTAssertEqual(board.statusText(ui), "Waiting on 1 piece", "a merged dependency is not waited on")
        XCTAssertEqual(board.waitingHelp(ui), "Waiting on Docs")
        XCTAssertEqual(board.waitingHelp(try XCTUnwrap(board.piece("docs"))), "", "not planned")
        XCTAssertEqual(board.waitingHelp(try XCTUnwrap(board.piece("api"))), "", "merged")
        XCTAssertEqual(board.dependsText(ui), "Needs Api and Docs first")
        XCTAssertEqual(ui.builderText, "Sonnet 4.5, careful")
        XCTAssertEqual(ui.kindText, "Behind the scenes")
        XCTAssertEqual(ui.gradeText, "Grade 3")
        XCTAssertEqual(ui.costText, "Estimated $0.40 to $1.32 · spent $0.21")
        XCTAssertEqual(board.piece("docs")?.costText, "Estimated $0.40 to $1.32 · spent $0.21")
        XCTAssertEqual(board.summary, "3 pieces: 1 merged, 1 building, 1 waiting")
        XCTAssertEqual(board.dependents(of: "api"), ["Ui"])
        XCTAssertEqual(board.dependents(of: "docs"), ["Ui"])
    }

    func testBoardToleratesMissingFields() throws {
        XCTAssertNil(PieceBoard(detail: [:]))
        XCTAssertNil(PieceBoard(detail: ["graph": NSNull()]))
        XCTAssertNil(PieceBoard(detail: ["graph": ["pieces": []] as JSON]))
        let board = try XCTUnwrap(PieceBoard(detail: ["graph": ["pieces": [["id": "a"], ["title": "no id"]]] as JSON]))
        XCTAssertEqual(board.pieces.count, 1)
        let a = board.pieces[0]
        XCTAssertEqual(a.title, "a")
        XCTAssertEqual(a.statusText, "Waiting on others")
        XCTAssertEqual(a.builderText, "No builder yet")
        XCTAssertEqual(a.costText, "")
        XCTAssertEqual(a.gradeText, "")
        XCTAssertFalse(a.canRetry)
        XCTAssertEqual(board.estimateText, "")
    }

    func testPieceReadsModelFromTheAssignmentWhenTopLevelIsMissing() throws {
        let p = try XCTUnwrap(PieceRow(["id": "a", "assignment": ["model": "haiku", "effort": "low", "tier": 1, "overridden": true] as JSON]))
        XCTAssertEqual(p.model, "haiku")
        XCTAssertEqual(p.tier, 1)
        XCTAssertTrue(p.overridden)
    }

    func testRetrySkipAndRerouteAvailability() throws {
        let considered: [JSON] = [
            ["model": "sonnet", "effort": "high", "eligible": true, "est_low_micros": 400_000, "est_high_micros": 1_320_000, "chosen": true],
            ["model": "opus", "effort": "medium", "eligible": false, "rejected": "rate limited"],
            ["model": "opus", "effort": "medium", "eligible": false],
        ]
        let blocked = try XCTUnwrap(PieceRow(piece("a", status: "blocked", extra: ["blocked_reason": "no builder", "assignment": ["considered": considered] as JSON])))
        XCTAssertTrue(blocked.canRetry && blocked.canSkip && blocked.canReroute)
        XCTAssertEqual(blocked.problem, "no builder")
        XCTAssertEqual(blocked.choices.count, 2, "the same builder is listed once")
        XCTAssertEqual(blocked.choices[0].label, "Sonnet, careful (about $0.40 to $1.32)")
        XCTAssertEqual(blocked.choices[1].label, "Opus, steady (cannot run now: rate limited)")
        let building = try XCTUnwrap(PieceRow(piece("b", status: "building", extra: ["assignment": ["considered": considered] as JSON])))
        XCTAssertFalse(building.canReroute)
        XCTAssertFalse(building.canRetry)
        let failed = try XCTUnwrap(PieceRow(piece("c", status: "failed", extra: ["fail_reason": "gave up"])))
        XCTAssertEqual(failed.problem, "gave up")
        XCTAssertFalse(failed.canReroute, "no candidates to choose from")
    }

    func testSkippedPiecesCountAsDoneInProgress() {
        XCTAssertEqual(PieceProgress(["piece_counts": ["planned": 1, "merged": 2, "skipped": 1, "failed": 0] as JSON]), PieceProgress(done: 3, total: 4))
        XCTAssertNil(PieceProgress(["piece_counts": ["planned": 0, "merged": 0] as JSON]))
        XCTAssertEqual(PieceProgress(["pieces_total": 4, "pieces_done": 3, "piece_counts": ["planned": 9] as JSON]), PieceProgress(done: 3, total: 4))
        XCTAssertEqual(PieceProgress(["graph": ["pieces": [["status": "skipped"], ["status": "ready"]]] as JSON]), PieceProgress(done: 1, total: 2))
    }

    func testBudgetLine() {
        XCTAssertEqual(WorkBudgetText.line(spentMicros: 1_200_000, capMicros: 5_000_000, estLowMicros: 3_100_000, estHighMicros: 9_400_000),
                       "Spent $1.20 of your $5.00 budget. Expected cost of all the pieces: $3.10 to $9.40. The high estimate is above the budget.")
        XCTAssertEqual(WorkBudgetText.line(spentMicros: 1_200_000, capMicros: nil, estLowMicros: 0, estHighMicros: 0), "Spent $1.20.")
        XCTAssertEqual(WorkBudgetText.line(spentMicros: nil, capMicros: nil, estLowMicros: 0, estHighMicros: 0), "")
        XCTAssertEqual(WorkBudgetText.line(spentMicros: nil, capMicros: nil, estLowMicros: 3_100_000, estHighMicros: 9_400_000, estLikelyMicros: 5_200_000),
                       "Expected cost to build and review: likely $5.20, $3.10 to $9.40.")
    }

    func testBoardReadsTheLikelyCost() throws {
        let board = try XCTUnwrap(PieceBoard(detail: ["graph": ["pieces": [["id": "a"]], "est_low_micros": 1_000_000, "est_high_micros": 3_000_000,
                                                               "est_usd": 1.75] as JSON]))
        XCTAssertEqual(board.estLikelyMicros, 1_750_000)
        XCTAssertEqual(try XCTUnwrap(PieceBoard(detail: ["graph": ["pieces": [["id": "a"]]] as JSON])).estLikelyMicros, 0)
    }

    func testPlanningEstimateText() throws {
        XCTAssertNil(PlanningEstimate([:]))
        let e = try XCTUnwrap(PlanningEstimate(["p50_micros": 1_600_000, "low_micros": 1_100_000, "high_micros": 2_400_000,
                                                "p50_sec": 300, "p85_sec": 720, "basis": "defaults"]))
        XCTAssertEqual(e.text, "Planning is likely to cost $1.60 ($1.10 to $2.40) and take about 5 min, up to 12 min (rough guess).")
        let h = try XCTUnwrap(PlanningEstimate(["p50_micros": 2_000_000, "basis": "history"]))
        XCTAssertEqual(h.text, "Planning is likely to cost $2.00.")
    }

    func testDeliverableInfo() {
        let list = DeliverableInfo.list(["deliverables": [
            ["kind": "pr", "url": "https://github.com/o/r/pull/12", "number": 12, "title": "Add search", "state": "open"],
            ["url": "https://x/y"], ["number": 3],
        ] as [JSON]])
        XCTAssertEqual(list.count, 2)
        XCTAssertEqual(list[0].label, "Pull request #12")
        XCTAssertEqual(list[0].stateText, "Open, waiting for your review")
        XCTAssertEqual(list[1].label, "Pull request")
        XCTAssertEqual(list[1].stateText, "Waiting for your review")
        XCTAssertEqual(DeliverableInfo(["url": "u", "state": "MERGED"])?.stateText, "Merged")
        XCTAssertTrue(DeliverableInfo.list([:]).isEmpty)
    }

    func testPieceDecisionsReadInPlainLanguage() throws {
        func entry(_ kind: String, piece: String = "api") -> WorkEntry {
            WorkEntry(["id": 7, "kind": "owner_question", "title": "Piece \"api\" cannot ...",
                       "data": ["kind": kind, "piece": piece, "questions": [["question": "Piece \"api\" cannot ...", "options": []]]] as JSON])!
        }
        XCTAssertEqual(PieceDecisions.headline(entry("piece_blocked"), pieceTitle: "Add search API"), "No builder can take \u{201C}Add search API\u{201D} right now. What now?")
        XCTAssertEqual(PieceDecisions.headline(entry("piece_failed"), pieceTitle: "Add search API"), "\u{201C}Add search API\u{201D} did not work out. Try again or skip it?")
        XCTAssertEqual(PieceDecisions.headline(entry("merge_conflict")), "\u{201C}api\u{201D} clashes with other work. Try again or skip it?")
        XCTAssertEqual(PieceDecisions.headline(entry("pr_failed", piece: "")), "The pull request could not be opened. Try again?")
        XCTAssertNil(PieceDecisions.headline(entry("loop_guard")))
        XCTAssertTrue(PieceDecisions.isPieceDecision(entry("piece_failed")))
        XCTAssertFalse(PieceDecisions.isPieceDecision(entry("loop_guard")))
        // Home and Needs you list the same plain headline.
        XCTAssertEqual(DecisionText.headline(entry("pr_failed", piece: "")), "The pull request could not be opened. Try again?")
        XCTAssertEqual(DecisionText.kindLabel(entry("piece_blocked")), "Piece")
        XCTAssertEqual(DecisionText.kindLabel(entry("pr_failed", piece: "")), "Delivery")
        XCTAssertEqual(ActivityText.row(entry("piece_failed")).headline, "\u{201C}api\u{201D} did not work out. Try again or skip it?")
    }

    func testFactoryLedgerEntriesHavePlainSentences() throws {
        let merged = try XCTUnwrap(WorkEntry(["id": 1, "kind": "piece_merged", "title": "Add search", "data": ["piece": "api"] as JSON]))
        XCTAssertEqual(ActivityText.row(merged).headline, "A piece was merged: Add search")
        let pr = try XCTUnwrap(WorkEntry(["id": 2, "kind": "deliverable", "data": [:] as JSON]))
        XCTAssertEqual(ActivityText.row(pr).headline, "Pull request opened")
        let unknown = try XCTUnwrap(WorkEntry(["id": 3, "kind": "brand_new", "title": "Something"]))
        XCTAssertEqual(ActivityText.row(unknown).headline, "Something")
    }

    func testDetailCarriesTheBoardAndDeliverables() throws {
        let d = try XCTUnwrap(WorkDetail([
            "work": ["id": "w1", "title": "T"] as JSON,
            "graph": ["pieces": [piece("a", status: "merged"), piece("b")]] as JSON,
            "deliverables": [["url": "https://github.com/o/r/pull/4", "number": 4]] as [JSON],
        ]))
        XCTAssertEqual(d.board?.pieces.count, 2)
        XCTAssertEqual(d.pieces, PieceProgress(done: 1, total: 2))
        XCTAssertEqual(d.deliverables.first?.label, "Pull request #4")
        let bare = try XCTUnwrap(WorkDetail(["work": ["id": "w2"] as JSON]))
        XCTAssertNil(bare.board)
        XCTAssertTrue(bare.deliverables.isEmpty)
    }

    /// A commission's plan is cut into pieces; "errand" is only for a standalone one-agent session.
    func testPieceProgressAndStatusSayPieces() {
        XCTAssertEqual(PieceProgress(done: 1, total: 1).text, "1 of 1 piece")
        XCTAssertEqual(PieceProgress(done: 2, total: 5).text, "2 of 5 pieces")
        XCTAssertEqual(DeliveryFormat.tasks(done: 0, total: 0), "No pieces yet")
    }
}
