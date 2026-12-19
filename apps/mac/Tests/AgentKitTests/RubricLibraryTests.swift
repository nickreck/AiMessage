import Foundation
import XCTest
@testable import AgentKit

final class RubricLibraryTests: XCTestCase {
    private func item() -> RubricDocItem {
        RubricDocItem(["id": "house-style", "name": "House style", "description": "How we write", "projects": ["api"], "markdown": "Prefer small functions.",
                       "checks": [["name": "lint", "script": "print(1)"]] as [JSON]])!
    }

    func testDecodesTolerantly() {
        let i = item()
        XCTAssertEqual(i.id, "house-style")
        XCTAssertFalse(i.allProjects)
        XCTAssertEqual(i.holdsText, "Written rules and 1 check")
        XCTAssertEqual(i.projectsText(titles: ["api": "The API"]), "The API")
        XCTAssertNil(RubricDocItem(["name": "no id"]))
        let bare = RubricDocItem(["id": "x"])!
        XCTAssertEqual(bare.name, "x")
        XCTAssertTrue(bare.allProjects)
        XCTAssertEqual(bare.holdsText, "Empty")
        XCTAssertEqual(RubricDocItem.list(["rubrics": [["id": "a"], ["name": "bad"]] as [JSON]]).map(\.id), ["a"])
    }

    func testDraftRoundTripsToTheRequestBody() {
        var d = RubricDocDraft(item())
        XCTAssertFalse(d.differs(from: item()))
        XCTAssertEqual(d.problems, [])
        d.markdown = "Changed."
        XCTAssertTrue(d.differs(from: item()))
        let b = d.body
        XCTAssertEqual(b["name"] as? String, "House style")
        XCTAssertEqual(b["projects"] as? [String], ["api"])
        XCTAssertEqual(b["markdown"] as? String, "Changed.")
        XCTAssertEqual((b["checks"] as? [[String: String]])?.first?["name"], "lint")
        d.everyProject = true
        XCTAssertEqual(d.body["projects"] as? [String], ["*"])
    }

    func testProblemsAreCaughtBeforeSending() {
        var d = RubricDocDraft()
        XCTAssertTrue(d.problems.contains("Give the rubric a name."))
        XCTAssertTrue(d.problems.contains("Write some rules or add a check."))
        d.name = "X"
        d.markdown = "rule"
        XCTAssertEqual(d.problems, [])
        d.addCheck(name: "Bad Name", script: "1")
        XCTAssertTrue(d.problems.contains { $0.contains("lowercase") })
        d.checks[0].name = "ok"
        d.checks[0].script = "  "
        XCTAssertTrue(d.problems.contains("Check “ok” has no script."))
        d.checks[0].script = "1"
        d.addCheck(name: "ok", script: "2")
        XCTAssertTrue(d.problems.contains("Two checks are called “ok”."))
        d.checks.removeLast()
        d.everyProject = false
        XCTAssertTrue(d.problems.contains { $0.contains("at least one project") })
        d.projects = ["api"]
        XCTAssertEqual(d.problems, [])
        d.markdown = String(repeating: "a", count: RubricDocDraft.maxMarkdownBytes + 1)
        XCTAssertTrue(d.problems.contains { $0.contains("too long") })
    }

    func testPaths() {
        XCTAssertEqual(RubricLibraryText.path(), "/v1/rubrics")
        XCTAssertEqual(RubricLibraryText.path("a b"), "/v1/rubrics/a%20b")
        XCTAssertEqual(SkillText.docPath("tips"), "/v1/skills/tips/docs")
        XCTAssertEqual(SkillText.docPath("tips", name: "deploys"), "/v1/skills/tips/docs/deploys")
        XCTAssertEqual(RubricLibraryText.count(0), "No rubrics")
        XCTAssertEqual(RubricLibraryText.count(2), "2 rubrics")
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
}
