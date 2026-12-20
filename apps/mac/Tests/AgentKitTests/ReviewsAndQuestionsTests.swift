import Foundation
import XCTest
@testable import AgentKit

/// The grade breakdown, the review of a piece and the questions log, in the owner's words.
final class ReviewsAndQuestionsTests: XCTestCase {
    private func gradedPiece(_ extra: JSON = [:]) -> JSON {
        let detail: JSON = [
            "final": 4, "floor": 4, "risk": "high", "context": "medium",
            "categories": [
                ["id": "security", "score": 5, "yes": ["handles_secrets_or_credentials"], "code": []],
                ["id": "blast_radius", "score": 3, "yes": [], "code": ["touches_shared_code"]],
                ["id": "cost", "score": 1, "yes": [], "code": []],
            ] as [JSON],
            "facts": [
                ["id": "handles_secrets_or_credentials", "category": "security", "level": 5, "set_by": "planner", "evidence": "reads the token in auth.go"],
                ["id": "touches_shared_code", "category": "blast_radius", "level": 3, "set_by": "code", "reason": "scope reaches 6 files"],
            ] as [JSON],
        ]
        var p: JSON = ["id": "api", "title": "Api", "status": "reviewing", "grade": 4, "grade_detail": detail, "review_round": 2,
                       "assignment": ["reason": "cheapest builder at level 4", "tier": 4] as JSON]
        for (k, v) in extra { p[k] = v }
        return p
    }

    func testGradeBreakdownNamesCategoriesAndFactsInPlainWords() throws {
        let piece = try XCTUnwrap(PieceRow(gradedPiece()))
        let b = piece.breakdown
        XCTAssertTrue(b.hasCategories)
        XCTAssertEqual(b.categories.map(\.name), ["Security", "How much it touches", "Cost"])
        XCTAssertEqual(b.categories.map(\.score), [5, 3, 1])
        XCTAssertEqual(b.facts.map(\.text), ["Handles secrets or credentials", "Touches shared code"])
        XCTAssertEqual(RubricText.setBy(b.facts[0].setBy), "Set by the master")
        XCTAssertEqual(b.facts[0].because, "reads the token in auth.go")
        XCTAssertEqual(RubricText.setBy(b.facts[1].setBy), "Set by the app")
        XCTAssertEqual(b.facts[1].because, "scope reaches 6 files", "a code-set fact shows its reason, not evidence")
        XCTAssertEqual(b.riskText, "High risk")
        XCTAssertTrue(b.floorText.contains("at least 4"))
        XCTAssertEqual(b.facts(in: "security").count, 1)
        XCTAssertEqual(piece.routeReason, "cheapest builder at level 4")
    }

    func testCategoryNamesAreOnePlainSet() {
        XCTAssertEqual(RubricText.categories.map(\.name), ["How unclear", "How much it touches", "Security", "Outside effects", "Cost", "Speed", "How new", "How hard to check"])
        XCTAssertEqual(RoutingDraft.weightKeys.map(\.label), RubricText.categories.map(\.name), "the Routing settings use the same names")
        let words = RubricText.categories.map(\.name).joined(separator: " ").lowercased()
        for jargon in ["consult", "disposition", "ledger", "blast", "radius"] { XCTAssertFalse(words.contains(jargon)) }
    }

    func testAnOldGraphKeepsShowingWhatItShowedBefore() throws {
        let piece = try XCTUnwrap(PieceRow(["id": "old", "title": "Old", "status": "merged", "grade": 3, "tier": 3, "grade_detail": ["final": 3] as JSON]))
        XCTAssertFalse(piece.breakdown.hasCategories)
        XCTAssertEqual(piece.gradeText, "Grade 3")
        XCTAssertFalse(piece.hasReview)
        XCTAssertEqual(piece.breakdown.riskText, "")
    }

    func testReviewingHasItsOwnLabel() {
        XCTAssertEqual(PieceText.status("reviewing"), "Being reviewed")
        XCTAssertNotEqual(PieceText.status("reviewing"), PieceText.status("verifying"))
        XCTAssertEqual(PieceText.tone("reviewing"), .wait)
        XCTAssertEqual(ReviewText.verdict("approved"), "Approved")
        XCTAssertEqual(ReviewText.verdict("changes_requested"), "Changes asked")
        XCTAssertEqual(ReviewText.round(2, of: 3), "Review round 2 of 3")
        XCTAssertEqual(ReviewText.severity("blocker"), "Must fix")
    }

    private let reviewJSON: JSON = [
        "entry": 41, "piece": "api", "round": 2, "verdict": "changes_requested", "summary": "Two things to fix.", "model": "sonnet",
        "items": [["id": "tests_pass", "result": "pass"], ["id": "in_scope", "result": "pass"], ["id": "repo_rules", "result": "fail", "evidence": "x"]] as [JSON],
        "findings": [
            ["severity": "minor", "file": "a.go", "line": 3, "what": "name", "fix": "rename"],
            ["severity": "blocker", "file": "internal/work/pieces.go", "line": 612, "what": "ignores the error", "fix": "return it"],
            ["severity": "blocker", "what": "no tests"],
        ] as [JSON],
    ]

    func testReviewFindingsAreGroupedBySeverityWorstFirst() throws {
        let r = try XCTUnwrap(PieceReview(reviewJSON))
        XCTAssertEqual(r.verdictText, "Changes asked")
        XCTAssertEqual(r.severitiesPresent, ["blocker", "minor"])
        XCTAssertEqual(r.findings("blocker").map(\.place), ["internal/work/pieces.go:612", ""])
        XCTAssertEqual(r.findings("blocker")[0].fix, "return it")
        XCTAssertEqual(r.checksText, "2 checks passed, 1 failed")
        XCTAssertEqual(r.failed, ["Repo rules"])
        XCTAssertEqual(r.round, 2)
        XCTAssertNil(PieceReview([:]), "no verdict, no review")
    }

    func testRoundsHistoryDecodesOldestFirstAndPieceCarriesItsNewestReview() throws {
        let list = PieceReview.list(["piece": "api", "reviews": [
            ["entry": 1, "round": 1, "verdict": "changes_requested"], ["entry": 2, "round": 2, "verdict": "approved"],
        ] as [JSON]])
        XCTAssertEqual(list.map(\.round), [1, 2])
        XCTAssertTrue(list[1].approved)
        let piece = try XCTUnwrap(PieceRow(gradedPiece(["review": ["round": 1, "verdict": "changes_requested", "findings": [["severity": "major", "what": "w"]] as [JSON]] as JSON])))
        XCTAssertEqual(piece.reviewRound, 2)
        XCTAssertEqual(piece.review?.findings.count, 1)
        XCTAssertTrue(piece.hasReview)
    }

    private func entry(_ id: Int64, _ kind: String, body: String = "", data: JSON) -> WorkEntry {
        WorkEntry(["id": id, "kind": kind, "body": body, "data": data])!
    }

    func testItemsTheReviewerCouldNotCheckAndThePlannersNote() throws {
        let review = try XCTUnwrap(PieceReview([
            "verdict": "approved", "round": 1,
            "items": [["id": "tests_pass", "result": "pass", "evidence": "e"],
                      ["id": "acceptance_met", "result": "unverified", "evidence": "scripts/demo-env.sh up was refused by the read-only guard"]] as [JSON],
        ]))
        XCTAssertEqual(review.unchecked.count, 1)
        XCTAssertEqual(review.unchecked.first?.evidence, "scripts/demo-env.sh up was refused by the read-only guard")
        XCTAssertEqual(review.checksText, "1 check passed, 1 could not be checked")
        let entries = [
            entry(1, "piece_accepted", data: ["piece": "a", "note": "ok"]),
            entry(2, "piece_accepted", data: ["piece": "b", "unverified": ["acceptance_met"], "unverified_note": "relying on the builder's output"]),
            entry(3, "checkpoint", data: ["completion": true, "unverified_note": "builders ran it"]),
        ]
        XCTAssertNil(ReviewCoverNote.of(piece: "a", in: entries))
        XCTAssertEqual(ReviewCoverNote.of(piece: "b", in: entries), "relying on the builder's output")
        XCTAssertEqual(ReviewCoverNote.wholeChange(in: entries), "builders ran it")
    }

    func testWaiverAndWholeChangeReviewComeFromTheLedger() {
        let entries = [
            entry(1, "piece_accepted", data: ["piece": "a", "note": "ok"]),
            entry(2, "piece_accepted", body: "fallback", data: ["piece": "b", "waived": true, "waive_reason": "the finding is about a file we do not touch", "review_round": 3]),
            entry(3, "review", data: ["piece": "", "integration": true, "round": 1, "verdict": "changes_requested", "findings": [] as [JSON]]),
            entry(4, "review", data: ["piece": "a", "round": 1, "verdict": "approved"]),
            entry(5, "checkpoint", data: ["completion": true, "waived": true, "waive_reason": "known gap"]),
        ]
        XCTAssertNil(ReviewWaiver.of(piece: "a", in: entries))
        XCTAssertEqual(ReviewWaiver.of(piece: "b", in: entries)?.reason, "the finding is about a file we do not touch")
        XCTAssertEqual(ReviewWaiver.of(piece: "b", in: entries)?.round, 3)
        XCTAssertEqual(PieceReview.wholeChange(entries)?.verdict, "changes_requested", "a piece review is not the whole-change review")
        XCTAssertEqual(PieceReview.wholeChange(entries)?.id, 3)
        XCTAssertEqual(ReviewWaiver.wholeChange(in: entries), "known gap")
        XCTAssertNil(PieceReview.wholeChange([entries[3]]))
    }

    func testActivityLinesForReviews() {
        let waived = entry(2, "piece_accepted", data: ["piece": "b", "waived": true, "waive_reason": "why"])
        XCTAssertEqual(PieceDecisions.activity(waived)?.headline, "Accepted anyway: why")
        XCTAssertEqual(PieceDecisions.activity(waived)?.detail, "")
        let review = entry(3, "review", data: ["integration": true, "verdict": "approved"])
        XCTAssertEqual(PieceDecisions.activity(review)?.headline, "The whole change was reviewed: approved")
    }

    // MARK: Questions

    private func question(_ extra: JSON = [:]) -> JSON {
        var q: JSON = ["id": 7, "work_id": "w1", "work_title": "Add login", "piece": "api", "asker_role": "builder", "asker_model": "claude-sonnet-4-5",
                       "question": "Which table?", "asked_at": "2026-12-18T10:00:00Z", "status": "answered", "answer": "users", "wait_seconds": 12,
                       "went_to_owner": false, "held": false]
        for (k, v) in extra { q[k] = v }
        return q
    }

    func testQuestionOutcomesInPlainWords() throws {
        XCTAssertEqual(QuestionItem(question())?.outcome, "Answered")
        XCTAssertEqual(QuestionItem(question(["disposition": "inform"]))?.outcome, "Answered and told you")
        XCTAssertEqual(QuestionItem(question(["status": "waiting", "answer": ""]))?.outcome, "Waiting")
        XCTAssertEqual(QuestionItem(question(["status": "with_owner", "went_to_owner": true, "answer": ""]))?.outcome, "Asked you")
        let asked = try XCTUnwrap(QuestionItem(question(["went_to_owner": true, "owner_answer": "yes, users", "disposition": "ask"])))
        XCTAssertEqual(asked.outcome, "Asked you")
        XCTAssertEqual(asked.tone, .quiet, "settled once you answered")
        XCTAssertEqual(QuestionItem(question(["status": "waiting", "answer": ""]))?.tone, .wait)
        XCTAssertTrue(asked.hasAnswer)
    }

    func testQuestionAskersAndWords() throws {
        XCTAssertEqual(QuestionItem(question())?.askerLine, "Journeyman (Sonnet 4.5)")
        XCTAssertEqual(QuestionItem(question(["asker_role": "reviewer", "asker_model": ""]))?.askerLine, "Inspector")
        XCTAssertEqual(QuestionItem(question(["asker_role": "worker"]))?.askerText, "Journeyman")
        XCTAssertNil(QuestionItem(["question": "no id"]))
        let words = ["Answered", "Answered and told you", "Asked you", "Waiting"]
        for w in words { for jargon in ["consult", "disposition", "ledger", "held"] { XCTAssertFalse(w.lowercased().contains(jargon)) } }
    }

    func testQuestionListAndSummary() {
        let list = QuestionList(["questions": [question(), question(["id": 8])] as [JSON],
                                 "summary": ["asked": 2, "answered_alone": 1, "answered_and_told": 0, "sent_to_owner": 1, "waiting": 0, "median_wait_seconds": 185.0] as JSON])
        XCTAssertEqual(list.items.map(\.id), [7, 8])
        XCTAssertEqual(list.summary.asked, 2)
        XCTAssertEqual(list.summary.sentToOwner, 1)
        XCTAssertEqual(list.summary.typicalWait, "3 minutes")
        XCTAssertEqual(QuestionText.duration(20), "Under a minute")
        XCTAssertEqual(QuestionText.duration(3900), "1 h 5 min")
        XCTAssertEqual(QuestionList().items.count, 0)
    }
}
