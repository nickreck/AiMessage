import Foundation
import XCTest
@testable import AgentKit

final class RoutingTests: XCTestCase {
    private func reply(customized: Bool = false) -> JSON {
        let sensitive: JSON = ["**/auth/**": "touches_auth_or_permissions", ".github/workflows/**": "irreversible_or_publishes_outside"]
        return ["sensitive_paths": sensitive,
                "defaults": ["sensitive_paths": sensitive] as JSON,
                "customized": ["sensitive_paths": customized, "review_rubric": true] as JSON,
                "rubric": [["id": "security", "facts": [["id": "touches_auth_or_permissions", "question": "Changes authentication", "level": 4]] as [JSON]],
                           ["id": "external_impact", "facts": [["id": "irreversible_or_publishes_outside", "question": "Publishes", "level": 5]] as [JSON]]] as [JSON],
                "kinds": ["ui", "docs"]]
    }

    func testReadsTheRoutingReply() {
        let c = RoutingConfig(reply(customized: true))
        XCTAssertTrue(c.customized)
        XCTAssertEqual(c.defaults, c.current)
        XCTAssertEqual(c.kinds, ["ui", "docs"])
        XCTAssertEqual(c.rubric.map(\.name), ["Security", "Outside effects"])
        XCTAssertEqual(c.factIDs, ["touches_auth_or_permissions", "irreversible_or_publishes_outside"])
        XCTAssertEqual(c.question(of: "touches_auth_or_permissions"), "Changes authentication")
        XCTAssertEqual(c.question(of: "unknown_fact"), "Unknown fact")
    }

    func testToleratesAnEmptyReply() {
        let c = RoutingConfig([:])
        XCTAssertFalse(c.customized)
        XCTAssertTrue(c.current.paths.isEmpty)
        XCTAssertEqual(c.kinds.count, 8, "falls back to the documented kinds")
        XCTAssertTrue(c.current.problems.isEmpty)
    }

    func testReadsTheSensitivePaths() {
        let c = RoutingConfig(reply())
        XCTAssertEqual(c.current.paths.map(\.path), ["**/auth/**", ".github/workflows/**"], "listed by pattern")
        XCTAssertEqual(c.current.paths.map(\.fact), ["touches_auth_or_permissions", "irreversible_or_publishes_outside"])
        XCTAssertEqual(c.current.json.str("**/auth/**"), "touches_auth_or_permissions")
    }

    func testSensitivePathsAreEditedAndOnlySentWhenChanged() throws {
        let c = RoutingConfig(reply())
        var d = c.current
        XCTAssertNil(d.saveBody(against: c.current))
        d.add(path: "internal/store/schema.go", fact: "changes_stored_data_or_schema")
        let body = try XCTUnwrap(d.saveBody(against: c.current))
        XCTAssertEqual(Set(body.keys), ["sensitive_paths"])
        XCTAssertEqual(body.obj("sensitive_paths").str("internal/store/schema.go"), "changes_stored_data_or_schema")
        XCTAssertEqual(body.obj("sensitive_paths").count, 3)
        d.paths.removeAll()
        XCTAssertEqual(try XCTUnwrap(d.saveBody(against: c.current)).obj("sensitive_paths").count, 0, "an empty list is sent: no sensitive paths")
        d = c.current
        d.add(path: "  ", fact: "x")
        XCTAssertFalse(d.problems.isEmpty)
        d = c.current
        d.add(path: "**/auth/**", fact: "x")
        XCTAssertTrue(d.problems.contains { $0.contains("twice") })
    }

    func testTheCategoryNamesAreTheRubricsOwn() {
        XCTAssertEqual(RubricText.categories.map(\.name), ["How unclear", "How much it touches", "Security", "Outside effects", "Cost", "Speed", "How new", "How hard to check"])
    }

    func testSimulationOfAPieceAScriptChose() {
        let s = RoutingSimulation(["status": "assigned", "model": "claude-sonnet-4-5", "effort": "high", "tier": 4,
                                   "reason": "tier 4: chose", "est_low_usd": 0.4, "est_high_usd": 1.32, "script": "balanced routing", "scripts_ran": 2,
                                   "reviewer": ["model": "opus", "effort": "medium", "reason": "your routing script balanced routing chose it"] as JSON])
        XCTAssertFalse(s.blocked)
        XCTAssertEqual(s.headline, "Sonnet 4.5, careful would build it")
        XCTAssertEqual(s.levelText, "Level 4 of 5")
        XCTAssertEqual(s.costText, "Expected cost $0.40 to $1.32")
        XCTAssertEqual(s.whoText, "Chosen by “balanced routing” · Reviewed by Opus, steady")
        XCTAssertTrue(s.problemLines.isEmpty)
    }

    func testSimulationOfAPieceNobodyChose() {
        let none = RoutingSimulation(["status": "blocked", "tier": 5, "reason": "nobody", "scripts_ran": 0])
        XCTAssertTrue(none.blocked)
        XCTAssertEqual(none.headline, "No routing script is on, so nobody would build it")
        XCTAssertEqual(none.costText, "")
        XCTAssertEqual(none.whoText, "")
        let skipped = RoutingSimulation(["status": "blocked", "scripts_ran": 1, "script_problems": [["script": "pick", "reason": "it exited with status 3"]] as [JSON]])
        XCTAssertEqual(skipped.headline, "Nobody would build it: you would be asked")
        XCTAssertEqual(skipped.problemLines, ["“pick” was left out: it exited with status 3."])
        XCTAssertTrue(RoutingSimulation([:]).blocked)
    }

    func testSimulationTakesFactsAndFiles() throws {
        let body = RoutingSimulationRequest.body(kind: "backend", facts: ["handles_secrets_or_credentials", "cross_cutting"], scope: ["docs/a.md"])
        XCTAssertNil(body["grade"], "no grade: the facts decide")
        XCTAssertEqual(body.obj("facts").bool("cross_cutting"), true)
        XCTAssertEqual(body.obj("facts").count, 2)
        XCTAssertEqual(body.strings("scope"), ["docs/a.md"])
        XCTAssertNil(body["budget_usd"])
        XCTAssertNil(RoutingSimulationRequest.body(kind: "ui", facts: [])["scope"], "no files, nothing sent")
        XCTAssertEqual(RoutingSimulationRequest.body(kind: "ui", facts: [], budgetUSD: 2)["budget_usd"] as? Double, 2)
        XCTAssertEqual(RoutingSimulationRequest.scope(from: " a.go, b/c.go\n d.md ,,"), ["a.go", "b/c.go", "d.md"])
        let sim = RoutingSimulation(["status": "routed", "model": "opus", "effort": "high", "tier": 5,
                                     "grade": ["final": 5, "risk": "high", "categories": [["id": "security", "score": 5], ["id": "cost", "score": 1]] as [JSON]] as JSON])
        XCTAssertEqual(sim.gradeText, "Grade 5 · High risk")
        XCTAssertEqual(sim.raisedText, "Security 5")
        XCTAssertEqual(RoutingSimulation(["tier": 2]).gradeText, "")
    }
}
