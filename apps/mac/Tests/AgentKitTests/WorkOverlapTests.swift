import Foundation
import XCTest
@testable import AgentKit

final class WorkOverlapTests: XCTestCase {
    private func overlap(_ paths: [String], truncated: Int = 0) -> WorkOverlap {
        WorkOverlap(["kind": "errand", "id": "s1", "title": "Fix login", "basis": ["changed_changed"], "paths": paths, "truncated": truncated] as JSON)!
    }

    func testDetailParsesOverlapsAndDefaultsToEmpty() {
        let with = WorkDetail(["work": ["id": "w1"], "overlaps": [
            ["kind": "commission", "id": "w2", "title": "Other", "basis": ["scope_scope"], "paths": ["a.go"]],
            ["title": "no id"],
        ]] as JSON)
        XCTAssertEqual(with?.overlaps.count, 1)
        XCTAssertEqual(with?.overlaps.first?.paths, ["a.go"])
        XCTAssertEqual(WorkDetail(["work": ["id": "w1"]] as JSON)?.overlaps, [])
    }

    func testEngineerSeesPathsCappedAndDomainExpertSeesNone() {
        let o = overlap((1...8).map { "f\($0).go" })
        XCTAssertEqual(OverlapText.shownPaths(o).count, 5)
        XCTAssertEqual(OverlapText.moreLine(o), "and 3 more")
        let eng = OverlapText.detail(o, audience: .engineer)
        XCTAssertTrue(eng.contains("f1.go") && eng.hasSuffix("and 3 more"))
        XCTAssertFalse(eng.contains("f6.go"))
        let expert = OverlapText.detail(o, audience: .domainExpert)
        XCTAssertEqual(expert, "Changes some of the same files")
        XCTAssertFalse(expert.contains(".go"))
        XCTAssertEqual(OverlapText.moreLine(overlap(["a.go"], truncated: 2)), "and 2 more", "the daemon's cap counts too")
        XCTAssertNil(OverlapText.moreLine(overlap(["a.go"])))
        XCTAssertEqual(OverlapText.detail(overlap([]), audience: .engineer), "Changes some of the same files")
        XCTAssertEqual(OverlapText.kindLabel(o), "Errand")
    }

    func testOverlapLedgerRowIsPlain() {
        let e = WorkEntry(["id": 1, "kind": "overlap", "at": "2026-12-17T10:00:00Z", "from_role": "system", "to_role": "manager",
                           "title": "Overlapping work: Fix login", "body": "call related_work for details",
                           "data": ["overlap": ["title": "Fix login"]]] as JSON)!
        let row = ActivityText.row(e)
        XCTAssertEqual(row.headline, "Other work touches the same files: Fix login")
        XCTAssertEqual(row.detail, "")
        for word in ["related_work", "ledger", "manager", "worker"] {
            XCTAssertFalse(row.headline.lowercased().contains(word))
        }
    }
}
