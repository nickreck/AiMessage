import Foundation
import XCTest
@testable import AgentKit

final class CrossProjectTests: XCTestCase {
    private let titles = ["app": "Mac app", "mobile": "iPhone app"]

    // MARK: Requests

    func testCommissionBodySendsExtraReposOnlyWhenPicked() {
        let plain = WorkCreateBody.make(repo: "app", objective: "x", autonomy: 3)
        XCTAssertNil(plain["extra_repos"])
        let blank = WorkCreateBody.make(repo: "app", objective: "x", autonomy: 3, extraRepos: ["", ""])
        XCTAssertNil(blank["extra_repos"], "empty names are not projects")
        let several = WorkCreateBody.make(repo: "app", objective: "x", autonomy: 3, extraRepos: ["mobile", "cloud"])
        let extras = several.list("extra_repos").map { $0.str("repo") }
        XCTAssertEqual(extras, ["mobile", "cloud"])
        XCTAssertEqual(several.str("repo"), "app")
    }

    private func errand(tool: String, extras: [String]) -> JSON {
        ErrandBody.make(repo: "app", extraRepos: extras, model: "m", tool: tool, effort: "", name: "n", prompt: "p",
                        base: "", branch: "", newBranch: true, mode: "chat", role: "quick", confirmBudget: false)
    }

    func testErrandBodySendsExtraReposOnlyForClaude() {
        XCTAssertNil(errand(tool: "claude", extras: [])["extra_repos"])
        XCTAssertEqual(errand(tool: "claude", extras: ["mobile"]).list("extra_repos").map { $0.str("repo") }, ["mobile"])
        XCTAssertEqual(errand(tool: "auto", extras: ["mobile"]).list("extra_repos").count, 1)
        XCTAssertNil(errand(tool: "grok", extras: ["mobile"])["extra_repos"], "the daemon refuses several projects for another tool")
    }

    func testErrandBodyKeepsTheSingleProjectFields() {
        let body = errand(tool: "claude", extras: [])
        XCTAssertEqual(body.str("repo"), "app")
        XCTAssertEqual(body["no_repo"] as? Bool, false)
        XCTAssertEqual(body["new_branch"] as? Bool, true)
        XCTAssertEqual(body.str("role"), "quick")
        XCTAssertEqual(ErrandBody.make(repo: "", model: "", tool: "claude", effort: "", name: "", prompt: "", base: "", branch: "",
                                       newBranch: true, mode: "", role: "", confirmBudget: false)["no_repo"] as? Bool, true)
    }

    // MARK: Titles

    func testProjectsJoinedWithPlus() {
        XCTAssertEqual(ProjectNames.joined(["app", "mobile"], titles: titles), "Mac app + iPhone app")
        XCTAssertEqual(ProjectNames.joined(["app"], titles: titles), "Mac app")
        XCTAssertEqual(ProjectNames.joined(["app", "cloud"], titles: titles), "Mac app + cloud", "a project without a title shows its name")
        XCTAssertEqual(ProjectNames.joined(["", ""], titles: titles), "")
    }

    func testTickingKeepsOrderAndFirstIsMain() {
        let picked = ProjectPicks.toggled(ProjectPicks.toggled([], "a", several: true), "b", several: true)
        XCTAssertEqual(picked, ["a", "b"])
        var d = RequestDraft()
        d.projects = picked
        XCTAssertEqual(d.project, "a")
        XCTAssertEqual(d.extraProjects, ["b"])
    }

    func testUntickingMainMakesNextMain() {
        var d = RequestDraft()
        d.projects = ProjectPicks.toggled(["a", "b"], "a", several: true)
        XCTAssertEqual(d.project, "b")
        XCTAssertEqual(d.extraProjects, [])
    }

    func testUntickingLastLeavesNoneAndBlocksStart() {
        var d = RequestDraft()
        d.objective = "Fix it"
        d.projects = ProjectPicks.toggled(["a"], "a", several: true)
        XCTAssertEqual(d.projects, [])
        XCTAssertTrue(d.issues.contains("Choose a project."))
        XCTAssertFalse(d.canStart)
    }

    func testTickingReplacesWhenSeveralNotAllowed() {
        XCTAssertEqual(ProjectPicks.toggled(["a"], "b", several: false), ["b"])
        XCTAssertEqual(ProjectPicks.toggled([], "b", several: false), ["b"])
        XCTAssertEqual(ProjectPicks.toggled(["a"], "a", several: false), [], "unticking still clears it")
    }

    func testLimitedCutsToMainOnlyWhenSeveralNotAllowed() {
        XCTAssertEqual(ProjectPicks.limited(["a", "b"], several: false), ["a"])
        XCTAssertEqual(ProjectPicks.limited(["a", "b"], several: true), ["a", "b"])
        XCTAssertEqual(ProjectPicks.limited([], several: false), [])
    }

    func testKeptDropsGoneNamesAndFallsBackOnlyWhenNoneLeft() {
        XCTAssertEqual(ProjectPicks.kept(["a", "x", "b"], in: ["a", "b"], fallback: "c"), ["a", "b"])
        XCTAssertEqual(ProjectPicks.kept(["x"], in: ["a", "c"], fallback: "c"), ["c"])
        XCTAssertEqual(ProjectPicks.kept([], in: ["a"], fallback: "a"), ["a"])
        XCTAssertEqual(ProjectPicks.kept(["x"], in: ["a"], fallback: ""), [])
    }

    func testLabelNamesTheChoice() {
        XCTAssertEqual(ProjectPicks.label([], titles: titles), "Choose a project")
        XCTAssertEqual(ProjectPicks.label(["app"], titles: titles), "Mac app")
        XCTAssertEqual(ProjectPicks.label(["cloud"], titles: titles), "cloud")
        XCTAssertEqual(ProjectPicks.label(["app", "mobile"], titles: titles), "Mac app + iPhone app")
    }

    func testDraftWithTwoProjectsSendsMainAndExtras() {
        var d = RequestDraft()
        d.objective = "Fix it"
        d.projects = ["a", "b"]
        let work = WorkCreateBody.make(repo: d.project, objective: d.objective, autonomy: d.level, extraRepos: d.extraProjects)
        XCTAssertEqual(work["repo"] as? String, "a")
        XCTAssertEqual((work["extra_repos"] as? [JSON])?.map { $0["repo"] as? String }, ["b"])
        let errand = ErrandBody.make(repo: d.project, extraRepos: d.extraProjects, model: "m", tool: "claude", effort: "", name: "",
                                     prompt: "p", base: "", branch: "", newBranch: true, mode: "", role: "", confirmBudget: false)
        XCTAssertEqual(errand["repo"] as? String, "a")
        XCTAssertEqual((errand["extra_repos"] as? [JSON])?.map { $0["repo"] as? String }, ["b"])
    }

    func testDraftWithOneProjectSendsNoExtras() {
        var d = RequestDraft()
        d.projects = ["a"]
        let work = WorkCreateBody.make(repo: d.project, objective: "x", autonomy: 5, extraRepos: d.extraProjects)
        XCTAssertNil(work["extra_repos"])
        let errand = ErrandBody.make(repo: d.project, extraRepos: d.extraProjects, model: "m", tool: "claude", effort: "", name: "",
                                     prompt: "p", base: "", branch: "", newBranch: true, mode: "", role: "", confirmBudget: false)
        XCTAssertNil(errand["extra_repos"])
    }

    func testWorkItemListsEveryProject() throws {
        let one = try XCTUnwrap(WorkItem(["id": "w1", "repo": "app"]))
        XCTAssertEqual(one.extraRepos, [])
        XCTAssertEqual(RequestList.item(work: one).extraProjects, [])
        let two = try XCTUnwrap(WorkItem(["id": "w2", "repo": "app", "extra_repos": [["repo": "mobile", "base": "main"]]]))
        XCTAssertEqual(two.extraRepos, ["mobile"])
        let item = RequestList.item(work: two)
        XCTAssertEqual(ProjectNames.joined([item.project] + item.extraProjects, titles: titles), "Mac app + iPhone app")
    }

    // MARK: Decoding

    func testSessionWorktreeDecodes() throws {
        let w = try XCTUnwrap(SessionWorktree(["repo": "mobile", "repo_path": "/p/mobile", "branch": "agent/x", "base_branch": "main", "worktree": "/w/x"]))
        XCTAssertEqual(w.repo, "mobile")
        XCTAssertEqual(w.branch, "agent/x")
        XCTAssertEqual(w.worktree, "/w/x")
        XCTAssertNil(SessionWorktree(["branch": "agent/x"]), "a folder without a project is left out")
    }

    func testWorkDetailReadsProjectsAndOldPayloadsWithout() throws {
        let old = try XCTUnwrap(WorkDetail(["work": ["id": "w1", "repo": "app"] as JSON]))
        XCTAssertEqual(old.projects, [])
        let detail = try XCTUnwrap(WorkDetail([
            "work": ["id": "w1", "repo": "app"] as JSON,
            "repos": [
                ["repo": "app", "base": "main", "integration_branch": "agent/w", "pr": ["url": "https://github.com/o/app/pull/3", "number": 3, "state": "open"]],
                ["repo": "mobile", "base": "main"],
            ] as [JSON],
        ]))
        XCTAssertEqual(detail.projects.map(\.repo), ["app", "mobile"])
        XCTAssertEqual(detail.projects[0].pullRequest?.number, 3)
        XCTAssertEqual(detail.projects[0].integrationBranch, "agent/w")
        XCTAssertNil(detail.projects[1].pullRequest)
    }

    private func pr(_ project: String, number: Int, phase: String = "draft_ready", prPhase: String? = nil) -> JSON {
        var j: JSON = ["number": number, "url": "https://github.com/o/\(project)/pull/\(number)", "state": "OPEN", "draft": true,
                       "project": project, "phase": phase]
        if let prPhase { j["pr_phase"] = prPhase }
        return j
    }

    func testPullRequestListReadsEveryProject() {
        let list = PullRequestPage.list(["prs": [pr("app", number: 1), pr("mobile", number: 1), ["title": "no number"] as JSON]])
        XCTAssertEqual(list.map(\.project), ["app", "mobile"])
        XCTAssertEqual(PullRequestPage.list([:]).count, 0, "an old reply without prs lists none")
    }

    func testEachPullRequestUsesItsOwnPhase() throws {
        let list = PullRequestPage.list(["prs": [pr("app", number: 1, phase: "pr_open", prPhase: "in_review"),
                                                 pr("mobile", number: 2, phase: "pr_open", prPhase: "draft_ready")]])
        XCTAssertTrue(list[0].canMerge)
        XCTAssertFalse(list[1].canMerge)
        XCTAssertTrue(list[1].canMarkReady)
        let old = try XCTUnwrap(PullRequestPage(pr("app", number: 3, phase: "in_review")))
        XCTAssertTrue(old.canMerge, "without pr_phase the commission's phase applies, as before")
    }

    func testRepoQueryNamesTheProject() {
        XCTAssertEqual(PullRequestPage.repoQuery(""), "")
        XCTAssertEqual(PullRequestPage.repoQuery("mobile"), "?repo=mobile")
        XCTAssertEqual(PullRequestPage.repoQuery("a b&c"), "?repo=a%20b%26c")
    }

    func testSessionWorktreeListWithAndWithoutTheField() {
        XCTAssertEqual(SessionWorktree.list(from: ["id": "s1", "repo": "app"]), [], "an older daemon sends no extra_worktrees")
        let row: JSON = ["extra_worktrees": [["repo": "mobile", "branch": "b"], ["branch": "no repo"]] as [JSON]]
        XCTAssertEqual(SessionWorktree.list(from: row).map(\.repo), ["mobile"])
    }

    func testSessionProjectsJoinMainThenExtras() throws {
        let extras = SessionWorktree.list(from: ["extra_worktrees": [["repo": "mobile"]] as [JSON]])
        XCTAssertEqual(ProjectNames.joined(main: "app", extras: extras, titles: titles), "Mac app + iPhone app")
        XCTAssertEqual(ProjectNames.joined(main: "app", extras: [], titles: titles), "Mac app")
    }

    func testReplacingKeepsOneEntryPerProject() throws {
        let a = try XCTUnwrap(PullRequestPage(pr("app", number: 1)))
        let m = try XCTUnwrap(PullRequestPage(pr("mobile", number: 2)))
        let a2 = try XCTUnwrap(PullRequestPage(pr("app", number: 1, phase: "in_review")))
        XCTAssertEqual(PullRequestPage.replacing(m, in: [a]).map(\.project), ["app", "mobile"], "a new project is added")
        let replaced = PullRequestPage.replacing(a2, in: [a, m])
        XCTAssertEqual(replaced.map(\.project), ["app", "mobile"])
        XCTAssertEqual(replaced[0].phase, "in_review")
    }

    func testExtraProjectsUnavailableNamesClaude() {
        XCTAssertNil(ErrandBody.extraProjectsUnavailable(tool: "claude"))
        XCTAssertEqual(ErrandBody.extraProjectsUnavailable(tool: "grok")?.hasPrefix("Several projects need Claude"), true)
    }

    // MARK: Showing, filtering and grouping every project

    private func entry(_ id: String, _ repo: String, extras: [String] = []) -> NavEntry {
        NavEntry(id: id, title: id, subtitle: "", status: "Building", needsYou: 0, isFinished: false, repo: repo, extraRepos: extras)
    }

    private func commission(_ id: String, _ repo: String, extras: [String] = []) throws -> WorkItem {
        try XCTUnwrap(WorkItem(["id": id, "repo": repo, "extra_repos": extras.map { ["repo": $0] as JSON }]))
    }

    func testNamesKeepMainFirstWithoutEmptyOrRepeats() {
        XCTAssertEqual(ProjectNames.names(main: "app", extras: ["mobile", "app", ""]), ["app", "mobile"])
        XCTAssertEqual(ProjectNames.names(main: "", extras: []), [])
    }

    func testEntryCarriesEveryProjectMainFirst() {
        XCTAssertEqual(entry("a", "app", extras: ["mobile"]).repos, ["app", "mobile"])
        XCTAssertEqual(entry("b", "app").repos, ["app"])
        XCTAssertEqual(entry("c", "").repos, [])
    }

    func testListedRequestItemKeepsEveryProject() throws {
        let item = RequestList.item(work: try commission("w", "app", extras: ["mobile"]))
        XCTAssertEqual(NavEntry(request: item, projectTitle: "").repos, ["app", "mobile"])
    }

    func testProjectCountsTwoProjectItemUnderEach() {
        let counts = NavList.projects([entry("a", "app", extras: ["mobile"]), entry("b", "mobile"), entry("c", "app")])
        XCTAssertEqual(counts.map(\.repo), ["app", "mobile"])
        XCTAssertEqual(counts.map(\.count), [2, 2])
    }

    func testGroupByProjectPutsTwoProjectItemInOneGroupOfItsOwn() {
        let layout = NavList.layout(active: [entry("a", "app", extras: ["mobile"]), entry("b", "app"), entry("c", "app", extras: ["mobile"])],
                                    grouping: .project, repoTitle: { self.titles[$0] ?? $0 })
        XCTAssertEqual(layout.groups.map(\.title), ["Mac app + iPhone app", "Mac app"])
        XCTAssertEqual(layout.groups[0].entries.map(\.id), ["a", "c"])
        XCTAssertNotEqual(layout.groups[0].id, layout.groups[1].id)
        XCTAssertEqual(layout.groups.flatMap(\.entries).count, 3, "every entry is in exactly one group")
    }

    func testSortByProjectUsesJoinedTitle() {
        let sorted = NavList.sorted([entry("a-two", "app", extras: ["mobile"]), entry("solo", "mobile"), entry("b-one", "app")],
                                    by: .project, repoTitle: { self.titles[$0] ?? $0 })
        XCTAssertEqual(sorted.map(\.id), ["solo", "b-one", "a-two"], "iPhone app, Mac app, Mac app + iPhone app; the name only breaks ties")
    }

    func testRequestSearchFindsExtraProjectByNameAndTitle() throws {
        let item = RequestList.item(work: try commission("w", "app", extras: ["mobile"]))
        let joined = ProjectNames.joined(item.projects, titles: titles)
        XCTAssertTrue(RequestList.matches(item, project: "", query: "mobile", projectTitle: joined))
        XCTAssertTrue(RequestList.matches(item, project: "", query: "iphone", projectTitle: joined))
        XCTAssertFalse(RequestList.matches(item, project: "", query: "iphone"), "the title is only known to the caller")
        XCTAssertFalse(RequestList.matches(item, project: "", query: "web", projectTitle: joined))
    }

    func testRequestProjectFilterMatchesExtraProject() throws {
        let item = RequestList.item(work: try commission("w", "app", extras: ["mobile"]))
        XCTAssertTrue(RequestList.matches(item, project: "mobile", query: ""))
        XCTAssertTrue(RequestList.matches(item, project: "app", query: ""))
        XCTAssertFalse(RequestList.matches(item, project: "web", query: ""))
    }

    func testSummaryCountsCommissionInEachProjectButSpendOnlyInMain() throws {
        let both = try commission("w", "app", extras: ["mobile"])
        let list = Projects.summarize(repos: [("app", "/r/app"), ("mobile", "/r/mobile")], works: [both], spend: ["w": 4])
        XCTAssertEqual(list.map(\.active), [1, 1])
        XCTAssertEqual(list.map(\.spendUSD), [4, 0])
        XCTAssertEqual(list.map(\.requestIDs), [["w"], ["w"]])
        let unlisted = Projects.summarize(repos: [], works: [both], spend: [:])
        XCTAssertEqual(unlisted.map(\.name), ["app", "mobile"], "an extra project no longer in the list is still named")
    }

    func testWorkItemReposListMainThenExtras() throws {
        XCTAssertEqual(try commission("a", "app").repos, ["app"])
        XCTAssertEqual(try commission("b", "app", extras: ["mobile"]).repos, ["app", "mobile"])
        XCTAssertEqual(try commission("c", "app", extras: ["", "mobile"]).repos, ["app", "mobile"], "an empty extra name is dropped")
    }
}
