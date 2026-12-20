import Foundation
import XCTest
@testable import AgentKit

final class RoutingTests: XCTestCase {
    private func reply(customized: Bool = false) -> JSON {
        let table: JSON = [
            "1": [["model": "haiku", "effort": "low"]], "2": [["model": "haiku", "effort": "medium"], ["model": "sonnet", "effort": "low"]],
            "3": [["model": "sonnet", "effort": "medium", "kinds": ["ui", "backend"]]], "4": [["model": "opus", "effort": "medium"]],
            "5": [["model": "opus", "effort": "high"]],
        ]
        let weights: JSON = ["ambiguity": 0.2, "blast_radius": 0.15, "security": 0.15, "external_impact": 0.1, "cost": 0.05, "latency": 0.05, "novelty": 0.15, "verifiability": 0.15]
        var grade: JSON = [:]
        for g in 1...5 { grade[String(g)] = ["input": 1000 * g, "output": 500 * g, "cache_read": 20000, "requests": 3] as JSON }
        let estimates: JSON = ["grade": grade, "kind_scale": ["docs": 0.5, "ui": 1], "effort_scale": ["low": 0.7, "high": 1.4],
                               "context_scale": ["small": 0.6], "low_factor": 0.6, "high_factor": 2.0]
        let sensitive: JSON = ["**/auth/**": "touches_auth_or_permissions", ".github/workflows/**": "irreversible_or_publishes_outside"]
        return ["table": table, "weights": weights, "estimates": estimates,
                "defaults": ["table": table, "weights": weights, "estimates": estimates, "sensitive_paths": sensitive] as JSON,
                "customized": ["table": customized, "weights": false, "estimates": false, "review_rubric": true] as JSON,
                "sensitive_paths": sensitive,
                "rubric": [["id": "security", "facts": [["id": "touches_auth_or_permissions", "question": "Changes authentication", "level": 4]] as [JSON]],
                           ["id": "external_impact", "facts": [["id": "irreversible_or_publishes_outside", "question": "Publishes", "level": 5]] as [JSON]]] as [JSON],
                "review_rubric": [["id": "tests_pass", "question": "Tests pass", "required": true], ["id": "security", "question": "No leaks", "required": true, "when": "security >= 3"]] as [JSON],
                "review_rubric_default": [["id": "tests_pass", "question": "Tests pass", "required": true]] as [JSON],
                "models": [["model": "haiku", "tool": "claude", "installed": true, "rate_limited": false, "input_per_mtok": 1.0],
                           ["model": "opus", "tool": "claude", "installed": false, "rate_limited": false, "input_per_mtok": 5.0]] as [JSON],
                "kinds": ["ui", "docs"], "risks": ["low", "high"], "contexts": ["small", "large"], "efforts": ["low", "high"]]
    }

    func testReadsTheRoutingReply() {
        let c = RoutingConfig(reply(customized: true))
        XCTAssertTrue(c.customized)
        XCTAssertEqual(c.current.table[2]?.map(\.model), ["haiku", "sonnet"])
        XCTAssertEqual(c.current.table[3]?.first?.kinds, ["ui", "backend"])
        XCTAssertEqual(c.current.weights["security"], 0.15)
        XCTAssertEqual(c.current.tokens[3], TokenEstimate(input: 3000, output: 1500, cacheRead: 20000, requests: 3))
        XCTAssertEqual(c.current.kindScale["docs"], 0.5)
        XCTAssertEqual(c.current.highFactor, 2.0)
        XCTAssertEqual(c.defaults, c.current)
        XCTAssertEqual(c.models.map(\.label), ["Haiku", "Opus (not installed)"])
        XCTAssertEqual(c.kinds, ["ui", "docs"])
        XCTAssertEqual(c.modelChoices(including: "claude-x").first?.model, "claude-x", "a model already in the table stays pickable")
    }

    func testToleratesAnEmptyReply() {
        let c = RoutingConfig([:])
        XCTAssertFalse(c.customized)
        XCTAssertTrue(c.models.isEmpty)
        XCTAssertEqual(c.kinds.count, 8, "falls back to the documented kinds")
        XCTAssertEqual(c.efforts, ["low", "medium", "high", "xhigh", "max"])
        XCTAssertFalse(c.current.problems.isEmpty)
    }

    func testDraftRoundTripsAndOnlyChangedPartsAreSent() throws {
        let c = RoutingConfig(reply())
        var d = c.current
        XCTAssertNil(d.saveBody(against: c.current), "nothing changed, nothing to send")
        XCTAssertTrue(d.problems.isEmpty)
        d.weights["blast_radius"] = 0.5
        let body = try XCTUnwrap(d.saveBody(against: c.current))
        XCTAssertEqual(Set(body.keys), ["weights"])
        XCTAssertEqual(body.obj("weights").double("blast_radius"), 0.5)
        d.add(tier: 1, model: "sonnet", effort: "low")
        d.tokens[2]?.input = 99
        let both = try XCTUnwrap(d.saveBody(against: c.current))
        XCTAssertEqual(Set(both.keys), ["table", "weights", "estimates"])
        let tier1 = both.obj("table").list("1")
        XCTAssertEqual(tier1.map { $0.str("model") }, ["haiku", "sonnet"])
        XCTAssertNil(tier1[0]["kinds"], "an empty kinds list is not sent")
        XCTAssertEqual(both.obj("estimates").obj("grade").obj("2").int("input"), 99)
    }

    func testEditingTheTable() {
        var d = RoutingConfig(reply()).current
        let first = d.table[2]![0].uid, second = d.table[2]![1].uid
        d.move(tier: 2, uid: second, by: -1)
        XCTAssertEqual(d.table[2]?.map(\.model), ["sonnet", "haiku"])
        d.move(tier: 2, uid: second, by: -1)
        XCTAssertEqual(d.table[2]?.map(\.model), ["sonnet", "haiku"], "stops at the top")
        d.remove(tier: 2, uid: first)
        XCTAssertEqual(d.table[2]?.map(\.model), ["sonnet"])
        d.remove(tier: 2, uid: second)
        XCTAssertTrue(d.problems.contains("Level 2 needs at least one journeyman."))
    }

    func testChecksBeforeSending() {
        var d = RoutingConfig(reply()).current
        d.weights = ["blast_radius": 0, "ambiguity": 0]
        XCTAssertTrue(d.problems.contains("At least one weight must be above zero."))
        d.weights["blast_radius"] = -1
        XCTAssertTrue(d.problems.contains("Weights cannot be negative."))
        d.weights["blast_radius"] = 1
        d.lowFactor = 3
        XCTAssertEqual(d.problems.count, 1)
        d.lowFactor = 0.6
        d.table[1]?[0].model = " "
        XCTAssertEqual(d.problems, ["A journeyman at level 1 has no model."])
    }

    func testWeightShareIsAPercentOfTheTotal() {
        let d = RoutingDraft(weights: ["blast_radius": 1, "ambiguity": 1, "security": 2])
        XCTAssertEqual(d.weightShare("security"), 50)
        XCTAssertEqual(d.weightShare("blast_radius"), 25)
        XCTAssertEqual(d.weightShare("novelty"), 0)
    }

    func testCandidateSummary() {
        XCTAssertEqual(RoutingCandidate(uid: 1, model: "sonnet", effort: "high", kinds: ["docs", "test"]).summary, "Sonnet, careful (only for Writing, Checks)")
        XCTAssertEqual(RoutingCandidate(uid: 2, model: "haiku").summary, "Haiku")
    }

    func testSimulation() {
        let s = RoutingSimulation(["status": "assigned", "model": "claude-sonnet-4-5", "effort": "high", "tier": 4,
                                   "reason": "tier 4: cheapest", "est_low_usd": 0.4, "est_high_usd": 1.32,
                                   "candidates": [["model": "sonnet", "effort": "high", "eligible": true, "chosen": true],
                                                  ["model": "opus", "effort": "medium", "eligible": true],
                                                  ["model": "fable", "eligible": false, "rejected": "not installed"]] as [JSON]])
        XCTAssertFalse(s.blocked)
        XCTAssertEqual(s.headline, "Sonnet 4.5, careful would build it")
        XCTAssertEqual(s.levelText, "Level 4 of 5")
        XCTAssertEqual(s.costText, "Expected cost $0.40 to $1.32")
        XCTAssertEqual(s.candidates.map(\.text), ["Sonnet, careful: chosen", "Opus, steady: could do it, but costs more", "Fable: not installed"])
        let none = RoutingSimulation(["status": "blocked", "tier": 5, "reason": "nobody"])
        XCTAssertTrue(none.blocked)
        XCTAssertEqual(none.headline, "No journeyman could take it right now")
        XCTAssertEqual(none.costText, "")
        XCTAssertTrue(RoutingSimulation([:]).blocked)
    }

    func testSimulationRequestBody() {
        let b = RoutingSimulationRequest.body(kind: "docs", grade: 9, risk: "high", context: "large")
        XCTAssertEqual(b.str("kind"), "docs")
        XCTAssertEqual(b.int("grade"), 5, "clamped to 1 to 5")
        XCTAssertNil(b["budget_usd"])
        XCTAssertEqual(RoutingSimulationRequest.body(kind: "ui", grade: 0, risk: "low", context: "small", budgetUSD: 2).int("grade"), 1)
    }

    func testReadsTheRubricAndSensitivePaths() throws {
        let c = RoutingConfig(reply())
        XCTAssertEqual(c.rubric.map(\.name), ["Security", "Outside effects"])
        XCTAssertEqual(c.factIDs, ["touches_auth_or_permissions", "irreversible_or_publishes_outside"])
        XCTAssertEqual(c.question(of: "touches_auth_or_permissions"), "Changes authentication")
        XCTAssertEqual(c.question(of: "unknown_fact"), "Unknown fact")
        XCTAssertEqual(c.current.sensitive.map(\.path), ["**/auth/**", ".github/workflows/**"], "listed by pattern")
        XCTAssertEqual(c.current.sensitive.map(\.fact), ["touches_auth_or_permissions", "irreversible_or_publishes_outside"])
        XCTAssertEqual(c.current.sensitiveJSON.str("**/auth/**"), "touches_auth_or_permissions")
    }

    func testSensitivePathsAreEditedAndOnlySentWhenChanged() throws {
        let c = RoutingConfig(reply())
        var d = c.current
        XCTAssertNil(d.saveBody(against: c.current))
        d.addSensitive(path: "internal/store/schema.go", fact: "changes_stored_data_or_schema")
        let body = try XCTUnwrap(d.saveBody(against: c.current))
        XCTAssertEqual(Set(body.keys), ["sensitive_paths"])
        XCTAssertEqual(body.obj("sensitive_paths").str("internal/store/schema.go"), "changes_stored_data_or_schema")
        XCTAssertEqual(body.obj("sensitive_paths").count, 3)
        d.sensitive.removeAll()
        XCTAssertEqual(try XCTUnwrap(d.saveBody(against: c.current)).obj("sensitive_paths").count, 0, "an empty list is sent: no sensitive paths")
        d = c.current
        d.addSensitive(path: "  ", fact: "x")
        XCTAssertFalse(d.problems.isEmpty)
        d = c.current
        d.addSensitive(path: "**/auth/**", fact: "x")
        XCTAssertTrue(d.problems.contains { $0.contains("twice") })
    }

    func testReadsTheReviewRubric() {
        let c = RoutingConfig(reply())
        XCTAssertTrue(c.reviewRubricCustomized)
        XCTAssertEqual(c.reviewRubric.map(\.id), ["tests_pass", "security"])
        XCTAssertEqual(c.reviewRubricDefault.count, 1)
        XCTAssertTrue(c.reviewRubric[0].required)
        XCTAssertEqual(c.reviewRubric[0].whenText, "")
        XCTAssertEqual(c.reviewRubric[1].whenText, "Only when Security scores 3 or more")
        XCTAssertTrue(RoutingConfig([:]).reviewRubric.isEmpty)
    }

    func testReviewerSettings() {
        XCTAssertEqual(ReviewSettings(settings: [:]), ReviewSettings(model: "sonnet", effort: "medium", rounds: "3"), "unset shows the defaults")
        let saved = ReviewSettings(settings: ["work_reviewer_model": "opus", "work_reviewer_effort": "high", "work_review_rounds": 5])
        XCTAssertEqual(saved.model, "opus")
        XCTAssertEqual(saved.rounds, "5")
        var s = saved
        XCTAssertTrue(s.changes(from: saved).isEmpty)
        s.rounds = "2"
        s.model = "sonnet"
        XCTAssertEqual(s.changes(from: saved).map(\.0), ["work_reviewer_model", "work_review_rounds"])
        XCTAssertEqual(s.changes(from: saved).last?.1 as? Int, 2)
        for bad in ["0", "11", "x", ""] { s.rounds = bad; XCTAssertNotNil(s.roundsError, bad) }
        for ok in ["1", "10"] { s.rounds = ok; XCTAssertNil(s.roundsError, ok) }
    }

    func testSimulationTakesFactsNotSubScores() throws {
        let body = RoutingSimulationRequest.body(kind: "backend", facts: ["handles_secrets_or_credentials", "cross_cutting"])
        XCTAssertNil(body["grade"], "no grade, no sub-scores: the facts decide")
        XCTAssertEqual(body.obj("facts").bool("cross_cutting"), true)
        XCTAssertEqual(body.obj("facts").count, 2)
        XCTAssertNil(body["budget_usd"])
        XCTAssertEqual(RoutingSimulationRequest.body(kind: "ui", facts: [], budgetUSD: 2)["budget_usd"] as? Double, 2)
        let sim = RoutingSimulation(["status": "routed", "model": "opus", "effort": "high", "tier": 5,
                                     "grade": ["final": 5, "risk": "high", "categories": [["id": "security", "score": 5], ["id": "cost", "score": 1]] as [JSON]] as JSON])
        XCTAssertEqual(sim.gradeText, "Grade 5 · High risk")
        XCTAssertEqual(sim.raisedText, "Security 5")
        XCTAssertEqual(RoutingSimulation(["tier": 2]).gradeText, "")
    }
}
