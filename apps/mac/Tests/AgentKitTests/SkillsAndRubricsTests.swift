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
        XCTAssertNotNil(SkillRefs.nameProblem("GUILD_X"))
        XCTAssertNotNil(SkillRefs.nameProblem("1ABC"))
        XCTAssertNotNil(SkillRefs.nameProblem(" "))
        XCTAssertEqual(SkillRefs.keychainRef("X"), "keychain:X")
        XCTAssertTrue(SkillRefs.isReference("env:X"))
        XCTAssertFalse(SkillRefs.isReference("plain"))
    }

    func testPathsAndFailures() {
        XCTAssertEqual(SkillText.path("a b", secret: "X/Y"), "/v1/skills/a%20b/secrets/X/Y".replacingOccurrences(of: "X/Y", with: "X/Y"))
        XCTAssertTrue(SkillText.removeFailure("skill is in use by an open session").hasPrefix("An open errand"))
        XCTAssertEqual(SkillText.removeFailure("boom"), "boom")
        let lib = [SkillItem(["id": "a", "name": "Alpha"])!]
        XCTAssertEqual(SkillText.names(["a", "gone"], in: lib), ["Alpha", "gone"])
    }

    func testSkillDocPaths() {
        XCTAssertEqual(SkillText.docPath("tips"), "/v1/skills/tips/docs")
        XCTAssertEqual(SkillText.docPath("tips", name: "deploys"), "/v1/skills/tips/docs/deploys")
    }

    func testSkillDocsHideTheFrontMatterTheDaemonAdds() {
        let md = "---\nname: \"deploys\"\ndescription: \"Team \\\"tips\\\"\"\n---\n\nDeploy on Tuesdays.\n"
        let d = SkillDoc(name: "deploys", markdown: md)
        XCTAssertEqual(d.body, "Deploy on Tuesdays.")
        XCTAssertEqual(d.description, "Team \"tips\"")
        XCTAssertEqual(SkillDoc(name: "x", markdown: "no front matter").body, "no front matter")
        XCTAssertEqual(SkillDoc.list(["docs": [["name": "a", "markdown": "m"], ["markdown": "orphan"]] as [JSON]]).map(\.name), ["a"])
        var draft = SkillDocDraft(uid: 1, d)
        XCTAssertNil(draft.problem)
        XCTAssertEqual(draft.savedName, "deploys")
        draft.markdown = " "
        XCTAssertNotNil(draft.problem)
        let fresh = SkillDocDraft(uid: 2, title: "", markdown: "text")
        XCTAssertEqual(fresh.problem, "Give the instructions a title.")
        XCTAssertEqual(fresh.body(description: "")["description"] == nil, true)
    }

    // MARK: Grading facts

    func testGradingFactsListEveryFactInCategoryOrder() {
        let rubric: JSON = ["categories": [
            ["id": "security", "label": "Security", "facts": [["id": "handles_input", "question": "Parses input", "level": 3], ["id": "touches_auth", "question": "Auth", "level": 4]] as [JSON]],
            ["id": "novelty", "label": "How new", "facts": [["id": "new_thing", "question": "New", "level": 2]] as [JSON]],
            ["id": "empty", "label": "Nothing"],
        ] as [JSON]]
        let facts = GradingFacts.list(rubric)
        XCTAssertEqual(facts.map(\.id), ["handles_input", "touches_auth", "new_thing"])
        XCTAssertEqual(facts.map(\.question), ["Parses input", "Auth", "New"])
        XCTAssertEqual(facts.map(\.category), ["Security", "Security", "How new"])
        XCTAssertTrue(GradingFacts.list([:]).isEmpty)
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
