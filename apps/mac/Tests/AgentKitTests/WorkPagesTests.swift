import Foundation
import XCTest
@testable import AgentKit

final class WorkPagesTests: XCTestCase {
    private func board(_ ids: [String]) throws -> PieceBoard {
        let pieces: [JSON] = ids.map { ["id": $0, "title": $0.capitalized, "status": "building"] }
        return try XCTUnwrap(PieceBoard(detail: ["graph": ["pieces": pieces] as JSON]))
    }

    private func entry(_ id: Int, from: String = "", to: String = "", piece: String? = nil) throws -> WorkEntry {
        var j: JSON = ["id": id, "kind": "progress", "from_role": from, "to_role": to]
        if let piece { j["data"] = ["piece": piece] as JSON }
        return try XCTUnwrap(WorkEntry(j))
    }

    // MARK: Page list

    func testPiecesModeListsOnePagePerPiece() throws {
        let pages = WorkPages.list(board: try board(["api", "ui"]), hasWorker: true, hasPullRequest: false)
        XCTAssertEqual(pages, [.overview, .master, .piece("api"), .piece("ui")])
    }

    func testPiecesModeWithPullRequestEndsWithIt() throws {
        let pages = WorkPages.list(board: try board(["api"]), hasWorker: false, hasPullRequest: true)
        XCTAssertEqual(pages, [.overview, .master, .piece("api"), .pullRequest])
    }

    func testSingleBuilderModeHasOneJourneymanPage() {
        XCTAssertEqual(WorkPages.list(board: nil, hasWorker: true, hasPullRequest: false), [.overview, .master, .worker])
        XCTAssertEqual(WorkPages.list(board: nil, hasWorker: true, hasPullRequest: true), [.overview, .master, .worker, .pullRequest])
    }

    func testPlanningHasNoJourneymanPage() {
        XCTAssertEqual(WorkPages.list(board: nil, hasWorker: false, hasPullRequest: false), [.overview, .master])
    }

    func testTitles() throws {
        let b = try board(["api"])
        XCTAssertEqual(WorkPage.piece("api").title(board: b), "Api")
        XCTAssertEqual(WorkPage.piece("gone").title(board: b), "gone")
        XCTAssertEqual(WorkPage.worker.title(board: nil), "Journeyman")
        XCTAssertEqual(WorkPage.pullRequest.title(board: nil), "Pull request")
    }

    func testStepStaysOnTheStrip() {
        let pages: [WorkPage] = [.overview, .master, .worker]
        XCTAssertEqual(WorkPages.step(from: .overview, by: 1, in: pages), .master)
        XCTAssertEqual(WorkPages.step(from: .worker, by: 1, in: pages), .worker)
        XCTAssertEqual(WorkPages.step(from: .overview, by: -1, in: pages), .overview)
        XCTAssertEqual(WorkPages.step(from: .piece("gone"), by: 1, in: pages), .master)
        XCTAssertEqual(WorkPages.step(from: .master, by: 1, in: []), .overview)
    }

    func testResolveFallsBackToOverview() {
        let pages: [WorkPage] = [.overview, .master]
        XCTAssertEqual(WorkPages.resolve(.master, in: pages), .master)
        XCTAssertEqual(WorkPages.resolve(.piece("gone"), in: pages), .overview)
    }

    // MARK: Ledger filters

    func testManagerFilterKeepsEntriesSentOrReceived() throws {
        let entries = [try entry(1, from: "manager", to: "owner"), try entry(2, from: "owner", to: "manager"),
                       try entry(3, from: "worker", to: "reviewer"), try entry(4)]
        XCTAssertEqual(WorkLedger.manager(entries).map(\.id), [1, 2])
        XCTAssertEqual(WorkLedger.manager([]).count, 0)
    }

    func testPieceFilterMatchesDataPiece() throws {
        let entries = [try entry(1, piece: "api"), try entry(2, piece: "ui"), try entry(3, from: "manager"), try entry(4, piece: "api")]
        XCTAssertEqual(WorkLedger.piece(entries, id: "api").map(\.id), [1, 4])
        XCTAssertEqual(WorkLedger.piece(entries, id: "none").count, 0)
        XCTAssertEqual(WorkLedger.piece(entries, id: "").count, 0, "an entry about no piece never belongs to a piece with an empty id")
    }

    func testWorkerFilter() throws {
        let entries = [try entry(1, from: "worker", to: "manager"), try entry(2, from: "manager", to: "worker"), try entry(3, from: "manager", to: "owner")]
        XCTAssertEqual(WorkLedger.worker(entries).map(\.id), [1, 2])
    }

    // MARK: Piece acceptance and scope

    func testPieceParsesAcceptanceAndScope() throws {
        let p = try XCTUnwrap(PieceRow(["id": "a", "acceptance": ["tests pass", "no new warnings"], "scope": ["internal/auth/**"]]))
        XCTAssertEqual(p.acceptance, ["tests pass", "no new warnings"])
        XCTAssertEqual(p.scope, ["internal/auth/**"])
    }

    func testPieceWithoutAcceptanceOrScopeHasNone() throws {
        let p = try XCTUnwrap(PieceRow(["id": "a"]))
        XCTAssertEqual(p.acceptance, [])
        XCTAssertEqual(p.scope, [])
    }

    // MARK: Swipe

    func testSwipeStepsOncePerGesture() {
        var swipe = PageSwipe()
        XCTAssertNil(swipe.feed(dx: -20, dy: 0, began: true, ended: false), "not far enough yet")
        XCTAssertEqual(swipe.feed(dx: -25, dy: 1, began: false, ended: false), 1, "swiping left goes to the next page")
        XCTAssertNil(swipe.feed(dx: -60, dy: 0, began: false, ended: false), "the same gesture steps once")
        XCTAssertNil(swipe.feed(dx: 0, dy: 0, began: false, ended: true))
        XCTAssertEqual(swipe.feed(dx: 50, dy: 0, began: true, ended: false), -1, "the next gesture starts fresh")
    }

    func testVerticalScrollNeverSteps() {
        var swipe = PageSwipe()
        XCTAssertNil(swipe.feed(dx: 30, dy: 80, began: true, ended: false))
        XCTAssertNil(swipe.feed(dx: 30, dy: 80, began: false, ended: false))
        XCTAssertNil(swipe.feed(dx: 30, dy: 80, began: false, ended: true))
    }
}
