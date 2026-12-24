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

    // MARK: Tabs

    func testPieceTabsAreNotNumberedAndShareTheHammer() throws {
        let b = try board(["api", "ui", "db"])
        let tabs = WorkPages.tabs(WorkPages.list(board: b, hasWorker: false, hasPullRequest: false), board: b)
        XCTAssertEqual(tabs.map(\.help), ["Overview", "Master", "Api", "Ui", "Db", "Bugs"])
        XCTAssertEqual(tabs.filter { $0.symbol == "hammer" }.count, 3)
    }

    func testTabsHelpIsTheTitle() throws {
        let pages: [WorkPage] = [.overview, .master, .worker, .pullRequest, .bugs]
        let tabs = WorkPages.tabs(pages, board: nil)
        XCTAssertEqual(tabs.map(\.help), ["Overview", "Master", "Builder", "Pull request", "Bugs"])
        XCTAssertEqual(tabs.map(\.symbol), pages.map(\.symbol))
    }

    func testTabsMissingPieceFallsBackToItsID() throws {
        let tabs = WorkPages.tabs([.piece("gone")], board: try board(["api"]))
        XCTAssertEqual(tabs.first?.title, "gone")
        XCTAssertEqual(tabs.first?.help, "gone")
        XCTAssertEqual(WorkPages.tabs([.piece("x")], board: nil).first?.title, "x")
    }

    func testPieceTabHelpIsItsTitle() throws {
        let b = try board(["api", "ui"])
        let tabs = WorkPages.tabs([.piece("api"), .piece("ui")], board: b)
        XCTAssertEqual(tabs.map(\.help), ["Api", "Ui"])
        XCTAssertEqual(tabs.map(\.title), ["Api", "Ui"])
        XCTAssertEqual(tabs.map(\.page), [.piece("api"), .piece("ui")])
    }

    func testTabsOfNoPagesIsEmpty() {
        XCTAssertTrue(WorkPages.tabs([], board: nil).isEmpty)
    }

    func testTabsWithPullRequestAndBugsFollowingPieces() throws {
        let b = try board(["api", "ui"])
        let tabs = WorkPages.tabs(WorkPages.list(board: b, hasWorker: false, hasPullRequest: true), board: b)
        XCTAssertEqual(tabs.map(\.help), ["Overview", "Master", "Api", "Ui", "Pull request", "Bugs"])
        XCTAssertEqual(tabs.last?.help, "Bugs")
    }

    // MARK: Page list

    func testPiecesModeListsOnePagePerPiece() throws {
        let pages = WorkPages.list(board: try board(["api", "ui"]), hasWorker: true, hasPullRequest: false)
        XCTAssertEqual(pages, [.overview, .master, .piece("api"), .piece("ui"), .bugs])
    }

    func testPiecesModeWithPullRequestEndsWithIt() throws {
        let pages = WorkPages.list(board: try board(["api"]), hasWorker: false, hasPullRequest: true)
        XCTAssertEqual(pages, [.overview, .master, .piece("api"), .pullRequest, .bugs])
    }

    func testSingleBuilderModeHasOneBuilderPage() {
        XCTAssertEqual(WorkPages.list(board: nil, hasWorker: true, hasPullRequest: false), [.overview, .master, .worker, .bugs])
        XCTAssertEqual(WorkPages.list(board: nil, hasWorker: true, hasPullRequest: true), [.overview, .master, .worker, .pullRequest, .bugs])
    }

    func testPlanningHasNoBuilderPage() {
        XCTAssertEqual(WorkPages.list(board: nil, hasWorker: false, hasPullRequest: false), [.overview, .master, .bugs])
    }

    func testTitles() throws {
        let b = try board(["api"])
        XCTAssertEqual(WorkPage.piece("api").title(board: b), "Api")
        XCTAssertEqual(WorkPage.piece("gone").title(board: b), "gone")
        XCTAssertEqual(WorkPage.worker.title(board: nil), "Builder")
        XCTAssertEqual(WorkPage.pullRequest.title(board: nil), "Pull request")
        XCTAssertEqual(WorkPage.bugs.title(board: nil), "Bugs")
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

    func testVerticalScrollThatDriftsSidewaysNeverSteps() {
        var swipe = PageSwipe()
        XCTAssertNil(swipe.feed(dx: 1, dy: 60, began: true, ended: false), "starts vertical")
        // Later the fingers drift sideways far enough to pass the threshold on their own.
        for _ in 0..<10 { XCTAssertNil(swipe.feed(dx: 12, dy: 2, began: false, ended: false)) }
        XCTAssertNil(swipe.feed(dx: 0, dy: 0, began: false, ended: true))
    }

    func testNewGestureAfterAVerticalOneCanStep() {
        var swipe = PageSwipe()
        XCTAssertNil(swipe.feed(dx: 1, dy: 60, began: true, ended: false))
        XCTAssertNil(swipe.feed(dx: 0, dy: 0, began: false, ended: true))
        XCTAssertEqual(swipe.feed(dx: 50, dy: 2, began: true, ended: false), -1, "the lock is cleared when a gesture ends")
    }

    // MARK: Fixture ids

    private let pieces = ["login", "ui"]

    func testFixtureRequestIds() {
        func ask(_ id: String) -> FixturePageRequest? { FixturePageRequest(id, pieceIDs: pieces) }
        XCTAssertEqual(ask("fixture:request"), FixturePageRequest("fixture:request", pieceIDs: []))
        XCTAssertEqual(ask("fixture:request")?.page, .overview)
        XCTAssertEqual(ask("fixture:request")?.open, false)
        XCTAssertEqual(ask("fixture:request:master")?.page, .master)
        XCTAssertEqual(ask("fixture:request:pr")?.page, .pullRequest)
        XCTAssertEqual(ask("fixture:request:bugs")?.page, .bugs)
        XCTAssertEqual(ask("fixture:request:bugs:open")?.open, true)
        XCTAssertEqual(ask("fixture:request:pr")?.variant, "")
        XCTAssertEqual(ask("fixture:request:pr:merge")?.variant, "merge")
        XCTAssertEqual(ask("fixture:request:pr:merge:open")?.variant, "merge")
        XCTAssertTrue(ask("fixture:request:pr:merge:open")?.open ?? false)
        XCTAssertEqual(ask("fixture:request:pr:open")?.variant, "", "open is not a variant")
        XCTAssertEqual(ask("fixture:request:master")?.variant, "")
        XCTAssertEqual(ask("fixture:request:login")?.page, .piece("login"))
        XCTAssertEqual(ask("fixture:request:open")?.page, .overview)
        XCTAssertEqual(ask("fixture:request:open")?.open, true)
        for (suffix, page) in [("master", WorkPage.master), ("pr", .pullRequest), ("login", .piece("login"))] {
            XCTAssertEqual(ask("fixture:request:\(suffix):open")?.page, page)
            XCTAssertEqual(ask("fixture:request:\(suffix):open")?.open, true)
        }
    }

    func testUnknownFixtureSegmentIsTheOverview() {
        let r = FixturePageRequest("fixture:request:nonsense", pieceIDs: pieces)
        XCTAssertEqual(r?.page, .overview, "never an empty piece page")
        XCTAssertEqual(FixturePageRequest("fixture:request:nonsense:open", pieceIDs: pieces)?.page, .overview)
        XCTAssertEqual(FixturePageRequest("fixture:request:", pieceIDs: pieces)?.page, .overview)
    }

    func testOtherIdsAreNotFixtureRequests() {
        XCTAssertNil(FixturePageRequest("fixture:chat", pieceIDs: pieces))
        XCTAssertNil(FixturePageRequest("settings:projects", pieceIDs: pieces))
    }

    func testRemovedPageResolvesToOverviewThenStaysThere() {
        let before: [WorkPage] = [.overview, .master, .piece("a")]
        let after: [WorkPage] = [.overview, .master]
        XCTAssertEqual(WorkPages.resolve(.piece("a"), in: before), .piece("a"))
        let gone = WorkPages.resolve(.piece("a"), in: after)
        XCTAssertEqual(gone, .overview)
        XCTAssertEqual(WorkPages.resolve(gone, in: before), .overview, "the piece coming back does not pull the page back")
    }

    // MARK: Which commission is shown

    func testShownCommission() {
        let shown = { WorkPages.shownWorkID(showingPage: $0, open: $1, selection: $2) }
        XCTAssertEqual(shown(false, .work("a"), "w:b"), "a", "an open commission wins over the selection")
        XCTAssertEqual(shown(false, nil, "w:b"), "b", "selected only: the page follows the selection")
        XCTAssertNil(shown(false, .other, "w:b"), "a session is open on top of the selected commission")
        XCTAssertNil(shown(false, nil, nil), "nothing selected")
        XCTAssertNil(shown(false, nil, "session-1"), "a selected session is not a commission")
        XCTAssertNil(shown(true, .work("a"), "w:a"), "the list page hides the commission")
    }
}
