import Foundation
import XCTest
@testable import AgentKit

final class WorkPagesTests: XCTestCase {
    private func entry(_ id: Int, from: String = "", to: String = "", piece: String? = nil) throws -> WorkEntry {
        var j: JSON = ["id": id, "kind": "progress", "from_role": from, "to_role": to]
        if let piece { j["data"] = ["piece": piece] as JSON }
        return try XCTUnwrap(WorkEntry(j))
    }

    func testPieceLedgerKeepsOnlyEntriesNamingThePiece() throws {
        let entries = [try entry(1, piece: "api"), try entry(2, piece: "ui"), try entry(3), try entry(4, piece: "api")]
        XCTAssertEqual(WorkLedger.piece(entries, id: "api").map(\.id), [1, 4])
        XCTAssertEqual(WorkLedger.piece(entries, id: "none").count, 0)
        XCTAssertEqual(WorkLedger.piece(entries, id: "").count, 0, "an entry about no piece never belongs to a piece with an empty id")
    }

    // MARK: Fixture ids

    func testFixtureRequestIds() {
        func ask(_ id: String) -> FixturePageRequest? { FixturePageRequest(id) }
        XCTAssertEqual(ask("fixture:request")?.open, false)
        XCTAssertEqual(ask("fixture:request")?.variant, "")
        XCTAssertEqual(ask("fixture:request:open")?.open, true)
        XCTAssertEqual(ask("fixture:request:open")?.variant, "")
        XCTAssertEqual(ask("fixture:request:pr")?.variant, "")
        XCTAssertEqual(ask("fixture:request:pr:review")?.variant, "review")
        XCTAssertEqual(ask("fixture:request:pr:review:open")?.variant, "review")
        XCTAssertEqual(ask("fixture:request:pr:review:open")?.open, true)
        XCTAssertEqual(ask("fixture:request:pr:open")?.variant, "", "open is not a variant")
        XCTAssertEqual(ask("fixture:request:pr:open")?.open, true)
    }

    func testFixtureRequestInspector() {
        XCTAssertEqual(FixturePageRequest("fixture:request")?.inspect, "")
        XCTAssertEqual(FixturePageRequest("fixture:request:inspect:plan")?.inspect, "plan")
        XCTAssertEqual(FixturePageRequest("fixture:request:pr:green:inspect:deliverables")?.inspect, "deliverables")
        XCTAssertEqual(FixturePageRequest("fixture:request:pr:green:inspect:deliverables")?.variant, "green")
        XCTAssertEqual(FixturePageRequest("fixture:request:inspect:piece:open")?.open, true)
        XCTAssertEqual(FixturePageRequest("fixture:request:inspect")?.inspect, "", "inspect without a name opens nothing")
    }

    func testUnknownFixtureSegmentDrawsTheSamePage() {
        XCTAssertEqual(FixturePageRequest("fixture:request:nonsense"), FixturePageRequest("fixture:request"))
        XCTAssertEqual(FixturePageRequest("fixture:request:master:open"), FixturePageRequest("fixture:request:open"))
        XCTAssertEqual(FixturePageRequest("fixture:request:"), FixturePageRequest("fixture:request"))
        XCTAssertEqual(FixturePageRequest("fixture:request:nonsense:pr")?.variant, "", "pr is only a segment right after request")
    }

    func testOtherIdsAreNotFixtureRequests() {
        XCTAssertNil(FixturePageRequest("fixture:chat"))
        XCTAssertNil(FixturePageRequest("settings:projects"))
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
