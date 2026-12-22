import Foundation
import XCTest
@testable import AgentKit

final class PieceBoardTimeTests: XCTestCase {
    private func board(_ graph: JSON, statuses: [String] = ["planned"]) throws -> PieceBoard {
        var g = graph
        g["pieces"] = statuses.enumerated().map { ["id": "p\($0.offset)", "title": "P\($0.offset)", "status": $0.element] as JSON }
        return try XCTUnwrap(PieceBoard(detail: ["graph": g]))
    }

    func testBoardParsesTheTimeEstimate() throws {
        let b = try board(["estimate_p50_sec": 3_600, "estimate_p85_sec": 10_800, "estimate_time_basis": "history"])
        XCTAssertEqual(b.estP50Sec, 3_600)
        XCTAssertEqual(b.estP85Sec, 10_800)
        XCTAssertEqual(b.timeBasis, "history")
        XCTAssertEqual(b.timeText, "Likely done in about 1 h, up to 3 h after you approve")
    }

    func testDefaultsAreCalledARoughGuess() throws {
        let b = try board(["estimate_p50_sec": 3_600, "estimate_p85_sec": 10_800, "estimate_time_basis": "defaults"])
        XCTAssertEqual(b.timeText, "Likely done in about 1 h, up to 3 h after you approve (rough guess)")
    }

    func testOnceBuildingHasStartedItSaysHowMuchIsLeft() throws {
        let graph: JSON = ["estimate_p50_sec": 3_600, "estimate_p85_sec": 10_800, "estimate_time_basis": "history"]
        for started in ["building", "reviewing", "verifying", "merged", "skipped", "failed"] {
            XCTAssertEqual(try board(graph, statuses: ["planned", started]).timeText, "Likely done in about 1 h more, up to 3 h", started)
        }
        // Before anything started, whatever is ready or waiting, it is counted from approval.
        XCTAssertEqual(try board(graph, statuses: ["ready", "planned"]).timeText, "Likely done in about 1 h, up to 3 h after you approve")
        var guess = graph
        guess["estimate_time_basis"] = "defaults"
        XCTAssertEqual(try board(guess, statuses: ["merged", "planned"]).timeText, "Likely done in about 1 h more, up to 3 h (rough guess)")
    }

    func testABlockedPieceDoesNotMeanBuildingStarted() throws {
        let graph: JSON = ["estimate_p50_sec": 3_600, "estimate_p85_sec": 10_800, "estimate_time_basis": "history"]
        XCTAssertEqual(try board(graph, statuses: ["blocked", "planned"]).timeText, "Likely done in about 1 h, up to 3 h after you approve")
        XCTAssertEqual(try board(graph, statuses: ["blocked", "failed"]).timeText, "Likely done in about 1 h more, up to 3 h")
        XCTAssertEqual(try board(graph, statuses: ["planned", "failed"]).timeText, "Likely done in about 1 h more, up to 3 h")
    }

    func testAnOlderDaemonHasNoTimeEstimate() throws {
        let b = try board([:])
        XCTAssertEqual(b.estP50Sec, 0)
        XCTAssertEqual(b.estP85Sec, 0)
        XCTAssertEqual(b.timeBasis, "")
        XCTAssertEqual(b.timeText, "")
        XCTAssertEqual(try board(["estimate_p50_sec": 0, "estimate_p85_sec": 0, "estimate_time_basis": "defaults"]).timeText, "")
    }

    func testDurationUnits() {
        let cases: [(Int64, String)] = [
            (0, "under a minute"), (59, "under a minute"), (60, "1 min"), (2_700, "45 min"), (3_569, "59 min"), (3_570, "59 min"),
            (3_600, "1 h"), (5_400, "1.5 h"), (5_000, "1.5 h"), (10_800, "3 h"), (86_399, "24 h"),
            (86_400, "1 day"), (129_600, "1.5 days"), (172_800, "2 days"), (604_800, "7 days"), (-5, "under a minute"),
        ]
        for (seconds, want) in cases {
            XCTAssertEqual(PieceText.duration(seconds: seconds), want, "\(seconds) s")
        }
    }

    func testTimeRangeWording() {
        XCTAssertEqual(PieceText.timeRange(p50Sec: 600, p85Sec: 1_500, basis: "defaults"), "Likely done in about 10 min, up to 25 min after you approve (rough guess)")
        XCTAssertEqual(PieceText.timeRange(p50Sec: 7_200, p85Sec: 7_200, basis: "history"), "Likely done in about 2 h after you approve")
        XCTAssertEqual(PieceText.timeRange(p50Sec: 86_400, p85Sec: 259_200, basis: "history"), "Likely done in about 1 day, up to 3 days after you approve")
        XCTAssertEqual(PieceText.timeRange(p50Sec: 7_200, p85Sec: 7_200, basis: "history", building: true), "Likely done in about 2 h more")
        XCTAssertEqual(PieceText.timeRange(p50Sec: 600, p85Sec: 1_500, basis: "defaults", building: true), "Likely done in about 10 min more, up to 25 min (rough guess)")
        XCTAssertEqual(PieceText.timeRange(p50Sec: 0, p85Sec: 0, basis: "history"), "")
        // An empty basis is not history, so it is still a guess.
        XCTAssertEqual(PieceText.timeRange(p50Sec: 600, p85Sec: 600, basis: ""), "Likely done in about 10 min after you approve (rough guess)")
    }

    func testBudgetLineEndsWithTheTimeEstimate() {
        let time = PieceText.timeRange(p50Sec: 3_600, p85Sec: 10_800, basis: "history")
        XCTAssertEqual(WorkBudgetText.line(spentMicros: 1_200_000, capMicros: nil, estLowMicros: 3_100_000, estHighMicros: 9_400_000, timeText: time),
                       "Spent $1.20. Expected cost of all the pieces: $3.10 to $9.40. Likely done in about 1 h, up to 3 h after you approve.")
        XCTAssertEqual(WorkBudgetText.line(spentMicros: nil, capMicros: nil, estLowMicros: 0, estHighMicros: 0, timeText: ""), "")
    }
}
