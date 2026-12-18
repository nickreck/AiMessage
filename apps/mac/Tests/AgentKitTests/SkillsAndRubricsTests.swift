import Foundation
import XCTest
@testable import AgentKit

final class SkillsAndRubricsTests: XCTestCase {
    // MARK: Skills

    private func skillJSON() -> JSON {
        ["id": "prod-db", "name": "Production database", "description": "Query the replica.", "projects": ["api", "web"], "read_only": true, "plugin": true,
         "mcp_servers": ["pg": ["command": "pg-mcp", "args": ["--ro"], "env": ["PGPASSWORD": "keychain:replica-password"]] as JSON,
                         "docs": ["type": "http", "url": "https://example.test/mcp", "headers": ["Authorization": "keychain:DOCS_TOKEN"]] as JSON] as JSON,
         "env": ["DB_TOKEN": "keychain:DB_TOKEN"], "allow_commands": ["./q"], "risk": ["changes_stored_data_or_schema"],
         "secrets": [["name": "replica-password", "ref": "keychain:replica-password", "set": true],
                     ["name": "DOCS_TOKEN", "ref": "keychain:DOCS_TOKEN", "set": false],
                     ["name": "AWS_TOKEN", "ref": "env:AWS_TOKEN", "set": true]] as [JSON]]
    }

    func testSkillDecodes() throws {
        let s = try XCTUnwrap(SkillItem(skillJSON()))
        XCTAssertEqual(s.name, "Production database")
        XCTAssertTrue(s.readOnly)
        XCTAssertFalse(s.allProjects)
        XCTAssertEqual(s.servers.map(\.name), ["docs", "pg"])
        XCTAssertEqual(s.servers[0].type, "http")
        XCTAssertEqual(s.servers[1].type, "stdio")
        XCTAssertEqual(s.servers[1].env.first?.value, "keychain:replica-password")
        XCTAssertTrue(s.needsCredential)
        XCTAssertEqual(s.missing.map(\.name), ["DOCS_TOKEN"])
        XCTAssertTrue(s.secrets[0].inKeychain)
        XCTAssertFalse(s.secrets[2].inKeychain)
        XCTAssertEqual(s.projectsText(titles: ["api": "Backend"]), "Backend, web")
        XCTAssertEqual(s.bringsText, "Instructions and 2 tool servers")
    }

    func testSkillDecodesDefensively() {
        XCTAssertNil(SkillItem([:]))
        let s = SkillItem(["id": "x"])
        XCTAssertEqual(s?.name, "x")
        XCTAssertTrue(s?.allProjects ?? false)
        XCTAssertFalse(s?.needsCredential ?? true)
        XCTAssertEqual(SkillItem.list(["skills": [["id": "a"], ["name": "no id"]] as [JSON]]).count, 1)
    }

    func testDraftPatchHasOnlyChanges() throws {
        let s = try XCTUnwrap(SkillItem(skillJSON()))
        var d = SkillDraft(s)
        XCTAssertNil(d.patch(against: s))
        d.readOnly = false
        d.name = " Replica "
        d.everyProject = true
        let patch = try XCTUnwrap(d.patch(against: s))
        XCTAssertEqual(Set(patch.keys), ["read_only", "name", "projects"])
        XCTAssertEqual(patch["projects"] as? [String], ["*"])
        d.servers[1].args = ["--ro", "--x"]
        XCTAssertNotNil(d.patch(against: s)?["mcp_servers"])
    }

    func testDraftProblems() {
        var d = SkillDraft()
        XCTAssertEqual(d.problems(), ["Give the skill a name."])
        d.name = "Tools"
        d.everyProject = false
        XCTAssertEqual(d.problems().count, 1)
        d.projects = ["web"]
        XCTAssertEqual(d.problems(requireServer: true), ["Add a tool server."])
        let id = d.addServer()
        XCTAssertTrue(d.problems().contains("Give each tool server a name."))
        d.servers[0].name = "a"
        XCTAssertTrue(d.problems().contains("a: say which command to run."))
        d.servers[0].command = "run"
        XCTAssertTrue(d.problems().isEmpty)
        d.servers[0].type = "http"
        XCTAssertTrue(d.problems().first?.contains("http://") ?? false)
        d.servers[0].url = "https://x.test"
        XCTAssertTrue(d.problems().isEmpty)
        XCTAssertNotEqual(id, 0)
    }

    func testCreateBodyCarriesServerShape() {
        var d = SkillDraft()
        d.name = "Tools"
        d.readOnly = true
        d.addServer()
        d.servers[0].name = "pg"
        d.servers[0].command = "pg-mcp"
        d.servers[0].args = ["--ro"]
        let body = d.createBody(id: "tools")
        XCTAssertEqual(body["projects"] as? [String], ["*"])
        XCTAssertEqual(body["read_only"] as? Bool, true)
        let server = (body["mcp_servers"] as? JSON)?.obj("pg")
        XCTAssertEqual(server?.str("command"), "pg-mcp")
        XCTAssertEqual(server?.strings("args"), ["--ro"])
        XCTAssertNil(server?["url"])
    }

    func testSlugAndNames() {
        XCTAssertEqual(SkillText.slug("Production database (read replica)", taken: []), "production-database-read-replica")
        XCTAssertEqual(SkillText.slug("AWS", taken: ["aws", "aws-2"]), "aws-3")
        XCTAssertEqual(SkillText.slug("***", taken: []), "skill")
        XCTAssertEqual(SkillText.suggestedName(fromPath: "/tmp/pg-skill_v2.zip"), "Pg skill v2")
    }

    func testArgsRoundTrip() {
        XCTAssertEqual(SkillText.splitArgs("--ro --name \"two words\" 'x y'"), ["--ro", "--name", "two words", "x y"])
        XCTAssertEqual(SkillText.splitArgs("  "), [])
        XCTAssertEqual(SkillText.splitArgs(SkillText.joinArgs(["a", "b c", ""])), ["a", "b c", ""])
    }

    func testCredentialNames() {
        XCTAssertNil(SkillRefs.nameProblem("DB_PASSWORD"))
        XCTAssertNotNil(SkillRefs.nameProblem("db password"))
        XCTAssertNotNil(SkillRefs.nameProblem("PATH"))
        XCTAssertNotNil(SkillRefs.nameProblem("AIMESSAGE_X"))
        XCTAssertNotNil(SkillRefs.nameProblem("1ABC"))
        XCTAssertNotNil(SkillRefs.nameProblem(" "))
        XCTAssertEqual(SkillRefs.keychainRef("X"), "keychain:X")
        XCTAssertTrue(SkillRefs.isReference("env:X"))
        XCTAssertFalse(SkillRefs.isReference("plain"))
    }

    func testPathsAndFailures() {
        XCTAssertEqual(SkillText.path("a b", secret: "X/Y"), "/v1/skills/a%20b/secrets/X/Y".replacingOccurrences(of: "X/Y", with: "X/Y"))
        XCTAssertTrue(SkillText.removeFailure("skill is in use by an open session").hasPrefix("An open session"))
        XCTAssertEqual(SkillText.removeFailure("boom"), "boom")
        let lib = [SkillItem(["id": "a", "name": "Alpha"])!]
        XCTAssertEqual(SkillText.names(["a", "gone"], in: lib), ["Alpha", "gone"])
    }

    // MARK: Grading rubric

    private func rubricJSON() -> JSON {
        ["categories": [
            ["id": "security", "label": "Security", "description": "exposure", "weight": 0.6,
             "facts": [["id": "handles_input", "question": "Parses input", "level": 3], ["id": "touches_auth", "question": "Auth", "level": 4]] as [JSON]],
            ["id": "novelty", "label": "How new", "description": "", "weight": 0.4, "facts": [["id": "new_thing", "question": "New", "level": 2]] as [JSON]],
        ] as [JSON],
         "floors": [["category": "security", "at_least": 4, "grade": 3]] as [JSON],
         "risk": ["high": [["category": "security", "at_least": 4]] as [JSON], "medium": [["category": "security", "at_least": 3]] as [JSON]] as JSON,
         "context": ["large": ["rules": [["category": "novelty", "at_least": 4]] as [JSON], "scope_entries_over": 8] as JSON,
                     "medium": ["rules": [] as [JSON], "scope_entries_over": 3] as JSON] as JSON,
         "code_facts": ["several_files": "", "touches_shared_code": "new_thing", "spans_layers": "", "cross_cutting": "",
                        "shared_code_dependents": 3, "layer_areas": 3, "cross_cutting_areas": 5] as JSON]
    }

    func testGradingRoundTripsToTheSameJSON() throws {
        let d = GradingDraft(rubricJSON())
        XCTAssertEqual(d.categories.count, 2)
        XCTAssertEqual(d.factKeys, ["handles_input", "touches_auth", "new_thing"])
        XCTAssertTrue(d.problems.isEmpty, "\(d.problems)")
        let a = try JSONSerialization.data(withJSONObject: d.json, options: .sortedKeys)
        let b = try JSONSerialization.data(withJSONObject: rubricJSON(), options: .sortedKeys)
        XCTAssertEqual(String(data: a, encoding: .utf8), String(data: b, encoding: .utf8))
        XCTAssertEqual(d, GradingDraft(rubricJSON()))
    }

    func testGradingReorderAddRemove() {
        var d = GradingDraft(rubricJSON())
        let first = d.categories[0].uid
        d.moveCategory(uid: first, by: 1)
        XCTAssertEqual(d.categoryKeys, ["novelty", "security"])
        d.moveCategory(uid: first, by: 1)
        XCTAssertEqual(d.categoryKeys, ["novelty", "security"], "moving off the end changes nothing")
        let fact = d.categories[1].facts[1].uid
        d.moveFact(uid: fact, by: -1)
        XCTAssertEqual(d.categories[1].facts.map(\.key), ["touches_auth", "handles_input"])
        d.addFact(to: first)
        XCTAssertTrue(d.problems.contains { $0.contains("has no question") })
        d.categories[1].facts[2].question = "Reads untrusted files from the network"
        d.nameFact(uid: d.categories[1].facts[2].uid)
        XCTAssertEqual(d.categories[1].facts[2].key, "reads_untrusted_files_from_the_network")
        XCTAssertTrue(d.problems.isEmpty, "\(d.problems)")
    }

    func testRemovingACategoryClearsWhatNamedIt() {
        var d = GradingDraft(rubricJSON())
        d.removeCategory(uid: d.categories[1].uid)
        XCTAssertEqual(d.categoryKeys, ["security"])
        XCTAssertTrue(d.contextLarge.isEmpty)
        XCTAssertEqual(d.codeFacts.sharedCode, "", "a code fact on a removed fact is turned off")
        XCTAssertTrue(d.problems.isEmpty, "\(d.problems)")
        d.removeCategory(uid: d.categories[0].uid)
        XCTAssertEqual(d.problems, ["Add at least one category."])
    }

    func testGradingProblems() {
        var d = GradingDraft(rubricJSON())
        d.categories[0].weight = 0
        d.categories[1].weight = 0
        XCTAssertTrue(d.problems.contains("At least one category needs a weight above 0."))
        d.categories[0].weight = 1
        d.categories[1].facts.append(GradingFactRow(uid: 99, key: "new_thing", question: "Dup", level: 9))
        XCTAssertTrue(d.problems.contains("Two facts share the id new_thing."))
        XCTAssertTrue(d.problems.contains { $0.contains("level must be from 2 to 5") })
        d.codeFacts.sharedCode = "nope"
        XCTAssertTrue(d.problems.contains { $0.contains("fact the app sets itself") })
        d.codeFacts.layerAreas = 0
        XCTAssertTrue(d.problems.contains { $0.contains("1 to 100") })
        XCTAssertEqual(d.weightShare(d.categories[0].uid), 100)
    }

    func testRenamingACategoryFollowsTheKeyIntoRules() {
        var d = GradingDraft(rubricJSON())
        d.addCategory()
        let uid = d.categories[2].uid
        d.addRule(\.riskHigh)
        d.riskHigh[d.riskHigh.count - 1].category = d.categories[2].key
        d.categories[2].label = "Data safety"
        d.nameCategory(uid: uid)
        XCTAssertEqual(d.categories[2].key, "data_safety")
        XCTAssertEqual(d.riskHigh.last?.category, "data_safety")
    }

    // MARK: Review and questions

    func testReviewRoundTripAndProblems() {
        let items: [JSON] = [["id": "tests_pass", "question": "Tests pass", "required": true],
                             ["id": "security", "question": "No leaks", "required": true, "when": "security >= 3"]]
        var d = ReviewDraft(items)
        XCTAssertEqual(d.checks[1].whenCategory, "security")
        XCTAssertEqual(d.checks[1].whenLevel, 3)
        XCTAssertEqual(d.json.count, 2)
        XCTAssertNil(d.json[0]["when"])
        XCTAssertEqual(d.json[1].str("when"), "security >= 3")
        XCTAssertTrue(d.problems(categories: ["security"]).isEmpty)
        XCTAssertEqual(d.problems(categories: ["novelty"]), ["A check depends on a category that is gone."])
        d.move(uid: d.checks[0].uid, by: 1)
        XCTAssertEqual(d.checks.map(\.key), ["security", "tests_pass"])
        d.add()
        XCTAssertTrue(d.problems(categories: ["security"]).contains("Every check needs a question."))
        d.checks[2].question = "Errors are handled"
        d.name(uid: d.checks[2].uid)
        XCTAssertEqual(d.checks[2].key, "errors_are_handled")
        d.remove(uid: d.checks[2].uid)
        XCTAssertEqual(d.checks.count, 2)
    }

    func testQuestionRubric() {
        let j: JSON = ["facts": [["id": "adds_cost", "question": "Adds cost", "important": true],
                                 ["id": "security_relevant", "question": "Security", "forces_class": "risky", "important": true]] as [JSON],
                       "none_rule": ["default_class": "approach", "by_fact": [["fact": "adds_cost", "class": "assumption"]] as [JSON]] as JSON]
        var d = QuestionDraft(j)
        XCTAssertEqual(d.facts[1].forcesClass, "risky")
        XCTAssertTrue(d.problems(classes: ["approach", "assumption", "risky"]).isEmpty)
        XCTAssertEqual(d.json.list("facts")[0]["forces_class"] == nil, true)
        XCTAssertEqual(d.json.obj("none_rule").list("by_fact").first?.str("class"), "assumption")
        d.removeFact(uid: d.facts[0].uid)
        XCTAssertTrue(d.byFact.isEmpty, "a rule for a removed fact goes with it")
        d.facts[0].forcesClass = "bogus"
        XCTAssertTrue(d.problems(classes: ["approach", "risky"]).contains("A question forces a kind of decision that does not exist."))
        XCTAssertEqual(RubricEditing.decisionClass("plan_revision"), "A change to the plan")
    }

    func testRubricConfigAndDaemonProblems() {
        let c = RubricConfig(["grading_rubric": rubricJSON(), "grading_rubric_default": rubricJSON(), "review_rubric": [] as [JSON],
                              "customized": ["grading_rubric": true] as JSON])
        XCTAssertTrue(c.gradingCustomized)
        XCTAssertFalse(c.reviewCustomized)
        XCTAssertEqual(c.decisionClasses, AutonomyExamples.classes)
        XCTAssertEqual(RubricConfig.daemonProblems("one thing; another thing; "), ["one thing", "another thing"])
    }

    func testEditsThatCancelOutAreNotChanges() {
        let base = GradingDraft(rubricJSON())
        var d = base
        d.addFact(to: d.categories[0].uid)
        XCTAssertNotEqual(d, base)
        d.removeFact(uid: d.categories[0].facts.last!.uid)
        XCTAssertEqual(d, base, "adding then removing a fact leaves nothing unsaved")
        var r = ReviewDraft([["id": "a", "question": "A"]])
        let rBase = r
        r.add()
        r.remove(uid: r.checks.last!.uid)
        XCTAssertEqual(r, rBase)
    }

    func testFinalizeGivesNewRowsIdsFromTheirWords() {
        var d = GradingDraft(rubricJSON())
        d.addCategory()
        d.categories[2].label = "Data safety"
        d.addFact(to: d.categories[2].uid)
        d.categories[2].facts[0].question = "Could it lose data"
        d.finalizeIDs()
        XCTAssertEqual(d.categories[2].key, "data_safety")
        XCTAssertEqual(d.categories[2].facts[0].key, "could_it_lose_data")
        var q = QuestionDraft(["facts": [] as [JSON]])
        q.addFact()
        q.facts[0].question = "Does it cost money"
        q.addRule()
        q.finalizeIDs()
        XCTAssertEqual(q.facts[0].key, "does_it_cost_money")
        XCTAssertEqual(q.byFact[0].fact, "does_it_cost_money", "a rule follows the new id")
    }

    func testIdentifier() {
        XCTAssertEqual(RubricEditing.identifier(from: "Can it ruin data?", fallback: "fact", taken: []), "can_it_ruin_data")
        XCTAssertEqual(RubricEditing.identifier(from: "9 lives", fallback: "fact", taken: []), "fact_9_lives")
        XCTAssertEqual(RubricEditing.identifier(from: "", fallback: "fact", taken: ["fact"]), "fact_2")
    }

    // MARK: Skills on pieces and approvals

    func testPieceAndApprovalSkillsDecode() {
        let p = PieceRow(["id": "a", "title": "T", "skills": ["prod-db", "aws"]])
        XCTAssertEqual(p?.skills, ["prod-db", "aws"])
        XCTAssertEqual(PieceRow(["id": "b", "title": "T"])?.skills, [])
        let refs = ApprovalSkill.list(["skills": [["id": "prod-db", "name": "Production database", "read_only": true], ["id": "aws", "name": "AWS"]] as [JSON]])
        XCTAssertEqual(refs.map(\.name), ["Production database", "AWS"])
        XCTAssertEqual(refs.map(\.readOnly), [true, false])
        XCTAssertTrue(ApprovalSkill.list([:]).isEmpty)
    }
}
