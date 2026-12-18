import XCTest
@testable import AgentKit

final class RailItemsTests: XCTestCase {
    private func work(_ id: String, phase: String = "implementing", needs: Int = 0, updated: String = "2026-12-17T10:00:00Z", extra: JSON = [:]) -> WorkItem {
        var j: JSON = ["id": id, "title": "Request \(id)", "repo": "app", "phase": phase, "needs_you": needs,
                       "created_at": "2026-12-17T08:00:00Z", "updated_at": updated]
        for (k, v) in extra { j[k] = v }
        return WorkItem(j)!
    }

    private func rows(_ works: [WorkItem]) -> [RequestRow] {
        RequestGrouping.groups(works: works, showClosed: false, separateWaiting: false).flatMap(\.rows)
    }

    func testListsInProgressOnlyAndLeavesOutDelivered() {
        let works = [work("a"), work("b", phase: "done"), work("c", phase: "cancelled")]
        let groups = RequestGrouping.groups(works: works, showClosed: false, separateWaiting: false)
        XCTAssertEqual(RailItems.items(groups: groups).map(\.id), ["w:a"])
    }

    func testNeedsYouFirstThenNewestFirst() {
        let works = [work("old", updated: "2026-12-17T09:00:00Z"), work("new", updated: "2026-12-17T11:00:00Z"),
                     work("ask", needs: 2, updated: "2026-12-17T08:30:00Z")]
        let groups = RequestGrouping.groups(works: works, showClosed: false, separateWaiting: false)
        XCTAssertEqual(RailItems.items(groups: groups).map(\.id), ["w:ask", "w:new", "w:old"])
    }

    func testDotAndBadgeRules() {
        let ask = RailItems.item(rows([work("a", needs: 3)])[0])
        XCTAssertTrue(ask.showsDot)
        XCTAssertEqual(ask.needsYou, 3)
        XCTAssertFalse(RailItems.item(rows([work("a")])[0]).showsDot)
        XCTAssertNil(RailItems.badge(0))
        XCTAssertEqual(RailItems.badge(4), "4")
        XCTAssertEqual(RailItems.badge(100), "99+")
    }

    func testProgressFromPiecesElsePhase() {
        XCTAssertEqual(RailItems.fraction(phase: "implementing", pieces: PieceProgress(done: 2, total: 5)), 0.4)
        XCTAssertEqual(RailItems.fraction(phase: "implementing", pieces: PieceProgress(done: 9, total: 5)), 1)
        XCTAssertEqual(RailItems.fraction(phase: "planning", pieces: nil)!, 1.0 / 6, accuracy: 1e-9)
        XCTAssertEqual(RailItems.fraction(phase: "implementing", pieces: PieceProgress(done: 0, total: 0))!, 4.0 / 6, accuracy: 1e-9)
        XCTAssertEqual(RailItems.fraction(phase: "done", pieces: nil), 1)
        XCTAssertNil(RailItems.fraction(phase: "cancelled", pieces: nil))
        XCTAssertNil(RailItems.fraction(phase: "something_new", pieces: nil))
    }

    func testStatusAndMonogram() {
        let item = RailItems.item(rows([work("a", extra: ["pieces_total": 5, "pieces_done": 2, "title": "fix the login"])])[0])
        XCTAssertEqual(item.monogram, "F")
        XCTAssertTrue(item.status.hasPrefix("Building"))
        XCTAssertTrue(item.status.contains("2 of 5"))
        XCTAssertEqual(RailItems.monogram("  ...  "), "•")
        XCTAssertEqual(RailItems.monogram("  3 things"), "3")
    }

    func testQuickFixHasNoProgress() {
        let fast = FastLaneItem(id: "s1", name: "Quick fix", project: "app", status: "working", exited: false)
        let items = RailItems.items(groups: RequestGrouping.groups(works: [], fast: [fast], separateWaiting: false))
        XCTAssertEqual(items.count, 1)
        XCTAssertNil(items[0].progress)
        XCTAssertTrue(items[0].isFast)
    }
}
