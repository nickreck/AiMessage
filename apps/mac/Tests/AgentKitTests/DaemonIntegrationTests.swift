import Foundation
import XCTest
@testable import AgentKit

/// Exercises every daemon call the Mac app makes, through AgentKit's DaemonClient, against a real daemon.
final class DaemonIntegrationTests: XCTestCase {
    var d: DaemonFixture!

    override func setUpWithError() throws {
        d = try DaemonFixture.get()
    }

    func expectHTTP(_ status: Int, _ work: () async throws -> Any, file: StaticString = #filePath, line: UInt = #line) async {
        do {
            _ = try await work()
            XCTFail("expected HTTP \(status)", file: file, line: line)
        } catch let e as DaemonError {
            XCTAssertEqual(e.status, status, "\(e)", file: file, line: line)
        } catch {
            XCTFail("\(error)", file: file, line: line)
        }
    }

    // MARK: Settings

    func testHealthAndSettingsGet() async throws {
        _ = try await d.client.get("/v1/health")
        let s = try await d.json("GET", "/v1/settings")
        // keymap holds only the user's overrides: empty on a fresh install. key_style picks the preset under it.
        XCTAssertNotNil(s["keymap"])
        XCTAssertTrue(["", "vim"].contains(s.str("key_style")), s.str("key_style"))
        XCTAssertEqual(KeyPresets.effective(style: s.str("key_style"), overrides: parseKeymap(s["keymap"])), KeyPresets.vim)
        XCTAssertFalse(s.list("schemes").isEmpty)
        XCTAssertFalse(s.str("active_scheme").isEmpty)
        // notify is a plain bool the app reads as "default on when absent".
        XCTAssertNotNil(s["notify"])
    }

    func testBuiltinSchemesPresentAndReadable() async throws {
        let r = try await d.json("GET", "/v1/schemes")
        let list = r.list("schemes")
        let builtins = list.filter { $0.bool("builtin") }
        XCTAssertEqual(Array(builtins.map { $0.str("name") }.prefix(6)), ["system", "day", "night", "auburn", "falcons", "nordic"])
        for s in builtins where s.str("name") != "system" {
            let name = s.str("name")
            XCTAssertGreaterThanOrEqual(Palette.contrast(s.str("foreground"), s.str("background")), 7, name)
            let label = Palette.labelHex(onAccent: s.str("accent"), background: s.str("background"))
            XCTAssertGreaterThanOrEqual(Palette.contrast(label, s.str("accent")), 4.5, name)
        }
        // Built-in names are protected.
        await expectHTTP(400) { try await d.json("POST", "/v1/schemes", ["name": "nordic", "background": "#000000"]) }
    }

    func testSettingsDottedBudgetKeysAndClear() async throws {
        var s = try await d.json("POST", "/v1/settings", ["key": "monthly_budget.claude", "value": settingText(125.5)])
        XCTAssertEqual(s.numbers("monthly_budget")["claude"]?.doubleValue, 125.5)
        s = try await d.json("POST", "/v1/settings", ["key": "monthly_token_budget.claude", "value": settingText(2_000_000)])
        XCTAssertEqual(s.numbers("monthly_token_budget")["claude"]?.int64Value, 2_000_000)
        // The budget bar reads spend_budget and token_budget from /v1/budget.
        let b = try await d.json("GET", "/v1/budget")
        let claude = b.list("tools").first { $0.str("tool") == "claude" }
        XCTAssertEqual(claude?.double("spend_budget"), 125.5)
        // Clearing sends an empty value; the key should disappear.
        s = try await d.json("POST", "/v1/settings", ["key": "monthly_budget.claude", "value": ""])
        let still = s.numbers("monthly_budget")["claude"]
        let stillTokens: NSNumber?
        do {
            let t = try await d.json("POST", "/v1/settings", ["key": "monthly_token_budget.claude", "value": ""])
            stillTokens = t.numbers("monthly_token_budget")["claude"]
        }
        XCTAssertNil(still)
        XCTAssertNil(stillTokens)
        await expectHTTP(400) { try await d.json("POST", "/v1/settings", ["key": "no_such_setting", "value": "1"]) }
    }

    func testSettingsScalarsRoundTrip() async throws {
        var s = try await d.json("POST", "/v1/settings", ["key": "notify", "value": settingText(false)])
        XCTAssertFalse(s.bool("notify"))
        s = try await d.json("POST", "/v1/settings", ["key": "notify", "value": settingText(true)])
        XCTAssertTrue(s.bool("notify"))
        s = try await d.json("POST", "/v1/settings", ["key": "timesheet_idle_min", "value": settingText(9)])
        XCTAssertEqual(s.int("timesheet_idle_min"), 9)
        s = try await d.json("POST", "/v1/settings", ["key": "issue_repo", "value": "owner/name"])
        XCTAssertEqual(s.str("issue_repo"), "owner/name")
        s = try await d.json("POST", "/v1/settings", ["key": "worktree_copy", "value": settingText([".env", "*.local"])])
        XCTAssertEqual(s.strings("worktree_copy"), [".env", "*.local"])
        s = try await d.json("POST", "/v1/settings", ["key": "claude_args", "value": settingText(["--flag", "x"])])
        XCTAssertEqual(s.strings("claude_args"), ["--flag", "x"])
        s = try await d.json("POST", "/v1/settings", ["key": "claude_fallback", "value": "sonnet"])
        XCTAssertEqual(s.str("claude_fallback"), "sonnet")
        s = try await d.json("POST", "/v1/settings", ["key": "memory_enabled", "value": settingText(true)])
        XCTAssertTrue(s.bool("memory_enabled"))
    }

    func testKeymapRoundTrip() async throws {
        let daemon: DaemonFixture = d
        addTeardownBlock { _ = try? await daemon.json("POST", "/v1/settings", ["key": "keymap", "value": settingText([String: [String]]())]) }
        let custom: [String: [String]] = ["new": ["x", "cmd+n"], "ship": ["P"]]
        let s = try await d.json("POST", "/v1/settings", ["key": "keymap", "value": settingText(custom)])
        let parsed = parseKeymap(s["keymap"])
        XCTAssertEqual(parsed["new"], ["x", "cmd+n"])
        XCTAssertEqual(parsed["ship"], ["P"])
        XCTAssertNil(parsed["open"], "the daemon stores overrides only, never the preset")
        // Reading back through GET gives the same overrides.
        let again = try await d.json("GET", "/v1/settings")
        XCTAssertEqual(parseKeymap(again["keymap"]), custom)
        // The app's keymap in force is the preset with the overrides over it.
        let effective = KeyPresets.effective(style: again.str("key_style"), overrides: parseKeymap(again["keymap"]))
        XCTAssertEqual(effective["new"], ["x", "cmd+n"])
        XCTAssertEqual(effective["open"], ["enter", "l"], "actions the user did not change keep the preset's keys")

        // Setting an action back to the preset's keys drops the override, as the Keys pane's Reset does.
        let reset = try await d.json("POST", "/v1/settings", ["key": "keymap.ship", "value": settingText(KeyPresets.vim["ship"] ?? [])])
        XCTAssertNil(parseKeymap(reset["keymap"])["ship"])
        XCTAssertEqual(parseKeymap(reset["keymap"])["new"], ["x", "cmd+n"])
        // Removing an override (an empty value) does the same.
        let removed = try await d.json("POST", "/v1/settings", ["key": "keymap.new", "value": ""])
        XCTAssertTrue(parseKeymap(removed["keymap"]).isEmpty)
        // Reset all clears every override.
        _ = try await d.json("POST", "/v1/settings", ["key": "keymap", "value": settingText(custom)])
        let cleared = try await d.json("POST", "/v1/settings", ["key": "keymap", "value": settingText([String: [String]]())])
        XCTAssertTrue(parseKeymap(cleared["keymap"]).isEmpty)
    }

    func testAudienceAndKeyStyleSettings() async throws {
        let daemon: DaemonFixture = d
        addTeardownBlock {
            _ = try? await daemon.json("POST", "/v1/settings", ["key": "key_style", "value": ""])
            _ = try? await daemon.json("POST", "/v1/settings", ["key": "audience", "value": ""])
        }
        var s = try await d.json("POST", "/v1/settings", ["key": "audience", "value": "domain_expert"])
        XCTAssertEqual(UserAudience(setting: s.str("audience")), .domainExpert)
        s = try await d.json("POST", "/v1/settings", ["key": "key_style", "value": "classic"])
        XCTAssertEqual(KeyPresets.style(s.str("key_style")), "classic")
        XCTAssertEqual(KeyPresets.effective(style: s.str("key_style"), overrides: parseKeymap(s["keymap"])), KeyPresets.classic)
        s = try await d.json("POST", "/v1/settings", ["key": "audience", "value": "engineer"])
        XCTAssertEqual(UserAudience(setting: s.str("audience")), .engineer)
    }

    // MARK: Models, repos

    func testModelsAndDefault() async throws {
        let m = try await d.json("GET", "/v1/models")
        XCTAssertNotNil(m["models"] as? [Any])
        for row in m.list("models") {
            XCTAssertFalse(row.str("id").isEmpty)
            XCTAssertFalse(row.str("tool").isEmpty)
        }
        let r = try await d.json("POST", "/v1/models/refresh", [:])
        XCTAssertNotNil(r["models"] as? [Any])
        if let first = m.list("models").first {
            let s = try await d.json("POST", "/v1/models/default", ["model": first.str("id")])
            XCTAssertEqual(s.str("model"), first.str("id"))
        }
    }

    func testReposAddActiveRemove() async throws {
        let repo = d.work + "/proj"
        try FileManager.default.createDirectory(atPath: repo, withIntermediateDirectories: true)
        try d.git(["init", "-q", "-b", "main"], in: repo)
        try "hi".write(toFile: repo + "/a.txt", atomically: true, encoding: .utf8)
        try d.git(["add", "."], in: repo)
        try d.git(["commit", "-q", "-m", "init"], in: repo)

        _ = try await d.json("POST", "/v1/repos", ["path": repo])
        let r = try await d.json("GET", "/v1/repos")
        let names = r.list("repos").map { $0.str("name") }
        XCTAssertTrue(names.contains("proj"), "\(names)")
        let br = try await d.json("GET", "/v1/repos/proj/branches")
        XCTAssertNotNil(br["branches"])
        _ = try await d.json("POST", "/v1/repos/active", ["name": "proj"])
        let s = try await d.json("GET", "/v1/settings")
        XCTAssertEqual(s.str("active_repo"), "proj")
        await expectHTTP(400) { try await d.json("POST", "/v1/repos/active", ["name": "ghost"]) }
        _ = try await d.json("POST", "/v1/repos/active", ["name": ""])
        _ = try await d.client.delete("/v1/repos/proj")
        let after = try await d.json("GET", "/v1/repos").list("repos").map { $0.str("name") }
        XCTAssertFalse(after.contains("proj"))
    }

    // MARK: Work

    func testWorkPolicyCreateDetailEntriesAndClose() async throws {
        let policy = try await d.json("GET", "/v1/work/policy")
        let set = WorkPolicySet(policy)
        XCTAssertEqual(set.presets.map(\.level), Array(1...9))
        XCTAssertEqual(set.name(5), "Balanced")
        XCTAssertEqual(set.defaultLevel, 5)
        XCTAssertTrue(set.presets.allSatisfy { $0.gates.count == 6 }, "every preset carries its six gates")
        XCTAssertTrue(set.presets.allSatisfy { $0.groups.count == 3 })
        XCTAssertFalse(set.groups(9)[2].items.isEmpty, "Strict asks about something")

        let repo = d.work + "/workproj"
        try FileManager.default.createDirectory(atPath: repo, withIntermediateDirectories: true)
        try d.git(["init", "-q", "-b", "main"], in: repo)
        try "hi".write(toFile: repo + "/a.txt", atomically: true, encoding: .utf8)
        try d.git(["add", "."], in: repo)
        try d.git(["commit", "-q", "-m", "init"], in: repo)
        _ = try await d.json("POST", "/v1/repos", ["path": repo])

        let made = try await d.json("POST", "/v1/work", ["repo": "workproj", "objective": "Make the thing faster", "autonomy": 7,
                                                          "title": "Faster thing"])
        let created = try XCTUnwrap(WorkDetail(made), "\(made)")
        let id = created.work.id
        XCTAssertFalse(id.isEmpty)
        XCTAssertEqual(created.work.title, "Faster thing")
        XCTAssertEqual(created.level, 7)
        XCTAssertEqual(created.work.phase, "planning")

        let detailJSON = try await d.json("GET", "/v1/work/\(id)")
        let detail = try XCTUnwrap(WorkDetail(detailJSON))
        XCTAssertEqual(detail.work.id, id)
        XCTAssertEqual(detail.policyName, "Close")
        XCTAssertEqual(detail.work.objective, "Make the thing faster")

        let list = try await d.json("GET", "/v1/work").list("work").compactMap(WorkItem.init)
        XCTAssertTrue(list.contains { $0.id == id })

        // The ledger starts with the kickoff; reading it again from the cursor adds nothing.
        var feed = WorkFeed()
        feed.merge(page: try await d.json("GET", "/v1/work/\(id)/entries?after=0&limit=200"))
        XCTAssertFalse(feed.entries.isEmpty)
        XCTAssertEqual(feed.entries.first?.kind, "directive")
        let before = feed.entries.count
        feed.merge(page: try await d.json("GET", feed.path(work: id)))
        XCTAssertEqual(feed.entries.count, before)

        let plans = try await d.json("GET", "/v1/work/\(id)/plans")
        XCTAssertNotNil(plans["plans"] as? [Any])

        // Changing the slider re-resolves the policy and writes a ledger entry.
        let changedJSON = try await d.json("POST", "/v1/work/\(id)/autonomy", ["level": 1])
        let changed = try XCTUnwrap(WorkDetail(changedJSON))
        XCTAssertEqual(changed.level, 1)
        XCTAssertEqual(changed.policyName, "Free rein")
        feed.merge(page: try await d.json("GET", feed.path(work: id)))
        XCTAssertTrue(feed.entries.contains { $0.kind == "autonomy_changed" })

        await expectHTTP(404) { try await d.json("GET", "/v1/work/nope") }
        // A to-do planned as this work item shows the link, and closing the work finishes it.
        let todo = try await d.json("POST", "/v1/todos", ["title": "plan the faster thing"])
        let todoID = todo.str("id")
        let linked = try await d.json("POST", "/v1/todos/\(todoID)", ["work_id": id])
        XCTAssertEqual(linked.str("work_id"), id)
        var viewed = try await d.json("GET", "/v1/todos").list("todos").first { $0.str("id") == todoID }
        XCTAssertEqual(viewed?.obj("work_link").str("work_id"), id)
        XCTAssertEqual(viewed?.bool("done"), false)
        await expectHTTP(400) { try await d.json("POST", "/v1/todos/\(todoID)", ["work_id": "nope"]) }
        _ = try await d.json("POST", "/v1/work/\(id)/close", [:])
        let after = try await d.json("GET", "/v1/work").list("work").compactMap(WorkItem.init)
        viewed = try await d.json("GET", "/v1/todos").list("todos").first { $0.str("id") == todoID }
        XCTAssertEqual(viewed?.bool("done"), true, "closing the work finishes its to-do")
        XCTAssertFalse(after.contains { $0.id == id }, "a closed item leaves the open list")
        await expectHTTP(409) { try await d.json("POST", "/v1/work/\(id)/autonomy", ["level": 2]) }
    }

    /// The New request composer's payload creates a request the shell can list, group and read back; a closed one
    /// is only in the list with all=1.
    func testNewRequestPayloadCreatesAndListsRequest() async throws {
        let repo = d.work + "/requestproj"
        try FileManager.default.createDirectory(atPath: repo, withIntermediateDirectories: true)
        try d.git(["init", "-q", "-b", "main"], in: repo)
        try "hi".write(toFile: repo + "/a.txt", atomically: true, encoding: .utf8)
        try d.git(["add", "."], in: repo)
        try d.git(["commit", "-q", "-m", "init"], in: repo)
        _ = try await d.json("POST", "/v1/repos", ["path": repo])

        var draft = RequestDraft()
        draft.objective = "Add a dark mode switch to the settings page"
        draft.projects = ["requestproj"]
        draft.level = 2
        draft.budgetText = "7.50"
        XCTAssertTrue(draft.canStart)
        let made = try await d.json("POST", "/v1/work", WorkCreateBody.make(repo: draft.project, objective: draft.objective, autonomy: draft.level, costCapUSD: draft.budgetUSD))
        let created = try XCTUnwrap(WorkDetail(made), "\(made)")
        let id = created.work.id
        XCTAssertEqual(created.work.repo, "requestproj")
        XCTAssertEqual(created.work.objective, "Add a dark mode switch to the settings page")
        XCTAssertEqual(created.level, 2)
        XCTAssertEqual(created.capUSD ?? 0, 7.5, accuracy: 0.001, "the budget field is the request's budget")

        let list = try await d.json("GET", "/v1/work?all=1").list("work").compactMap(WorkItem.init)
        let item = try XCTUnwrap(list.first { $0.id == id })
        XCTAssertEqual(RequestGrouping.kind(of: item), .inProgress)
        let summary = RequestSummaries.make(work: item, detail: created)
        XCTAssertEqual(summary.stage, "Planning")
        XCTAssertEqual(summary.project, "requestproj")
        XCTAssertEqual(summary.budgetUSD ?? 0, 7.5, accuracy: 0.001)

        _ = try await d.json("POST", "/v1/work/\(id)/close", [:])
        let open = try await d.json("GET", "/v1/work").list("work").compactMap(WorkItem.init)
        XCTAssertFalse(open.contains { $0.id == id })
        let all = try await d.json("GET", "/v1/work?all=1").list("work").compactMap(WorkItem.init)
        let closed = try XCTUnwrap(all.first { $0.id == id })
        XCTAssertTrue(closed.isReadOnly)
        XCTAssertEqual(RequestGrouping.kind(of: closed), .cancelled)
    }

    // MARK: Sessions

    func testPreflightCreateRenameHistoryReopenForget() async throws {
        let req: JSON = ["repo": "", "model": "opus", "tool": "claude", "name": "alpha", "prompt": "say hi",
                         "new_branch": true, "no_repo": true, "confirm_budget": false]
        let pre = try await d.json("POST", "/v1/sessions/preflight", req)
        XCTAssertTrue(pre.strings("conflicts").isEmpty, "\(pre)")
        let row = try await d.json("POST", "/v1/sessions", req)
        let id = row.str("id")
        XCTAssertFalse(id.isEmpty)
        XCTAssertEqual(row.str("name"), "alpha")
        XCTAssertEqual(row.str("tool"), "claude")

        let list = try await d.json("GET", "/v1/sessions").list("sessions")
        XCTAssertTrue(list.contains { $0.str("id") == id })

        _ = try await d.json("POST", "/v1/sessions/\(id)/rename", ["name": "beta"])
        let one = try await d.json("GET", "/v1/sessions/\(id)")
        XCTAssertEqual(one.str("name"), "beta")

        // The app tells the daemon which session is on screen.
        let v = try await d.json("POST", "/v1/viewing", ["ids": [id]])
        XCTAssertTrue(v.bool("ok"))
        _ = try await d.json("POST", "/v1/viewing", ["ids": [String]()])

        _ = try await d.json("POST", "/v1/sessions/\(id)/close", [:])
        let open = try await d.json("GET", "/v1/sessions").list("sessions")
        XCTAssertFalse(open.contains { $0.str("id") == id })

        let hist = try await d.json("GET", "/v1/history").list("sessions")
        let h = hist.first { $0.str("id") == id }
        XCTAssertNotNil(h, "closed sessions appear in history")
        XCTAssertEqual(h?.str("name"), "beta")

        // Reopen either works or explains itself; it must not be a 404 for a known history row.
        do {
            let reopened = try await d.json("POST", "/v1/history/\(id)/reopen", [:])
            XCTAssertEqual(reopened.str("id"), id)
            _ = try await d.json("POST", "/v1/sessions/\(id)/close", [:])
        } catch let e as DaemonError {
            XCTAssertEqual(e.status, 400, "\(e)")
            XCTAssertFalse(e.description.isEmpty)
        }

        // Forget removes it from history; both the POST and DELETE forms exist.
        _ = try await d.json("POST", "/v1/history/\(id)/forget", [:])
        let gone = try await d.json("GET", "/v1/history").list("sessions")
        XCTAssertFalse(gone.contains { $0.str("id") == id })
    }

    func testSessionActionsOnUnknownIDFail() async throws {
        await expectHTTP(404) { try await d.json("GET", "/v1/sessions/nope") }
        // remove is idempotent (200); the rest must refuse an unknown id.
        _ = try await d.json("POST", "/v1/sessions/nope/remove", [:])
        for path in ["rename", "close", "retry"] {
            do {
                _ = try await d.json("POST", "/v1/sessions/nope/\(path)", ["name": "x"])
                XCTFail("\(path) on an unknown session should fail")
            } catch let e as DaemonError {
                XCTAssertTrue((400...404).contains(e.status), "\(path): \(e)")
            }
        }
    }

    func testTerminals() async throws {
        let t = try await d.json("POST", "/v1/terminals", ["kind": "shell", "dir": d.work, "argv": ["/bin/sh", "-c", "echo hi; sleep 5"]])
        XCTAssertFalse(t.str("id").isEmpty)
        XCTAssertEqual(t.str("kind"), "shell")
        await expectHTTP(400) { try await d.json("POST", "/v1/terminals", ["kind": "shell", "argv": ["/no/such/binary"]]) }
        await expectHTTP(404) { try await d.json("POST", "/v1/terminals", ["kind": "editor", "session": "nope"]) }
    }

    // MARK: Todos

    func testTodosCRUD() async throws {
        let made = try await d.json("POST", "/v1/todos", ["title": "write tests", "repo": ""])
        _ = made
        var list = try await d.json("GET", "/v1/todos").list("todos")
        guard let todo = list.first(where: { $0.str("title") == "write tests" }) else { return XCTFail("todo not listed: \(list)") }
        let id = todo.str("id")
        XCTAssertFalse(id.isEmpty)
        XCTAssertFalse(todo.bool("done"))

        // The sheet toggles done by re-posting the whole row.
        var next = todo
        next["done"] = true
        _ = try await d.json("POST", "/v1/todos", next)
        list = try await d.json("GET", "/v1/todos").list("todos")
        XCTAssertTrue(list.first { $0.str("id") == id }?.bool("done") ?? false)

        // Field-level change.
        _ = try await d.json("POST", "/v1/todos/\(id)", ["title": "renamed", "done": false])
        list = try await d.json("GET", "/v1/todos").list("todos")
        XCTAssertEqual(list.first { $0.str("id") == id }?.str("title"), "renamed")

        // Repo scoping through the query string the sheet builds.
        _ = try await d.json("POST", "/v1/todos", ["title": "scoped", "repo": "some repo"])
        let scoped = try await d.json("GET", "/v1/todos?repo=" + ("some repo".addingPercentEncoding(withAllowedCharacters: .urlQueryAllowed)!)).list("todos")
        XCTAssertTrue(scoped.allSatisfy { $0.str("repo") == "some repo" }, "\(scoped)")
        XCTAssertFalse(scoped.isEmpty)

        _ = try await d.client.delete("/v1/todos/\(id)")
        list = try await d.json("GET", "/v1/todos").list("todos")
        XCTAssertFalse(list.contains { $0.str("id") == id })
    }

    // MARK: Schemes

    func testSchemesListCheckSaveUseDelete() async throws {
        let s = try await d.json("GET", "/v1/schemes")
        XCTAssertFalse(s.list("schemes").isEmpty)
        let first = s.list("schemes")[0]
        XCTAssertFalse(first.str("name").isEmpty)

        let used = try await d.json("POST", "/v1/schemes/use", ["name": first.str("name")])
        XCTAssertEqual(used.str("active"), first.str("name"))
        await expectHTTP(400) { try await d.json("POST", "/v1/schemes/use", ["name": "no-such-scheme"]) }

        var draft = first
        draft["name"] = "itest"
        draft["builtin"] = false
        let check = try await d.json("POST", "/v1/schemes/check", draft)
        // The Settings pane reads these two keys.
        XCTAssertNotNil(check.double("ratio"), "\(check)")
        XCTAssertNotNil(check["pass"] as? NSNumber, "\(check)")
        _ = try await d.json("POST", "/v1/schemes", draft)
        let after = try await d.json("GET", "/v1/schemes").list("schemes").map { $0.str("name") }
        XCTAssertTrue(after.contains("itest"))
        _ = try await d.client.delete("/v1/schemes/itest")
        let end = try await d.json("GET", "/v1/schemes").list("schemes").map { $0.str("name") }
        XCTAssertFalse(end.contains("itest"))
        // /v1/schemes/describe runs a real agent for up to a minute, so it is not exercised here.
    }

    // MARK: Memory

    func testMemoryStatusIngestSearch() async throws {
        let status = try await d.json("GET", "/v1/memory/status")
        XCTAssertFalse(status.isEmpty)
        let detail = status.obj("embedder_detail")
        XCTAssertFalse(detail.str("active").isEmpty, "\(status)")
        XCTAssertFalse(detail.str("stage").isEmpty, "\(status)")
        XCTAssertNotNil(detail["semantic"] as? Bool, "\(status)")
        XCTAssertNotNil(detail.obj("vectors").int("needs_reembed"), "\(status)")
        XCTAssertFalse(status.str("embedder").isEmpty, "\(status)")
        let note = d.work + "/note.md"
        try "# Release process\nWe cut releases from main using the cask workflow.\n".write(toFile: note, atomically: true, encoding: .utf8)
        let out = try await d.json("POST", "/v1/memory/ingest", ["path": note])
        XCTAssertFalse(out.isEmpty)
        let hits = try await d.json("POST", "/v1/memory/search", ["query": "release cask workflow"])
        XCTAssertNotNil(hits["hits"] as? [Any], "\(hits)")
        let review = try await d.json("GET", "/v1/memory/review")
        XCTAssertNotNil(review["items"] as? [Any] ?? (review["items"] == nil ? [] : nil), "\(review)")
        await expectHTTP(400) { try await d.json("POST", "/v1/memory/ingest", ["path": d.work + "/missing.md"]) }
    }

    // MARK: Analytics

    func testAnalyticsReportAndCSV() async throws {
        for period in ["day", "week", "month"] {
            let r = try await d.json("GET", "/v1/analytics?period=\(period)&page=0")
            XCTAssertFalse(r.isEmpty, period)
        }
        // Trend fields: 24 hours and 7 weekdays when the daemon provides them.
        let week = try await d.json("GET", "/v1/analytics?period=week")
        if let hours = week["hours"] as? [Any] { XCTAssertEqual(hours.count, 24) }
        if let days = week["weekdays"] as? [Any] { XCTAssertEqual(days.count, 7) }
        let prev = try await d.json("GET", "/v1/analytics?period=week&page=1")
        XCTAssertFalse(prev.isEmpty)
        let csv = try await d.client.get("/v1/analytics?period=week&csv=1")
        let text = String(decoding: csv, as: UTF8.self)
        XCTAssertFalse(text.hasPrefix("{"), "csv=1 must return CSV, not JSON")
        await expectHTTP(400) { try await d.json("GET", "/v1/analytics?from=garbage") }
    }

    func testBudgetNeverInventsZeroSpend() async throws {
        let b = try await d.json("GET", "/v1/budget")
        for tool in b.list("tools") {
            let spend = tool.str("spend")
            // Unknown costs must stay "unavailable" (or a real amount), never a fabricated $0.00.
            if (tool.int("total_tokens") ?? 0) == 0 && spend == "$0.00" { XCTFail("fabricated zero spend for \(tool)") }
            XCTAssertEqual(spendText(spend), spend.isEmpty ? "unavailable" : spend)
        }
    }

    // MARK: Issues, doctor, update, tools

    func testIssuesValidationRejectsBeforeCallingGH() async throws {
        // Empty title.
        await expectHTTP(400) { try await d.json("POST", "/v1/issues", ["kind": "bug", "title": "", "body": "x", "images": [String](), "include_env": true]) }
        // Title but no body and no template: the daemon refuses, never reaching gh.
        do {
            _ = try await d.json("POST", "/v1/issues", ["kind": "bug", "title": "t", "body": "", "images": [String](), "include_env": true])
            XCTFail("an empty body without a template must be rejected")
        } catch let e as DaemonError {
            XCTAssertEqual(e.status, 400)
            XCTAssertTrue(e.description.contains("body"), "\(e)")
        }
        // Unknown template.
        await expectHTTP(400) { try await d.json("POST", "/v1/issues", ["title": "t", "body": "", "template": "nope"]) }
    }

    func testDoctor() async throws {
        let r = try await d.json("GET", "/v1/doctor")
        XCTAssertFalse(r.str("report").isEmpty)
    }

    func testUpdateInfoShape() async throws {
        // The update check may be offline; it must answer JSON either way.
        do {
            let u = try await d.json("GET", "/v1/update")
            XCTAssertNotNil(u["version"] ?? u["latest"] ?? u["available"] ?? u["installed"], "\(u)")
        } catch let e as DaemonError {
            XCTAssertTrue(e.status >= 400)
        }
    }

    func testToolsListShapeAndCheck() async throws {
        let t = try await d.json("GET", "/v1/tools")
        let tools = t.list("tools")
        XCTAssertEqual(tools.map { $0.str("name") }, ["claude", "grok"])
        let claude = tools[0]
        XCTAssertFalse(claude.str("path").isEmpty)
        XCTAssertTrue(claude.bool("authenticated"))
        XCTAssertNotNil(t["enabled"] as? [Any])
        // Added fields (older daemons lack them; the app tolerates their absence).
        if claude["found"] != nil {
            XCTAssertTrue(claude.bool("found"))
            XCTAssertEqual(claude.str("version"), "claude 9.9.9")
            XCTAssertFalse(claude.str("install_hint").isEmpty)
        }
        let c = try await d.json("POST", "/v1/tools/check", ["tool": "claude"])
        XCTAssertTrue(c.bool("authenticated"))
        await expectHTTP(400) { try await d.json("POST", "/v1/tools/check", ["tool": "nope"]) }
        // Settings pane edits.
        _ = try await d.json("POST", "/v1/tools/claude/set", ["field": "args", "value": "--verbose"])
        let s = try await d.json("GET", "/v1/settings")
        XCTAssertEqual(s.strings("claude_args"), ["--verbose"])
        _ = try await d.json("POST", "/v1/tools/claude/set", ["field": "args", "value": ""])
    }

    func testWorktreesList() async throws {
        let w = try await d.json("GET", "/v1/worktrees")
        XCTAssertNotNil(w["worktrees"] as? [Any] ?? (w["worktrees"] == nil ? [] : nil), "\(w)")
    }

    func testEventsStreamSaysHello() async throws {
        let stream = d.client.events()
        let first = await withTaskGroup(of: Data?.self) { group -> Data? in
            group.addTask { for await data in stream { return data }; return nil }
            group.addTask { try? await Task.sleep(for: .seconds(5)); return nil }
            let r = await group.next() ?? nil
            group.cancelAll()
            return r
        }
        let data = try XCTUnwrap(first, "no event within 5s")
        let ev = try XCTUnwrap(try JSONSerialization.jsonObject(with: data) as? JSON)
        XCTAssertFalse(ev.str("type").isEmpty)
    }
}
