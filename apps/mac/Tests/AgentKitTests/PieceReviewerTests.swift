import Foundation
import XCTest
@testable import AgentKit

final class PieceReviewerTests: XCTestCase {
    private func row(_ reviewer: JSON?) -> PieceRow? {
        var j: JSON = ["id": "a", "title": "A", "status": "reviewing", "review_round": 1, "reviewer_session": "r1"]
        if let reviewer { j["reviewer"] = reviewer }
        return PieceRow(j)
    }

    func testWhoChoseTheReviewerInPlainWords() {
        let cases: [(JSON, String)] = [
            (["model": "opus", "by": "master", "reason": "the master chose it"], "Reviewer: Opus. The master chose it."),
            (["model": "haiku", "by": "script", "reason": "your routing script pick-models chose it"],
             "Reviewer: Haiku. Your routing script pick-models chose it."),
            (["model": "sonnet", "by": "setting", "reason": "the built-in reviewer"], "Reviewer: Sonnet, the built-in reviewer."),
            (["model": "sonnet", "by": "fallback", "reason": "opus was not available, so the built-in reviewer was used"],
             "Reviewer: Sonnet. Opus was not available, so the built-in reviewer was used."),
            // A reviewer from before the choice was recorded has only its model.
            (["model": "claude-sonnet-4-5"], "Reviewer: Sonnet 4.5."),
        ]
        for (json, want) in cases {
            let r = row(json)?.reviewer
            XCTAssertEqual(r?.text, want, "\(json)")
            XCTAssertEqual(r?.model, json.str("model"))
            XCTAssertEqual(r?.by, json.str("by"))
        }
    }

    func testNoReviewerYet() {
        XCTAssertNil(row(nil)?.reviewer)
        XCTAssertNil(row(["by": "master"])?.reviewer, "a choice without a model is not shown")
    }
}
