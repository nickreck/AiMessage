import Foundation
import XCTest
@testable import AgentKit

final class ShellTests: XCTestCase {
    private func ent(_ id: Int, _ kind: String, resolved: String = "", data: JSON = [:], title: String = "", body: String = "", from: String = "manager") -> WorkEntry {
        WorkEntry(["id": id, "kind": kind, "at": "2026-12-17T10:00:00Z", "resolved_at": resolved, "data": data,
                   "title": title, "body": body, "from_role": from] as JSON)!
    }

    private func work(_ id: String, phase: String = "planning", needs: Int = 0, repo: String = "app", updated: String = "2026-12-17T10:00:00Z",
                      extra: JSON = [:]) -> WorkItem {
        var j: JSON = ["id": id, "title": "Request \(id)", "repo": repo, "phase": phase, "needs_you": needs,
                       "created_at": "2026-12-17T08:00:00Z", "updated_at": updated]
        for (k, v) in extra { j[k] = v }
        return WorkItem(j)!
    }

    private let banned = ["session", "worker", "manager", "worktree", "branch", "ledger", "consult", "worker_idle"]

    private func assertPlain(_ text: String, _ context: String, file: StaticString = #filePath, line: UInt = #line) {
        for word in banned {
            XCTAssertFalse(text.lowercased().contains(word), "\(context): \"\(text)\" says \(word)", file: file, line: line)
        }
    }

    // MARK: Autonomy examples

    func testEveryLevelHasAPlainSummary() {
        var seen = Set<String>()
        for level in WorkPolicySet.minLevel...WorkPolicySet.maxLevel {
            let text = AutonomyExamples.summary(level)
            XCTAssertFalse(text.isEmpty, "level \(level)")
            XCTAssertTrue(seen.insert(text).inserted, "level \(level) repeats another summary")
            assertPlain(text, "summary \(level)")
        }
    }

    func testEveryClassAndDispositionHasAPlainLine() {
        for cls in AutonomyExamples.classes {
            for d in [WorkGate.Disposition.decide, .inform, .ask] {
                let lines = AutonomyExamples.lines([cls: WorkGate(d)])
                XCTAssertEqual(lines.count, 1, "\(cls) \(d)")
                assertPlain(lines.first?.text ?? "", "\(cls) \(d)")
            }
        }
        XCTAssertTrue(AutonomyExamples.lines([:]).isEmpty, "before the presets load there is nothing to show")
    }

    func testLinesFollowTheGates() {
        let gates: [String: WorkGate] = ["approach": WorkGate(.decide), "assumption": WorkGate(.inform, ifImportant: .ask),
                                         "handoff": WorkGate(.ask), "plan_revision": WorkGate(.inform),
                                         "scope": WorkGate(.ask), "risky": WorkGate(.decide)]
        let lines = AutonomyExamples.lines(gates)
        XCTAssertEqual(lines.map(\.icon), ["checkmark.circle", "bell", "hand.raised", "bell", "hand.raised", "hand.raised"])
        XCTAssertTrue(lines[0].text.hasSuffix("it picks one and carries on"))
        XCTAssertTrue(lines[1].text.contains("small ones it decides and tells you; important ones it asks you"))
        XCTAssertTrue(lines[2].text.hasSuffix("it waits for your approval"))
        XCTAssertTrue(lines[5].text.hasSuffix("it asks you first"), "risky always asks, whatever the gate says")
    }

    // MARK: Model names

    func testFriendlyModelNames() {
        XCTAssertEqual(ModelNames.friendly("opusplan"), "Opus Plan")
        XCTAssertEqual(ModelNames.friendly("claude-opus-5-5"), "Opus 5.5")
        XCTAssertEqual(ModelNames.friendly("claude-sonnet-4-5-20250929"), "Sonnet 4.5")
        XCTAssertEqual(ModelNames.friendly("claude-haiku-4-5"), "Haiku 4.5")
        XCTAssertEqual(ModelNames.friendly("claude-3-5-sonnet-20241022"), "Sonnet 3.5")
        XCTAssertEqual(ModelNames.friendly("opus"), "Opus")
        XCTAssertEqual(ModelNames.friendly("opus[1m]"), "Opus")
        XCTAssertEqual(ModelNames.friendly("claude-sonnet-latest"), "Sonnet")
        XCTAssertEqual(ModelNames.friendly("grok-4-fast"), "Grok 4 Fast")
        XCTAssertEqual(ModelNames.friendly(""), "the default model")
        XCTAssertEqual(ModelNames.friendly("  "), "the default model")
        XCTAssertEqual(ModelNames.withEffort("claude-opus-5-5", effort: "xhigh"), "Opus 5.5 (extra high effort)")
        XCTAssertEqual(ModelNames.withEffort("sonnet", effort: ""), "Sonnet")
    }

    func testFamilyAndCostHints() {
        XCTAssertEqual(ModelNames.family("claude-opus-5-5"), "opus")
        XCTAssertNil(ModelNames.family("grok-4"))
        XCTAssertTrue(ModelNames.costHint("claude-haiku-4-5").contains("Lowest"))
        XCTAssertTrue(ModelNames.costHint("claude-opus-5-5").contains("Highest"))
        XCTAssertEqual(ModelNames.costHint("mystery"), "")
    }

    func testPlannerChoices() {
        let all: [JSON] = [
            ["id": "grok-4", "tool": "grok"],
            ["id": "claude-opus-5-5", "tool": "claude"],
            ["id": "claude-sonnet-4-5", "tool": "claude", "default": true],
            ["id": "claude-haiku-4-5", "tool": "claude"],
        ]
        XCTAssertEqual(PlannerChoices.models(all).map { $0.str("id") }, ["claude-opus-5-5", "claude-sonnet-4-5", "claude-haiku-4-5"])
        XCTAssertEqual(PlannerChoices.defaultPlanner(all, settings: [:]), "claude-sonnet-4-5")
        XCTAssertEqual(PlannerChoices.defaultPlanner(all, settings: ["work_manager_model": "opus"]), "opus")
        XCTAssertEqual(PlannerChoices.defaultPlanner(all, settings: ["work_manager_model": "opus", "work_planner_model": "sonnet"]), "sonnet")
        XCTAssertEqual(PlannerChoices.defaultPlanner([], settings: [:]), "")
        let withPlan = all + [["id": "opusplan", "tool": "claude"]]
        XCTAssertEqual(PlannerChoices.defaultPlanner(withPlan, settings: ["model": "opusplan"]), "opusplan", "the app's model before the daemon's flag")
        XCTAssertEqual(PlannerChoices.defaultPlanner(all, settings: ["model": "grok-4"]), "claude-sonnet-4-5", "the planner must be a Claude model")
        XCTAssertEqual(PlannerChoices.appModel(withPlan, settings: ["model": "opusplan"]), "opusplan")
        XCTAssertEqual(PlannerChoices.appModel(all, settings: [:]), "claude-sonnet-4-5", "before settings load: Claude's default, not grok's")
        XCTAssertEqual(PlannerChoices.appModel([["id": "grok-4", "tool": "grok", "default": true], ["id": "claude-haiku-4-5", "tool": "claude"]], settings: [:]), "claude-haiku-4-5")
        XCTAssertEqual(PlannerChoices.defaultEffort(settings: ["work_manager_effort": "high"]), "high")
        XCTAssertEqual(PlannerChoices.defaultEffort(settings: ["work_manager_effort": "high", "work_planner_effort": "low"]), "low")
        XCTAssertEqual(PlannerChoices.fastLaneModel(all), "claude-haiku-4-5")
        XCTAssertEqual(PlannerChoices.fastLaneModel(Array(all.prefix(3))), "claude-sonnet-4-5")
        XCTAssertEqual(PlannerChoices.fastLaneModel([["id": "grok-4", "tool": "grok"]]), "")
    }

    // MARK: Activity text

    func testActivityTextCoversEveryKindWithoutDeveloperWords() {
        let entries: [WorkEntry] = [
            ent(1, "directive", title: "Kickoff", from: "system"),
            ent(2, "directive", body: "please hurry", from: "owner"),
            ent(3, "directive", title: "Reminder", from: "system"),
            ent(4, "directive", data: ["mirrored": true], body: "The owner told the worker: add tests", from: "owner"),
            ent(5, "checkpoint", data: ["checkpoint_kind": "finding"]),
            ent(6, "checkpoint", data: ["checkpoint_kind": "hypothesis"]),
            ent(7, "checkpoint", data: ["checkpoint_kind": "risk"]),
            ent(8, "checkpoint", data: ["checkpoint_kind": "alternative"]),
            ent(9, "checkpoint", data: ["checkpoint_kind": "shape"]),
            ent(10, "checkpoint", data: ["checkpoint_kind": "decision"]),
            ent(11, "checkpoint", data: ["completion": true]),
            ent(12, "checkpoint", data: ["checkpoint_kind": "cost_cap"]),
            ent(13, "decision", data: ["disposition": "ask"]),
            ent(14, "decision", data: ["disposition": "inform"]),
            ent(15, "decision", data: ["disposition": "decide"]),
            ent(16, "owner_question", data: ["questions": [["question": "Which way?"]]]),
            ent(17, "owner_question", data: ["kind": "session_closed"]),
            ent(18, "owner_question", data: ["kind": "loop_guard"]),
            ent(19, "owner_answer", data: ["you_decide": true]),
            ent(20, "owner_answer", body: "Option A"),
            ent(21, "plan_revised", data: ["version": 2, "state": "current"]),
            ent(22, "plan_revised", data: ["version": 3, "state": "proposed"]),
            ent(23, "approval_request", data: ["kind": "handoff", "version": 2]),
            ent(24, "approval_request", data: ["kind": "plan_revision", "version": 3]),
            ent(25, "approval_request", data: ["kind": "budget"]),
            ent(26, "approval_request", data: ["kind": "budget", "cost_cap": true]),
            ent(27, "approval", data: ["approved": true, "auto": true, "version": 2]),
            ent(28, "approval", data: ["approved": true, "version": 2]),
            ent(29, "approval", data: ["approved": false, "version": 2, "reason": "too big"]),
            ent(30, "phase", data: ["closed": true]),
            ent(31, "phase", data: ["paused": true]),
            ent(32, "phase", data: ["paused": false]),
            ent(33, "phase", title: "Implementing"),
            ent(34, "autonomy_changed", data: ["name": "Close"]),
            ent(35, "progress", data: ["plan_version": 2, "branch": "agent/x"], title: "Worker started"),
            ent(36, "progress", data: ["handoff_session": "abc"], title: "Started a session from the plan"),
            ent(37, "progress", data: ["milestone": "tests pass", "summary": "ok"]),
            ent(38, "progress", data: ["done": true, "summary": "built", "verification": "ran tests"]),
            ent(39, "progress", data: ["pr_ended": true]),
            ent(40, "progress", data: ["refreshed": true, "sha": "abcdef123"]),
            ent(41, "progress", title: "Manager restarted"),
            ent(42, "progress", title: "Worker restarted"),
            ent(43, "consult", data: ["question": "Which API?", "kind": "plan_gap"]),
            ent(44, "consult_answer", body: "Use v2"),
            ent(45, "worker_idle"),
            ent(46, "stalled", data: ["cause": "loop"]),
            ent(47, "violation"),
            ent(48, "routing", data: ["model": "x"]),
            ent(49, "piece_status"),
        ]
        for e in entries {
            let row = ActivityText.row(e, entries: entries)
            XCTAssertFalse(row.headline.isEmpty, "entry \(e.id) \(e.kind) has no headline")
            assertPlain(row.headline, "entry \(e.id) \(e.kind)")
            assertPlain(row.chip + row.state, "entry \(e.id) chip")
        }
    }

    func testActivityTextSentences() {
        XCTAssertEqual(ActivityText.row(ent(1, "checkpoint", data: ["completion": true], title: "Login fixed")).headline, "Delivered: Login fixed")
        XCTAssertEqual(ActivityText.row(ent(2, "approval", data: ["approved": true, "version": 2])).headline, "You approved the plan (version 2)")
        XCTAssertEqual(ActivityText.row(ent(3, "approval", data: ["approved": false, "version": 2, "reason": "no"])).detail, "no")
        XCTAssertEqual(ActivityText.row(ent(4, "phase", title: "Implementing")).headline, "Now: Building")
        XCTAssertEqual(ActivityText.row(ent(5, "phase", title: "Awaiting approval")).headline, "Now: Waiting for your approval")
        XCTAssertEqual(ActivityText.row(ent(6, "owner_question", data: ["questions": [["question": "Which way?"]]])).headline, "Asked you: Which way?")
        XCTAssertEqual(ActivityText.row(ent(7, "directive", from: "owner")).headline, "You messaged the planner")
        XCTAssertEqual(ActivityText.row(ent(8, "directive", title: "Kickoff", from: "system")).headline, "Request sent to the planner")
        XCTAssertEqual(ActivityText.row(ent(9, "progress", title: "Worker restarted")).headline, "The builder was restarted")
        XCTAssertEqual(ActivityText.row(ent(10, "progress", title: "Manager restarted")).headline, "The planner was restarted")
        XCTAssertEqual(ActivityText.row(ent(11, "mystery_kind")).headline, "Update", "an unknown kind never shows its raw name")
        XCTAssertEqual(ActivityText.row(ent(12, "mystery_kind", title: "Piece 2 routed to Sonnet")).headline, "Piece 2 routed to Sonnet")
        XCTAssertEqual(ActivityText.row(ent(13, "worker_idle")).quiet, true)
    }

    func testConsultStatesAndLastLine() {
        let ask = ent(1, "consult", data: ["question": "Which API?"])
        let reply = WorkEntry(["id": 2, "kind": "consult_answer", "reply_to": 1, "body": "v2", "data": [:]] as JSON)!
        XCTAssertEqual(ActivityText.row(ask, entries: [ask]).state, "Waiting")
        XCTAssertEqual(ActivityText.row(ask, entries: [ask, reply]).state, "Answered")
        XCTAssertTrue(ActivityText.row(ask, entries: [ask, reply]).detail.contains("Planner answered"))
        // The newest entry that is news, skipping quiet bookkeeping.
        let idle = ent(3, "worker_idle")
        let decided = ent(4, "decision", data: ["disposition": "decide"])
        XCTAssertEqual(ActivityText.lastLine([ask, reply, idle, decided]), "The planner answered the builder")
        XCTAssertNil(ActivityText.lastLine([]))
        XCTAssertNil(ActivityText.lastLine([idle]))
    }

    // MARK: Notifications and stage words

    func testNotificationTextsAreBusinessWords() {
        XCTAssertEqual(WorkNeeds.notification(entryKind: "owner_question"), "Needs your decision")
        XCTAssertEqual(WorkNeeds.notification(entryKind: "approval_request"), "Plan ready for your approval")
        XCTAssertEqual(WorkNeeds.notification(entry: ent(1, "checkpoint", data: ["completion": true])), "Delivered")
        XCTAssertEqual(WorkNeeds.notification(entry: ent(2, "approval_request", data: ["kind": "handoff"])), "Plan ready for your approval")
        XCTAssertEqual(WorkNeeds.notification(entry: ent(3, "approval_request", data: ["kind": "budget"])), "Needs your approval to continue")
        XCTAssertEqual(WorkNeeds.notification(entry: ent(4, "approval_request", data: ["kind": "plan_revision"])), "Plan change needs your approval")
        XCTAssertEqual(WorkNeeds.notification(entry: ent(5, "checkpoint", data: ["checkpoint_kind": "cost_cap"])), "Close to your budget")
        for kind in ["owner_question", "approval_request", "stalled", "violation", "checkpoint", "other"] {
            assertPlain(WorkNeeds.notification(entryKind: kind), kind)
        }
    }

    func testStageWordsAreBusinessWords() {
        for p in WorkPhase.allCases { assertPlain(p.label, p.rawValue) }
        XCTAssertEqual(WorkPhase.implementing.label, "Building")
        XCTAssertEqual(WorkPhase.verifying.label, "Reviewing")
        XCTAssertEqual(WorkPhase.done.label, "Delivered")
        XCTAssertEqual(WorkStepper(phase: "implementing", paused: true).caption, "Building · paused")
    }

    // MARK: Navigation

    func testPageSelectionIDs() {
        XCTAssertEqual(SidebarID.page(.home), "p:home")
        XCTAssertEqual(SidebarID.pageOf("p:needs"), .needs)
        XCTAssertNil(SidebarID.pageOf("p:nope"))
        XCTAssertNil(SidebarID.pageOf("w:p:home"))
        XCTAssertNil(SidebarID.pageOf(nil))
        XCTAssertEqual(SidebarID.workID("w:abc"), "abc")
        XCTAssertNil(SidebarID.workID("p:home"))
        XCTAssertTrue(SidebarID.isSession("deadbeef"))
        XCTAssertFalse(SidebarID.isSession("p:home"))
        XCTAssertFalse(SidebarID.isSession("w:1"))
        XCTAssertFalse(SidebarID.isSession(nil))
    }

    func testRequestGrouping() {
        let works = [
            work("a", phase: "implementing", updated: "2026-12-17T09:00:00Z"),
            work("b", phase: "planning", needs: 2, updated: "2026-12-17T08:00:00Z"),
            work("c", phase: "done", extra: ["closed": true]),
            work("d", phase: "cancelled", extra: ["closed": true]),
            work("e", phase: "planning", updated: "2026-12-17T11:00:00Z"),
            work("f", phase: "implementing", needs: 1, extra: ["paused": true]),
        ]
        let groups = RequestGrouping.groups(works: works)
        XCTAssertEqual(groups.map(\.kind), [.waiting, .inProgress, .delivered, .cancelled], "what waits on you comes first")
        XCTAssertEqual(RequestGrouping.groups(works: works, showClosed: false).map(\.kind), [.waiting, .inProgress, .delivered], "the sidebar leaves closed ones to History")
        XCTAssertEqual(groups[1].rows.map(\.id), ["w:e", "w:a"], "newest change first")
        XCTAssertEqual(groups[0].rows.map(\.id).sorted(), ["w:b", "w:f"])
        XCTAssertEqual(groups[2].rows.map(\.id), ["w:c"])
        XCTAssertEqual(groups[3].rows.map(\.id), ["w:d"])
        XCTAssertEqual(RequestGrouping.kind(of: work("x", phase: "done")), .delivered, "a done request is delivered even before it closes")
        XCTAssertEqual(RequestGrouping.kind(of: work("x", phase: "planning", extra: ["closed": true])), .cancelled, "closed before it was delivered is not delivered")
        XCTAssertEqual(RequestGroupKind.cancelled.title, "Closed")
        XCTAssertEqual(groups[0].rows.first { $0.id == "w:b" }?.needsYou, 2)
    }

    func testRequestGroupingSearchAndLimits() {
        let works = (0..<20).map { work("d\($0)", phase: "done", updated: String(format: "2026-12-17T10:%02d:00Z", $0), extra: ["closed": true]) }
        let groups = RequestGrouping.groups(works: works)
        XCTAssertEqual(groups.count, 1)
        XCTAssertEqual(groups[0].rows.count, RequestGrouping.deliveredLimit)
        XCTAssertEqual(groups[0].rows.first?.id, "w:d19", "the newest delivered requests are kept")
        let found = RequestGrouping.groups(works: [work("a"), work("b", repo: "docs")], query: " DOCS ")
        XCTAssertEqual(found.flatMap { $0.rows.map(\.id) }, ["w:b"])
        XCTAssertTrue(RequestGrouping.groups(works: [work("a")], query: "zzz").isEmpty)
    }

    func testFastLaneRequestsGroupByStatus() {
        let fast = [
            FastLaneItem(id: "s1", name: "Typo", project: "app", status: "working", exited: false),
            FastLaneItem(id: "s2", name: "Button", project: "app", status: "approval", exited: false),
            FastLaneItem(id: "s3", name: "Copy", project: "app", status: "waiting", exited: false),
            FastLaneItem(id: "s4", name: "Old", project: "app", status: "working", exited: true),
        ]
        let groups = RequestGrouping.groups(works: [], fast: fast)
        XCTAssertEqual(groups.first { $0.kind == .inProgress }?.rows.map(\.id), ["s1"])
        XCTAssertEqual(groups.first { $0.kind == .waiting }?.rows.map(\.id), ["s2"])
        XCTAssertEqual(Set(groups.first { $0.kind == .delivered }?.rows.map(\.id) ?? []), ["s3", "s4"])
        XCTAssertEqual(groups.first { $0.kind == .inProgress }?.rows.first?.stage, "Building")
        XCTAssertTrue(groups[0].rows[0].isFast)
    }

    func testNavigationOrderAndMovement() {
        let works = [work("a", phase: "implementing"), work("b", needs: 1), work("c", phase: "done", extra: ["closed": true])]
        let groups = RequestGrouping.groups(works: works)
        let ids = ShellNav.order(groups: groups, sessions: ["s1", "s2"], developer: false)
        XCTAssertEqual(ids, ["p:home", "p:needs", "p:projects", "p:history", "w:b", "w:a", "w:c"],
                       "requests in the order the groups list them; sessions only in the developer view")
        let dev = ShellNav.order(groups: groups, sessions: ["s1", "s2"], developer: true)
        XCTAssertEqual(Array(dev.suffix(2)), ["s1", "s2"])
        XCTAssertEqual(ShellNav.move(ids, from: "p:home", by: 1), "p:needs")
        XCTAssertEqual(ShellNav.move(ids, from: "w:c", by: 1), "w:c", "stops at the end")
        XCTAssertEqual(ShellNav.move(ids, from: "p:home", by: -1), "p:home", "stops at the start")
        XCTAssertEqual(ShellNav.move(ids, from: nil, by: 1), "p:home")
        XCTAssertEqual(ShellNav.move(ids, from: nil, by: -1), "w:c")
        XCTAssertEqual(ShellNav.move(ids, from: "gone", by: 1), "p:home")
        XCTAssertEqual(ShellNav.move(ids, from: "p:home", by: 9), "w:c", "half pages clamp")
        XCTAssertNil(ShellNav.move([], from: nil, by: 1))
        XCTAssertEqual(ShellNav.jump(ids, to: 1), "p:home")
        XCTAssertEqual(ShellNav.jump(ids, to: 3), "p:projects")
        XCTAssertEqual(ShellNav.jump(ids, to: 5), "w:b")
        XCTAssertNil(ShellNav.jump(ids, to: 0))
        XCTAssertNil(ShellNav.jump(ids, to: 99))
    }

    func testSidebarCanFoldWaitingIntoInProgress() {
        let works = [work("a", phase: "implementing", updated: "2026-12-17T12:00:00Z"), work("b", needs: 2, updated: "2026-12-17T08:00:00Z"),
                     work("c", phase: "implementing", updated: "2026-12-17T10:00:00Z")]
        let groups = RequestGrouping.groups(works: works, separateWaiting: false)
        XCTAssertEqual(groups.map(\.kind), [.inProgress], "no separate Waiting for you group")
        XCTAssertEqual(groups[0].rows.map(\.id), ["w:b", "w:a", "w:c"], "what needs you leads, then newest first")
        XCTAssertEqual(groups[0].rows[0].needsYou, 2, "the row still carries its badge count")
    }

    func testHistoryListsEveryPastRequestNewestFirst() {
        var works = [work("a", phase: "implementing"), work("b", phase: "done"), work("c", phase: "done", extra: ["closed": true])]
        for i in 0..<20 { works.append(work("old\(i)", phase: "done")) }
        let rows = RequestGrouping.past(works: works)
        XCTAssertEqual(rows.count, 22, "no cut-off, unlike the sidebar's delivered list; live requests left out")
        XCTAssertFalse(rows.contains { $0.id == "w:a" })
        XCTAssertEqual(RequestGrouping.past(works: works, query: "zzz").count, 0)
    }

    func testStartModesUsePlainWords() {
        XCTAssertEqual(StartMode.allCases, [.plan, .quick])
        XCTAssertEqual(StartMode.plan.title, "Plan first")
        XCTAssertEqual(StartMode.quick.title, "Quick fix")
        for mode in StartMode.allCases {
            for text in [mode.title, mode.detail, mode.placeholder, mode.sendHelp] {
                XCTAssertFalse(text.isEmpty)
                assertPlain(text, "mode \(mode)")
                XCTAssertFalse(text.lowercased().contains("fast lane"))
            }
        }
        XCTAssertNotEqual(StartMode.plan.placeholder, StartMode.quick.placeholder)
    }

    func testEmptyHomeStepsAreShortAndPlain() {
        XCTAssertEqual(HomeSteps.all.count, 3)
        for step in HomeSteps.all {
            assertPlain(step.title + " " + step.detail, "home step \(step.title)")
            XCTAssertLessThanOrEqual(step.title.count, 20, "titles stay one short line")
        }
    }

    func testSelectionValidity() {
        let ids = ["p:home", "w:a", "s1"]
        XCTAssertEqual(ShellNav.valid("p:history", among: ids), "p:history", "pages always exist")
        XCTAssertEqual(ShellNav.valid("w:a", among: ids), "w:a")
        XCTAssertNil(ShellNav.valid("w:gone", among: ids))
        XCTAssertNil(ShellNav.valid("s9", among: ids))
        XCTAssertNil(ShellNav.valid(nil, among: ids))
    }

    // MARK: Cards, lanes, projects

    func testRequestSummaryFromDetail() {
        let w = work("a", phase: "implementing", extra: ["manager_model": "claude-opus-5-5"])
        let detail = WorkDetail([
            "work": ["id": "a", "title": "Fix login", "repo": "app", "phase": "implementing", "created_at": "2026-12-17T08:00:00Z", "updated_at": "2026-12-17T10:05:00Z"],
            "policy": ["level": 3], "needs_you": 0,
            "sessions": [["id": "s1", "role": "manager", "model": "claude-opus-5-5"], ["id": "s2", "role": "worker", "pr_url": "https://github.com/o/r/pull/12"]],
            "cost": ["cost": "$1.20", "cost_micros": 1_200_000, "cap_micros": 5_000_000, "cap": "$5.00", "percent": 24],
            "graph": ["pieces": [["status": "done"], ["status": "building"], ["status": "merged"]]],
        ] as JSON)
        let s = RequestSummaries.make(work: w, detail: detail, entries: [ent(1, "owner_answer", body: "yes")])
        XCTAssertEqual(s.title, "Fix login")
        XCTAssertEqual(s.stage, "Building")
        XCTAssertEqual(s.stageIndex, 3)
        XCTAssertEqual(s.spendLine, "$1.20 of $5.00")
        XCTAssertEqual(s.spendFraction ?? 0, 0.24, accuracy: 0.001)
        XCTAssertEqual(s.planner, "Opus 5.5")
        XCTAssertEqual(s.pieces, PieceProgress(done: 2, total: 3))
        XCTAssertEqual(s.pieces?.text, "2 of 3 pieces")
        XCTAssertEqual(s.deliverables.map(\.label), ["Deliverable #12"])
        XCTAssertEqual(s.duration, "2h 5m")
        XCTAssertEqual(s.lastActivity, "You answered")
        assertPlain(s.stage, "stage")
    }

    func testRequestSummaryWithoutDetailIsTolerant() {
        let s = RequestSummaries.make(work: work("a", phase: "planning", needs: 2), fallbackSpend: 0.5)
        XCTAssertEqual(s.spendLine, "$0.50")
        XCTAssertNil(s.pieces, "no pieces line without a plan graph")
        XCTAssertNil(s.spendFraction)
        XCTAssertEqual(s.planner, "the default model")
        XCTAssertEqual(s.needsYou, 2)
        XCTAssertEqual(s.stageIndex, 0)
        let none = RequestSummaries.make(work: work("a"))
        XCTAssertEqual(none.spendLine, "")
        let cancelled = RequestSummaries.make(work: work("a", phase: "cancelled", extra: ["closed": true]))
        XCTAssertTrue(cancelled.cancelled)
        XCTAssertNil(cancelled.stageIndex)
        XCTAssertEqual(cancelled.stage, "Cancelled")
        let delivered = RequestSummaries.make(work: work("a", phase: "done", extra: ["closed": true]))
        XCTAssertEqual(delivered.stage, "Delivered")
        XCTAssertEqual(delivered.stageIndex, 5)
        let paused = RequestSummaries.make(work: work("a", phase: "planning", extra: ["paused": true]))
        XCTAssertEqual(paused.stage, "Planning · paused")
        XCTAssertTrue(paused.paused)
    }

    func testPieceProgressReadsWhatTheDaemonSendsAndNothingElse() {
        XCTAssertEqual(PieceProgress(["pieces_total": 5, "pieces_done": 3]), PieceProgress(done: 3, total: 5))
        XCTAssertEqual(PieceProgress(["pieces_total": 2, "pieces_done": 9]), PieceProgress(done: 2, total: 2))
        XCTAssertEqual(PieceProgress(["graph": ["pieces": [["status": "done"], ["status": "ready"]]]] as JSON), PieceProgress(done: 1, total: 2))
        XCTAssertNil(PieceProgress([:]))
        XCTAssertNil(PieceProgress(["graph": ["pieces": []]] as JSON))
        XCTAssertNil(PieceProgress(["graph": "weird"] as JSON))
        XCTAssertEqual(PieceProgress(done: 0, total: 1).text, "0 of 1 piece")
        XCTAssertNil(work("a").pieces)
        XCTAssertEqual(work("a", extra: ["pieces_total": 4, "pieces_done": 1]).pieces?.text, "1 of 4 pieces")
    }

    func testDeliverablesFromSessionsAndEntries() {
        let links = Deliverables.from(
            sessions: [["pr_url": "https://github.com/o/r/pull/7"], ["pr_url": ""]],
            entries: [
                ent(1, "progress", data: ["prs": ["https://github.com/o/r/pull/7", "https://github.com/o/r/pull/8"]]),
                ent(2, "progress", data: ["prs": [["url": "https://github.com/o/r/pull/9"]]]),
                ent(3, "progress", data: ["pr_url": "https://example.com/mr/1"]),
                ent(4, "checkpoint", data: ["prs": ["https://github.com/o/r/pull/99"]]),
            ])
        XCTAssertEqual(links.map(\.label), ["Deliverable #7", "Deliverable #8", "Deliverable #9", "Deliverable"])
        XCTAssertEqual(links.count, 4, "each link once; only progress entries count")
        XCTAssertTrue(Deliverables.from(sessions: [], entries: []).isEmpty)
    }

    func testHomeLanes() {
        let works = [
            work("a", phase: "implementing", updated: "2026-12-17T09:00:00Z"),
            work("b", needs: 1),
            work("c", phase: "done", updated: "2026-12-17T07:00:00Z", extra: ["closed": true]),
            work("d", phase: "done", updated: "2026-12-17T12:00:00Z", extra: ["closed": true]),
            work("e", phase: "cancelled", extra: ["closed": true]),
        ]
        XCTAssertEqual(HomeLanes.inProgress(works).map(\.id), ["b", "a"], "those that need you come first; cancelled and delivered are not in progress")
        XCTAssertEqual(HomeLanes.delivered(works).map(\.id), ["d", "c"])
        XCTAssertEqual(HomeLanes.delivered(works, limit: 1).map(\.id), ["d"])
        XCTAssertTrue(HomeLanes.needsStart(works: [], fast: []))
        XCTAssertTrue(HomeLanes.needsStart(works: [work("x", phase: "cancelled", extra: ["closed": true])], fast: []), "a closed request is not active")
        XCTAssertTrue(HomeLanes.needsStart(works: [work("d", phase: "done")], fast: []), "a delivered request is not active")
        XCTAssertFalse(HomeLanes.needsStart(works: [work("a", phase: "implementing")], fast: []))
        XCTAssertFalse(HomeLanes.needsStart(works: [work("b", needs: 1)], fast: []), "one waiting on you is active")
        XCTAssertFalse(HomeLanes.needsStart(works: [], fast: [FastLaneItem(id: "s", name: "n", project: "p", status: "working", exited: false)]))
        XCTAssertTrue(HomeLanes.needsStart(works: [], fast: [FastLaneItem(id: "s", name: "n", project: "p", status: "idle", exited: true)]), "a finished quick fix is not active")
    }

    func testDecisionsAcrossRequests() {
        let a = work("a", needs: 2), b = work("b", needs: 1), gone = work("g", phase: "cancelled", extra: ["closed": true])
        let items = DecisionText.collect([
            (a, [ent(5, "owner_question", data: ["questions": [["question": "Which way?"]]]), ent(3, "approval_request", data: ["kind": "handoff", "version": 1]),
                 ent(4, "owner_question", resolved: "2026-12-17T11:00:00Z"), ent(9, "consult")]),
            (b, [ent(4, "approval_request", data: ["kind": "budget", "cost_cap": true])]),
            (gone, [ent(1, "owner_question")]),
        ])
        XCTAssertEqual(items.map(\.entryID), [3, 4, 5], "oldest first; resolved, consults and cancelled requests left out")
        XCTAssertEqual(items.map(\.kind), ["Approval", "Budget", "Decision"])
        XCTAssertEqual(items[0].headline, "Approve the plan?")
        XCTAssertEqual(items[1].headline, "Raise the budget?")
        XCTAssertEqual(items[2].headline, "Which way?")
        XCTAssertEqual(items.map(\.workID), ["a", "b", "a"])
        XCTAssertEqual(Set(items.map(\.id)).count, 3)
        for i in items { assertPlain(i.headline + i.kind, "decision") }
        XCTAssertEqual(DecisionText.headline(ent(1, "owner_question", data: ["kind": "loop_guard"])), "Work is going in circles. How to go on?")
        XCTAssertEqual(DecisionText.headline(ent(2, "owner_question", data: ["kind": "session_closed"])), "Something stopped. Resume it?")
        XCTAssertEqual(DecisionText.headline(ent(3, "approval_request", data: ["kind": "plan_revision"])), "Approve a change to the plan?")
        XCTAssertEqual(DecisionText.headline(ent(4, "owner_question")), "A question for you")
    }

    func testProjectsSummary() {
        let works = [
            work("a", phase: "implementing", repo: "app"), work("b", needs: 1, repo: "app"),
            work("c", phase: "done", repo: "app", extra: ["closed": true]), work("d", repo: "old"),
        ]
        let list = Projects.summarize(repos: [("app", "/r/app"), ("empty", "/r/empty")], works: works, spend: ["a": 1.5, "c": 2.0, "d": 0.25])
        XCTAssertEqual(list.map(\.name), ["app", "empty", "old"], "listed repos first, then projects only requests name")
        XCTAssertEqual(list[0].active, 2)
        XCTAssertEqual(list[0].delivered, 1)
        XCTAssertEqual(list[0].spendUSD, 3.5, accuracy: 0.001)
        XCTAssertEqual(list[0].path, "/r/app")
        XCTAssertEqual(list[0].line, "2 active · 1 delivered · $3.50")
        XCTAssertEqual(list[1].line, "0 active · 0 delivered")
        XCTAssertEqual(list[2].path, "")
        XCTAssertEqual(list[0].requestIDs.count, 3)
    }

    func testDurationText() {
        XCTAssertEqual(DurationText.text(seconds: 30), "under a minute")
        XCTAssertEqual(DurationText.text(seconds: 12 * 60), "12m")
        XCTAssertEqual(DurationText.text(seconds: 7500), "2h 5m")
        XCTAssertEqual(DurationText.text(seconds: 3 * 86_400 + 4 * 3600), "3d 4h")
        XCTAssertEqual(DurationText.text(seconds: -5), "under a minute")
        XCTAssertEqual(DurationText.between("2026-12-17T08:00:00Z", "2026-12-17T08:30:00Z"), "30m")
        XCTAssertEqual(DurationText.between("", "2026-12-17T08:30:00Z"), "")
    }

    // MARK: Plan summary

    func testPlanSummaryReadsHeadingExcerptAndLength() {
        let body = "# Speed up login\n\nWe cache the session lookup so the page renders in one round trip.\nThis keeps the API unchanged.\n\n## Steps\n\n1. Add the cache\n2. Test it\n\n## Risks\n\nNone known."
        let s = PlanSummary(body: body)
        XCTAssertEqual(s.heading, "Speed up login")
        XCTAssertEqual(s.excerpt, "We cache the session lookup so the page renders in one round trip. This keeps the API unchanged.")
        XCTAssertEqual(s.sections, ["Speed up login", "Steps", "Risks"])
        XCTAssertEqual(s.lengthLine, "3 sections · about 1 min read")
        XCTAssertFalse(s.isEmpty)
    }

    func testPlanSummaryWithoutHeadingsAndEdgeCases() {
        let plain = PlanSummary(body: "Do the thing carefully.\nThen test it.")
        XCTAssertEqual(plain.heading, "Do the thing carefully.")
        XCTAssertEqual(plain.excerpt, "Then test it.")
        XCTAssertEqual(plain.lengthLine, "about 1 min read")
        XCTAssertTrue(PlanSummary(body: "").isEmpty)
        XCTAssertTrue(PlanSummary(body: " \n \n").isEmpty)
        let long = PlanSummary(body: "# T\n\n" + String(repeating: "word ", count: 200), excerptLimit: 50)
        XCTAssertEqual(long.excerpt.count, 50)
        XCTAssertTrue(long.excerpt.hasSuffix("…"))
        let big = PlanSummary(body: String(repeating: "word ", count: 1000))
        XCTAssertEqual(big.lengthLine, "about 5 min read")
    }

    func testFeedFilterWordsAreBusinessWords() {
        for f in WorkFeedFilter.allCases { assertPlain(f.label, "filter") }
        XCTAssertEqual(WorkMenuText.restartTitle("manager"), "Restart Planner")
        XCTAssertEqual(WorkMenuText.restartTitle("worker"), "Restart Builder")
        XCTAssertEqual(WorkMenuText.pauseTitle(paused: true), "Resume Request")
        assertPlain(WorkMenuText.resumeHelp, "help")
    }

    // MARK: The New request form

    func testDraftValidation() {
        var d = RequestDraft()
        XCTAssertFalse(d.canStart)
        XCTAssertEqual(d.issues, ["Describe what you want.", "Choose a project."])
        d.objective = "  \n "
        XCTAssertFalse(d.canStart)
        d.objective = "Fix the login page"
        d.project = "app"
        XCTAssertTrue(d.canStart)
        d.budgetText = "abc"
        XCTAssertFalse(d.canStart)
        XCTAssertEqual(d.issues, ["The budget must be a number of dollars, 0 or more."])
        d.budgetText = "-3"
        XCTAssertFalse(d.canStart)
        d.budgetText = " 12.50 "
        XCTAssertTrue(d.canStart)
        XCTAssertEqual(d.budgetUSD, 12.5)
        d.budgetText = ""
        XCTAssertNil(d.budgetUSD)
        XCTAssertTrue(d.canStart)
    }

    func testFastLaneIgnoresBudgetAndStillNeedsTheBasics() {
        var d = RequestDraft()
        d.fastLane = true
        d.budgetText = "nonsense"
        XCTAssertEqual(d.issues, ["Describe what you want.", "Choose a project."], "the budget is not asked in the fast lane")
        d.objective = "Fix the typo"
        d.project = "app"
        XCTAssertTrue(d.canStart)
        d.fastLane = false
        XCTAssertFalse(d.canStart)
    }

    func testDraftTitleAndBody() {
        var d = RequestDraft()
        d.objective = "Make the login faster\nbecause people wait"
        d.project = "app"
        d.level = 4
        d.plannerModel = "claude-opus-5-5"
        d.plannerEffort = "high"
        d.budgetText = "5"
        XCTAssertEqual(d.effectiveTitle, "Make the login faster")
        d.title = " My title "
        XCTAssertEqual(d.effectiveTitle, "My title")
        d.title = ""
        d.objective = String(repeating: "x", count: 100)
        XCTAssertEqual(d.effectiveTitle.count, 60)
        d.objective = "Do it"
        let body = d.workBody(attachments: [["name": "a.png", "media_type": "image/png", "data": "AA=="]], confirmBudget: true)
        XCTAssertEqual(body.str("repo"), "app")
        XCTAssertEqual(body.str("objective"), "Do it")
        XCTAssertEqual(body.int("autonomy"), 4)
        XCTAssertEqual(body.str("manager_model"), "claude-opus-5-5")
        XCTAssertEqual(body.str("manager_effort"), "high")
        XCTAssertEqual(body.double("cost_cap_usd"), 5)
        XCTAssertTrue(body.bool("confirm_budget"))
        XCTAssertEqual(body.list("attachments").count, 1)
        let plain = RequestDraft().workBody()
        XCTAssertNil(plain["cost_cap_usd"], "no budget field means the Settings default applies")
        XCTAssertNil(plain["attachments"])
    }
}
