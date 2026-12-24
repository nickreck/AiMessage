import Foundation
import XCTest
@testable import AgentKit

final class WorkTests: XCTestCase {
    private func entry(_ id: Int, _ kind: String, resolved: String = "", data: JSON = [:], title: String = "", body: String = "", from: String = "manager") -> WorkEntry {
        WorkEntry(["id": id, "kind": kind, "at": "2026-12-17T10:00:00Z", "resolved_at": resolved, "data": data,
                   "title": title, "body": body, "from_role": from] as JSON)!
    }

    private func work(_ extra: JSON = [:]) -> WorkItem {
        var j: JSON = ["id": "w1", "title": "Fix login", "repo": "app", "phase": "planning", "autonomy": 3, "updated_at": "2026-12-17T10:00:00Z"]
        for (k, v) in extra { j[k] = v }
        return WorkItem(j)!
    }

    // MARK: Parsing

    func testWorkItemParsesSummaryAndRejectsMissingID() {
        let w = work(["needs_you": 2, "manager_status": "working", "paused": true, "plan_version": 4])
        XCTAssertEqual(w.id, "w1")
        XCTAssertEqual(w.needsYou, 2)
        XCTAssertEqual(w.managerStatus, "working")
        XCTAssertEqual(w.planVersion, 4)
        XCTAssertEqual(w.phaseWithPause, "Planning · paused")
        XCTAssertNil(WorkItem(["title": "x"]))
        XCTAssertEqual(WorkItem(["id": "w2"])!.title, "Work")
    }

    func testDetailParsesPlanItemsAndCost() {
        let detail = WorkDetail([
            "work": ["id": "w1", "title": "T", "phase": "awaiting_approval", "autonomy": 4],
            "policy": ["level": 4, "name": "Close"],
            "plan": ["version": 2, "body": "do it", "state": "current", "change_note": "tighter"],
            "proposed_plan": ["version": 3, "body": "do it more", "state": "proposed"],
            "open_items": [["id": 7, "kind": "approval_request", "data": ["kind": "handoff", "version": 2]]],
            "needs_you": 1,
            "sessions": [["id": "s1", "role": "manager"]],
            "cost": ["cost": "$1.20", "cost_micros": 1_200_000, "lower_bound": true],
        ] as JSON)
        XCTAssertNotNil(detail)
        XCTAssertEqual(detail?.level, 4)
        XCTAssertEqual(detail?.plan?.version, 2)
        XCTAssertEqual(detail?.proposed?.isProposed, true)
        XCTAssertEqual(detail?.openItems.first?.approvalKind, "handoff")
        XCTAssertEqual(detail?.work.needsYou, 1)
        XCTAssertEqual(detail?.sessions.first?.role, "manager")
        XCTAssertEqual(detail?.costLabel, "at least $1.20")
        XCTAssertNil(WorkDetail(["work": [:]] as JSON))
    }

    func testDetailWithoutPlanOrCost() {
        let detail = WorkDetail(["work": ["id": "w1"], "cost": ["cost": "unavailable"]] as JSON)
        XCTAssertNil(detail?.plan)
        XCTAssertNil(detail?.proposed)
        XCTAssertEqual(detail?.costLabel, "unavailable")
    }

    func testQuestionEntryYieldsChatQuestions() {
        let e = entry(3, "owner_question", data: [
            "questions": [["question": "Which?", "header": "Pick", "options": [["label": "A", "description": "first"], ["label": "B"]], "multi_select": true]],
            "context": "because",
        ])
        XCTAssertEqual(e.questions.count, 1)
        XCTAssertEqual(e.questions[0].options.map(\.label), ["A", "B"])
        XCTAssertTrue(e.questions[0].multiSelect)
        XCTAssertEqual(e.context, "because")
        XCTAssertTrue(e.needsOwner)
        XCTAssertFalse(entry(4, "owner_question", resolved: "2026-12-17T11:00:00Z").needsOwner)
    }

    // MARK: Cursor merge

    func testFeedMergeIsIdempotentAndOrdered() {
        var feed = WorkFeed()
        let page: JSON = ["entries": [["id": 2, "kind": "checkpoint"], ["id": 1, "kind": "directive"]], "last": 2]
        XCTAssertTrue(feed.merge(page: page))
        XCTAssertEqual(feed.entries.map(\.id), [1, 2])
        XCTAssertEqual(feed.last, 2)
        XCTAssertFalse(feed.merge(page: page), "the same page again adds nothing")
        XCTAssertEqual(feed.entries.count, 2)
        XCTAssertTrue(feed.merge(page: ["entries": [["id": 3, "kind": "phase"], ["id": 2, "kind": "checkpoint"]], "last": 3]))
        XCTAssertEqual(feed.entries.map(\.id), [1, 2, 3])
        XCTAssertEqual(feed.path(work: "w1"), "/v1/work/w1/entries?after=3&limit=200")
    }

    func testFeedMergeReportsAChangeOnlyWhenSomethingChanged() {
        var feed = WorkFeed()
        XCTAssertFalse(feed.merge(page: ["entries": [JSON](), "last": 0]), "an empty page changes nothing")
        XCTAssertFalse(feed.merge(page: [:]), "a page without entries or cursor changes nothing")
        XCTAssertTrue(feed.merge(page: ["entries": [["id": 1, "kind": "phase"]], "last": 1]), "a new entry is a change")
        XCTAssertFalse(feed.merge(page: ["entries": [["id": 1, "kind": "phase"]], "last": 1]), "an entry already held is no change")
        XCTAssertFalse(feed.merge(page: ["entries": [JSON](), "last": 1]), "an empty page at the cursor is no change")
        XCTAssertTrue(feed.merge(page: ["entries": [JSON](), "last": 5]), "a cursor that moves is a change")
        XCTAssertEqual(feed.last, 5)
        XCTAssertFalse(feed.merge(page: ["entries": [JSON](), "last": 3]), "a cursor behind the one held is no change")
        XCTAssertEqual(feed.last, 5)
        XCTAssertEqual(feed.entries.map(\.id), [1])
    }

    func testDetailEqualityFollowsTheJSON() {
        let json: JSON = ["work": ["id": "w1", "title": "Fix login"], "needs_you": 1, "chat_unread": 2,
                          "cost": ["cost": "$1.20", "cost_micros": 1_200_000]]
        let a = WorkDetail(json)!
        XCTAssertEqual(a, WorkDetail(json)!, "the same JSON gives equal details")
        var changed = json
        changed["cost"] = ["cost": "$1.30", "cost_micros": 1_300_000]
        XCTAssertNotEqual(a, WorkDetail(changed)!, "a changed cost is a different detail")
        var nested = json
        nested["work"] = ["id": "w1", "title": "Fix sign-in"]
        XCTAssertNotEqual(a, WorkDetail(nested)!, "a change inside the work item is a different detail")
    }

    func testChatReadClearsOnlyTheUnreadCount() {
        let d = WorkDetail(["work": ["id": "w1", "title": "Fix login"], "chat_unread": 3, "needs_you": 1] as JSON)!
        let read = d.chatRead()
        XCTAssertEqual(d.chatUnread, 3)
        XCTAssertEqual(read.chatUnread, 0)
        XCTAssertEqual(read.needsYou, 1)
        XCTAssertNotEqual(read, d)
        XCTAssertEqual(read, read.chatRead(), "reading again changes nothing")
    }

    func testFeedCursorNeverGoesBackAndIgnoresBadRows() {
        var feed = WorkFeed()
        feed.merge(page: ["entries": [["id": 9, "kind": "x"]], "last": 9])
        feed.merge(page: ["entries": [["kind": "no id"], ["id": 0]], "last": 4])
        XCTAssertEqual(feed.last, 9)
        XCTAssertEqual(feed.entries.count, 1)
        feed.reset()
        XCTAssertEqual(feed.last, 0)
        XCTAssertTrue(feed.entries.isEmpty)
    }

    // MARK: Needs you

    func testNeedsYouCountsOpenQuestionsAndApprovalsOnly() {
        let open = [entry(1, "owner_question"), entry(2, "approval_request"), entry(3, "owner_question", resolved: "x"), entry(4, "checkpoint")]
        XCTAssertEqual(WorkNeeds.items(open).map(\.id), [1, 2])
        XCTAssertEqual(WorkNeeds.count(open, work: work()), 2)
        XCTAssertEqual(WorkNeeds.count(open, work: work(["closed": true])), 0)
        XCTAssertEqual(WorkNeeds.count(open, work: work(["phase": "cancelled"])), 0)
    }

    func testBadgeTotalSkipsReadOnlyWork() {
        let works = [work(["needs_you": 2]), work(["id": "w2", "needs_you": 1, "closed": true]), work(["id": "w3", "needs_you": 3])]
        XCTAssertEqual(WorkNeeds.total(works), 5)
    }

    func testNoticesAreStalledAndViolationAfterDismissed() {
        let all = [entry(1, "stalled"), entry(2, "checkpoint"), entry(3, "violation"), entry(4, "stalled")]
        XCTAssertEqual(WorkNeeds.notices(all).map(\.id), [4, 3, 1])
        XCTAssertEqual(WorkNeeds.notices(all, after: 3).map(\.id), [4])
        XCTAssertEqual(WorkNeeds.notices(all, limit: 1).map(\.id), [4])
    }

    func testNotificationTexts() {
        XCTAssertEqual(WorkNeeds.notification(entryKind: "owner_question"), "Needs your decision")
        XCTAssertEqual(WorkNeeds.notification(entryKind: "approval_request"), "Plan ready for your approval")
        XCTAssertEqual(WorkNeeds.notification(entryKind: "stalled"), "Needs your attention")
        XCTAssertEqual(WorkNeeds.notification(entryKind: "violation"), "Needs your attention")
        XCTAssertEqual(WorkNeeds.notification(entryKind: "other"), "Needs you")
    }

    // MARK: Phases and stepper

    func testPhaseLabelsAndOrder() {
        XCTAssertEqual(WorkPhase.steps.map(\.label), ["Planning", "Waiting for your approval", "Ready", "Building", "Reviewing",
                                                       "PR open", "Draft ready", "In review", "Merged"])
        XCTAssertEqual(WorkPhase.label("awaiting_approval"), "Waiting for your approval")
        XCTAssertEqual(WorkPhase.label("some_new_phase"), "Some new phase")
    }

    func testEveryNewPhaseHasPlainWords() {
        XCTAssertEqual(WorkPhase.label("pr_open"), "PR open")
        XCTAssertEqual(WorkPhase.label("draft_ready"), "Draft ready")
        XCTAssertEqual(WorkPhase.label("in_review"), "In review")
        XCTAssertEqual(WorkPhase.label("merged"), "Merged")
        XCTAssertEqual(WorkPhase.label("not_merged"), "Closed, not merged")
        XCTAssertEqual(WorkPhase.label("cancelled"), "Cancelled")
    }

    func testTweakingIsMakingChangesOnThePullRequestStep() {
        XCTAssertEqual(WorkPhase.label("tweaking"), "Making changes")
        XCTAssertEqual(WorkPhase.tweaking.label, "Making changes")
        XCTAssertEqual(WorkPhase.stepIndex(of: "tweaking"), WorkPhase.stepIndex(of: "pr_open"))
        XCTAssertEqual(WorkPhase.stepIndex(of: "tweaking"), 5)
        XCTAssertTrue(WorkPhase.tweaking.masterFinished, "the master completed the work once, before the round")
        let s = WorkStepper(phase: "tweaking")
        XCTAssertEqual(s.steps.firstIndex { $0.state == .current }, 5)
        XCTAssertEqual(s.caption, "Making changes")
        XCTAssertFalse(WorkPhase.isEnded("tweaking", closed: false))
    }

    func testDoneIsOpeningUntilItCloses() {
        XCTAssertEqual(WorkPhase.label("done"), "Opening PR")
        XCTAssertEqual(WorkPhase.label("done", closed: false), "Opening PR")
        XCTAssertEqual(WorkPhase.label("done", closed: true), "Delivered", "a legacy item delivered before the pull request flow")
        XCTAssertEqual(WorkPhase.label("merged", closed: true), "Merged")
    }

    func testStepperMarksDoneCurrentUpcoming() {
        let s = WorkStepper(phase: "ready")
        XCTAssertEqual(s.steps.map(\.state), [.done, .done, .current] + Array(repeating: .upcoming, count: 6))
        XCTAssertFalse(s.cancelled)
        XCTAssertEqual(s.caption, "Ready")
        XCTAssertEqual(WorkStepper(phase: "planning").steps.first?.state, .current)
    }

    func testStepperFollowsThePullRequestPhases() {
        for (phase, current) in [("pr_open", 5), ("draft_ready", 6), ("in_review", 7), ("merged", 8)] {
            let s = WorkStepper(phase: phase, closed: phase == "merged")
            XCTAssertEqual(s.steps.firstIndex { $0.state == .current }, current, phase)
            XCTAssertEqual(s.steps.prefix(current).map(\.state), Array(repeating: .done, count: current), phase)
            XCTAssertFalse(s.notMerged, phase)
        }
    }

    func testStepperOnDoneAndLegacyDone() {
        let opening = WorkStepper(phase: "done")
        XCTAssertEqual(opening.steps.firstIndex { $0.state == .current }, 5, "done sits at the pull request opening")
        XCTAssertEqual(opening.caption, "Opening PR")
        let legacy = WorkStepper(phase: "done", closed: true)
        XCTAssertEqual(legacy.steps.map(\.state), Array(repeating: .done, count: 5) + Array(repeating: .upcoming, count: 4),
                       "a legacy delivery stops at Reviewing: nobody knows it was merged")
        XCTAssertFalse(legacy.steps.contains { $0.state == .current })
        XCTAssertEqual(legacy.caption, "Delivered")
    }

    func testStepperNotMergedStopsLikeCancelled() {
        let s = WorkStepper(phase: "not_merged", paused: true, closed: true)
        XCTAssertTrue(s.notMerged)
        XCTAssertFalse(s.cancelled)
        XCTAssertFalse(s.paused)
        XCTAssertTrue(s.steps.allSatisfy { $0.state == .upcoming })
        XCTAssertEqual(s.caption, "Closed, not merged")
    }

    func testALegacyDeliveryHasNoMergedStep() {
        XCTAssertTrue(WorkPhase.isLegacyDelivery("done", closed: true))
        XCTAssertFalse(WorkPhase.isLegacyDelivery("done", closed: false))
        XCTAssertFalse(WorkPhase.isLegacyDelivery("merged", closed: true))
        XCTAssertNil(WorkPhase.stepIndex(of: "done", closed: true))
        XCTAssertEqual(WorkPhase.stepIndex(of: "done"), 5)
    }

    func testEndedPhases() {
        XCTAssertTrue(WorkPhase.isEnded("merged", closed: true))
        XCTAssertTrue(WorkPhase.isEnded("not_merged", closed: true))
        XCTAssertTrue(WorkPhase.isEnded("cancelled", closed: true))
        XCTAssertTrue(WorkPhase.isEnded("done", closed: true))
        XCTAssertFalse(WorkPhase.isEnded("done", closed: false))
        XCTAssertFalse(WorkPhase.isEnded("pr_open", closed: false))
        XCTAssertFalse(WorkPhase.isEnded("mystery", closed: true))
    }

    func testStepperCancelledAndPausedAreDistinct() {
        let c = WorkStepper(phase: "cancelled", paused: true)
        XCTAssertTrue(c.cancelled)
        XCTAssertFalse(c.paused, "a cancelled item is not shown as paused")
        XCTAssertTrue(c.steps.allSatisfy { $0.state == .upcoming })
        XCTAssertEqual(c.caption, "Cancelled")
        let p = WorkStepper(phase: "planning", paused: true)
        XCTAssertTrue(p.paused)
        XCTAssertEqual(p.caption, "Planning · paused")
        XCTAssertTrue(WorkStepper(phase: "mystery").steps.allSatisfy { $0.state == .upcoming })
    }

    // MARK: Policy

    private func presetJSON(_ level: Int, _ name: String) -> JSON {
        ["level": level, "name": name,
         "groups": ["decides_alone": ["a\(level)"], "decides_and_tells": ["b\(level)"], "asks_first": ["c\(level)", "d\(level)"]],
         "policy": ["discovery": "disc", "questions": "q", "plan_detail": "pd", "supervision": "sup"]]
    }

    func testPolicySetGroupsForALevel() {
        let set = WorkPolicySet(["default": 3, "presets": [presetJSON(5, "Strict"), presetJSON(1, "Free rein"), presetJSON(3, "Balanced")]] as JSON)
        XCTAssertEqual(set.presets.map(\.level), [1, 3, 5], "sorted loosest first")
        let groups = set.groups(3)
        XCTAssertEqual(groups.map(\.title), ["Decides alone", "Decides and tells you", "Asks you first"])
        XCTAssertEqual(groups[0].items, ["a3"])
        XCTAssertEqual(groups[2].items, ["c3", "d3"])
        XCTAssertEqual(set.preset(1)?.discovery, "disc")
        XCTAssertEqual(set.name(5), "Strict")
        XCTAssertEqual(set.name(2), "Hands off", "falls back to the built-in name when the preset is missing")
    }

    func testPolicySetBeforeItLoadsStillHasThreeGroups() {
        let set = WorkPolicySet()
        XCTAssertEqual(set.groups(3).count, 3)
        XCTAssertTrue(set.groups(3).allSatisfy { $0.items.isEmpty })
    }

    func testLevelStepClampsAndResolve() {
        XCTAssertEqual(WorkPolicySet.step(1, by: -1), 1)
        XCTAssertEqual(WorkPolicySet.step(9, by: 1), 9)
        XCTAssertEqual(WorkPolicySet.step(3, by: 1), 4)
        XCTAssertEqual(WorkPolicySet.maxLevel, 9)
        let set = WorkPolicySet(["default": 4] as JSON)
        XCTAssertEqual(set.resolve(0), 4)
        XCTAssertEqual(set.resolve(8), 8)
        XCTAssertEqual(set.resolve(10), 4)
        XCTAssertEqual(WorkPolicySet(["default": 99] as JSON).defaultLevel, 9)
        XCTAssertEqual(WorkPolicySet().defaultLevel, 5)
    }

    func testALevelSavedOnTheOldScaleMovesOnce() {
        XCTAssertEqual((1...5).map { WorkPolicySet.migrated($0, scale: nil) }, [1, 3, 5, 7, 9])
        XCTAssertEqual(WorkPolicySet.migrated(4, scale: 9), 4, "already on the nine position scale")
        XCTAssertEqual(WorkPolicySet.migrated(7, scale: nil), 7, "out of the old range is left alone")
    }

    func testPresetKeepsItsGates() {
        var j = presetJSON(5, "Balanced")
        j["policy"] = ["gates": ["assumption": ["disposition": "inform", "if_important": "ask"], "risky": ["disposition": "ask", "note": "n"]]] as JSON
        let preset = WorkPreset(j)
        XCTAssertEqual(preset?.gates["assumption"], WorkGate(.inform, ifImportant: .ask))
        XCTAssertEqual(preset?.gates["risky"]?.note, "n")
    }

    // MARK: Diff

    private func render(_ d: [PlanDiffLine]) -> String {
        d.map { ($0.kind == .same ? " " : $0.kind == .added ? "+" : "-") + $0.text }.joined(separator: "|")
    }

    func testDiffOfEmptyTexts() {
        XCTAssertTrue(PlanDiff.diff(old: "", new: "").isEmpty)
        XCTAssertEqual(render(PlanDiff.diff(old: "", new: "a\nb")), "+a|+b")
        XCTAssertEqual(render(PlanDiff.diff(old: "a\nb", new: "")), "-a|-b")
    }

    func testDiffOfIdenticalTexts() {
        let d = PlanDiff.diff(old: "a\nb\nc", new: "a\nb\nc")
        XCTAssertEqual(render(d), " a| b| c")
        XCTAssertEqual(PlanDiff.summary(d), "No changes")
    }

    func testDiffInsertAndDelete() {
        XCTAssertEqual(render(PlanDiff.diff(old: "a\nc", new: "a\nb\nc")), " a|+b| c")
        XCTAssertEqual(render(PlanDiff.diff(old: "a\nb\nc", new: "a\nc")), " a|-b| c")
        XCTAssertEqual(PlanDiff.summary(PlanDiff.diff(old: "a\nb\nc", new: "a\nc")), "+0 −1 line")
    }

    func testDiffReplacementAndReorder() {
        XCTAssertEqual(render(PlanDiff.diff(old: "a\nx\nc", new: "a\ny\nc")), " a|-x|+y| c")
        let d = PlanDiff.diff(old: "1\n2\n3\n4", new: "2\n1\n3\n4")
        XCTAssertEqual(d.filter { $0.kind == .same }.count, 3)
        XCTAssertEqual(d.filter { $0.kind != .same }.count, 2)
    }

    func testDiffReconstructsBothSides() {
        let old = "alpha\nbeta\ngamma\ndelta\nepsilon", new = "alpha\nGAMMA\ndelta\nzeta\nepsilon\neta"
        let d = PlanDiff.diff(old: old, new: new)
        XCTAssertEqual(d.filter { $0.kind != .added }.map(\.text).joined(separator: "\n"), old)
        XCTAssertEqual(d.filter { $0.kind != .removed }.map(\.text).joined(separator: "\n"), new)
    }

    func testHugeMiddleFallsBackToRemoveThenAdd() {
        let old = (0..<2100).map { "o\($0)" }.joined(separator: "\n"), new = (0..<2100).map { "n\($0)" }.joined(separator: "\n")
        let d = PlanDiff.diff(old: old, new: new)
        XCTAssertEqual(d.count, 4200)
        XCTAssertEqual(d.first?.kind, .removed)
        XCTAssertEqual(d.last?.kind, .added)
    }

    // MARK: Ordering

    func testWorkSortsNeedsYouThenWorkingThenRest() {
        let idle = work(["id": "idle", "updated_at": "2026-12-17T12:00:00Z"])
        let working = work(["id": "working", "manager_status": "working", "updated_at": "2026-12-17T09:00:00Z"])
        let needs = work(["id": "needs", "needs_you": 1, "updated_at": "2026-12-17T08:00:00Z"])
        let older = work(["id": "older", "updated_at": "2026-12-17T07:00:00Z"])
        let closed = work(["id": "closed", "closed": true, "needs_you": 5, "updated_at": "2026-12-17T01:00:00Z"])
        XCTAssertEqual(WorkOrder.sorted([idle, older, closed, working, needs]).map(\.id), ["needs", "working", "idle", "older", "closed"])
    }

    func testPausedWorkIsNotWorking() {
        XCTAssertEqual(WorkOrder.rank(work(["manager_status": "working", "paused": true])), 3)
        XCTAssertEqual(WorkOrder.rank(work(["phase": "implementing"])), 2)
    }

    func testTopLevelOrderMixesSessionsAndWork() {
        let t = { (s: String) in SessionOrder.date(s) }
        let keys = [
            SidebarKey(id: "s-idle", pinned: false, rank: 3, recency: t("2026-12-17T10:00:00Z")),
            SidebarKey(id: "w:needs", pinned: false, rank: 0, recency: t("2026-12-17T09:00:00Z")),
            SidebarKey(id: "s-pinned", pinned: true, rank: 3, recency: nil),
            SidebarKey(id: "s-working", pinned: false, rank: 2, recency: t("2026-12-17T11:00:00Z")),
            SidebarKey(id: "s-approval", pinned: false, rank: 0, recency: t("2026-12-17T10:30:00Z")),
        ]
        XCTAssertEqual(WorkOrder.order(keys), ["s-pinned", "s-approval", "w:needs", "s-working", "s-idle"])
    }

    func testFlattenPutsChildrenUnderTheirWork() {
        let flat = WorkOrder.flatten(top: ["s1", "w:a", "s2"], children: ["w:a": ["m", "k"]])
        XCTAssertEqual(flat, ["s1", "w:a", "m", "k", "s2"])
    }

    func testSidebarIDs() {
        XCTAssertEqual(SidebarID.work("abc"), "w:abc")
        XCTAssertEqual(SidebarID.workID("w:abc"), "abc")
        XCTAssertNil(SidebarID.workID("abc"))
        XCTAssertNil(SidebarID.workID(nil))
    }

    // MARK: Feed filters

    func testFeedHidesQuietDecisionsByDefault() {
        let entries = [
            entry(1, "decision", data: ["disposition": "decide"]),
            entry(2, "decision", data: ["disposition": "inform"]),
            entry(3, "decision", data: ["disposition": "ask"]),
            entry(4, "checkpoint"),
        ]
        XCTAssertEqual(WorkFeedView.visible(entries).map(\.id), [4, 3, 2], "newest first, decide hidden")
        XCTAssertEqual(WorkFeedView.visible(entries, showQuiet: true).map(\.id), [4, 3, 2, 1])
    }

    func testFeedFiltersByKind() {
        let entries = [entry(1, "checkpoint"), entry(2, "plan_revised"), entry(3, "phase"), entry(4, "autonomy_changed"),
                       entry(5, "stalled"), entry(6, "directive"), entry(7, "mystery")]
        XCTAssertEqual(WorkFeedView.visible(entries, filters: [.checkpoints]).map(\.id), [7, 5, 1], "stalled and unknown kinds always show")
        XCTAssertEqual(WorkFeedView.visible(entries, filters: [.plans, .phase]).map(\.id), [7, 5, 3, 2])
        XCTAssertEqual(WorkFeedView.visible(entries, filters: []).map(\.id), [7, 5])
        XCTAssertEqual(WorkFeedView.visible(entries).count, 7)
    }

    func testFeedRows() {
        XCTAssertEqual(WorkFeedView.row(entry(1, "checkpoint", data: ["checkpoint_kind": "finding"], title: "Cache is stale", body: "details")).headline, "Finding: Cache is stale")
        XCTAssertEqual(WorkFeedView.row(entry(2, "decision", data: ["disposition": "inform"], title: "Use SQLite")).headline, "Decided and told you: Use SQLite")
        XCTAssertEqual(WorkFeedView.row(entry(3, "plan_revised", data: ["version": 3, "state": "proposed"], body: "note")).headline, "Plan v3 proposed")
        XCTAssertEqual(WorkFeedView.row(entry(4, "approval", data: ["approved": false, "version": 2, "reason": "too big"])).detail, "too big")
        XCTAssertEqual(WorkFeedView.row(entry(5, "approval", data: ["approved": true, "version": 2, "auto": true])).headline, "Plan v2 approved by the policy")
        XCTAssertEqual(WorkFeedView.row(entry(6, "autonomy_changed", data: ["name": "Strict"])).headline, "Autonomy set to Strict")
        XCTAssertEqual(WorkFeedView.row(entry(7, "phase", data: ["paused": true])).headline, "Paused")
        XCTAssertEqual(WorkFeedView.row(entry(8, "owner_answer", data: ["you_decide": true])).headline, "You left the decision to the master")
        XCTAssertEqual(WorkFeedView.row(entry(9, "phase", title: "awaiting_approval")).headline, "Phase: Waiting for your approval")
    }

    // MARK: Relative time

    func testRelativeTime() {
        let now = SessionOrder.date("2026-12-17T12:00:00Z")!
        XCTAssertEqual(RelativeTime.text("2026-12-17T11:59:50Z", now: now), "just now")
        XCTAssertEqual(RelativeTime.text("2026-12-17T11:55:00Z", now: now), "5m ago")
        XCTAssertEqual(RelativeTime.text("2026-12-17T09:00:00Z", now: now), "3h ago")
        XCTAssertEqual(RelativeTime.text("2026-12-14T12:00:00Z", now: now), "3d ago")
        XCTAssertEqual(RelativeTime.text("", now: now), "")
        XCTAssertEqual(RelativeTime.text("2026-12-17T13:00:00Z", now: now), "just now", "a clock in the future reads as now")
    }

    // MARK: Worker and supervision (P5)

    func testConsultRowsShowKindAndAnsweredState() {
        let consult = entry(10, "consult", data: ["question": "Which table?", "kind": "plan_gap", "context": "see schema"], from: "worker")
        let waiting = WorkFeedView.row(consult, entries: [consult])
        XCTAssertEqual(waiting.headline, "Builder asked: Which table?")
        XCTAssertEqual(waiting.chip, "Plan gap")
        XCTAssertEqual(waiting.state, "Waiting")
        XCTAssertEqual(waiting.detail, "see schema")
        let reply = WorkEntry(["id": 11, "kind": "consult_answer", "reply_to": 10, "body": "Use users"] as JSON)!
        let answered = WorkFeedView.row(consult, entries: [consult, reply])
        XCTAssertEqual(answered.state, "Answered")
        XCTAssertEqual(answered.detail, "Master answered: Use users")
        XCTAssertEqual(WorkFeedView.row(reply).headline, "Master answered the builder")
        for (raw, label) in [("ambiguity", "Ambiguity"), ("wrong_assumption", "Wrong assumption"), ("plan_gap", "Plan gap"),
                             ("improvement", "Improvement"), ("blocker", "Blocker"), ("approach_change", "Approach change"), ("", "")] {
            XCTAssertEqual(WorkConsult.kindLabel(raw), label)
        }
    }

    func testConsultAnswersMatchTheOneByOneLookup() {
        let consults = [entry(10, "consult", from: "worker"), entry(12, "consult", from: "worker"), entry(15, "consult", from: "worker")]
        let ledger = [consults[0],
                      WorkEntry(["id": 11, "kind": "consult_answer", "reply_to": 10, "body": "first"] as JSON)!,
                      consults[1],
                      WorkEntry(["id": 13, "kind": "consult_answer", "reply_to": 10, "body": "second"] as JSON)!,
                      entry(14, "checkpoint", data: ["reply_to": 12]),
                      WorkEntry(["id": 16, "kind": "progress", "reply_to": 12] as JSON)!,
                      consults[2],
                      WorkEntry(["id": 17, "kind": "consult_answer", "reply_to": 15, "body": "third"] as JSON)!]
        let answers = WorkConsult.answers(in: ledger)
        for c in consults {
            XCTAssertEqual(answers[c.id]?.id, WorkConsult.answer(to: c, in: ledger)?.id, "consult \(c.id)")
            XCTAssertEqual(ActivityText.row(c, answer: answers[c.id]), ActivityText.row(c, entries: ledger), "consult \(c.id)")
        }
        XCTAssertEqual(answers[10]?.body, "second", "the newest reply wins")
        XCTAssertNil(answers[12], "only consult answers count as replies")
        XCTAssertEqual(answers.count, 2)
        XCTAssertTrue(WorkConsult.answers(in: []).isEmpty)
    }

    func testWorkerIdleIsAQuietRowAndConsultsAreMessages() {
        let idle = WorkFeedView.row(entry(1, "worker_idle", from: "system"))
        XCTAssertTrue(idle.quiet)
        XCTAssertEqual(WorkFeedFilter.of("worker_idle"), .phase)
        XCTAssertEqual(WorkFeedFilter.of("consult"), .messages)
        XCTAssertEqual(WorkFeedFilter.of("consult_answer"), .messages)
        XCTAssertEqual(WorkFeedView.visible([entry(1, "consult"), entry(2, "worker_idle")], filters: [.checkpoints]).count, 0)
    }

    func testProgressRowsForTheWorker() {
        XCTAssertEqual(WorkFeedView.row(entry(1, "progress", data: ["milestone": "Schema done", "summary": "3 files"], title: "Schema done")).headline, "Builder milestone: Schema done")
        let done = WorkFeedView.row(entry(2, "progress", data: ["done": true, "summary": "All in", "verification": "tests pass"]))
        XCTAssertEqual(done.headline, "Builder reports done")
        XCTAssertEqual(done.detail, "All in\ntests pass")
        XCTAssertEqual(WorkFeedView.row(entry(3, "progress", data: ["pr_ended": true], body: "merged")).headline, "The builder's pull request ended")
        let started = WorkFeedView.row(entry(4, "progress", data: ["plan_version": 2, "branch": "work/x"], title: "Worker started"))
        XCTAssertEqual(started.detail, "Plan v2 on work/x")
        XCTAssertEqual(WorkFeedView.row(entry(5, "progress", title: "Worker restarted", body: "fresh")).symbol, "arrow.clockwise.circle")
        XCTAssertEqual(WorkFeedView.row(entry(6, "progress", title: "Something else")).headline, "Something else")
    }

    func testCompletionCheckpointIsTheFinalReportOnlyWhenDone() {
        let report = entry(7, "checkpoint", data: ["completion": true, "checkpoint_kind": "completion"], title: "Shipped", body: "All done")
        let plain = entry(8, "checkpoint", data: ["checkpoint_kind": "finding"], title: "Hmm")
        XCTAssertTrue(report.isCompletion)
        XCTAssertFalse(plain.isCompletion)
        XCTAssertEqual(WorkFeedView.row(report).headline, "Work complete: Shipped")
        XCTAssertEqual(WorkReport.final([plain, report], phase: "done")?.id, 7)
        XCTAssertNil(WorkReport.final([plain, report], phase: "verifying"))
        XCTAssertNil(WorkReport.final([plain], phase: "done"))
    }

    func testBudgetApprovalIsAnApprovalCardWithTheWarning() {
        let e = entry(3, "approval_request", data: ["kind": "budget", "warning": "Over the monthly budget", "version": 2], from: "system")
        XCTAssertTrue(e.isBudgetRequest)
        XCTAssertTrue(e.needsOwner)
        XCTAssertEqual(e.version, 2)
        XCTAssertEqual(e.budgetWarning, "Over the monthly budget")
        XCTAssertEqual(WorkFeedView.row(e).detail, "Over the monthly budget")
        XCTAssertFalse(entry(4, "approval_request", data: ["kind": "handoff", "version": 1]).isBudgetRequest)
    }

    func testErrandRequestIsAnApprovalCardWithItsReason() {
        let e = entry(5, "approval_request", data: ["kind": "errand", "version": -1, "title": "README typo", "prompt": "Fix the typo.", "reason": "Unrelated."], from: "manager")
        XCTAssertTrue(e.isErrandRequest)
        XCTAssertTrue(e.needsOwner)
        XCTAssertFalse(e.isBudgetRequest)
        XCTAssertEqual(e.errandTitle, "README typo")
        XCTAssertEqual(e.errandPrompt, "Fix the typo.")
        XCTAssertEqual(DecisionText.headline(e), "Start an errand: README typo?")
        XCTAssertEqual(WorkFeedView.row(e).detail, "Unrelated.")
        XCTAssertFalse(entry(6, "approval_request", data: ["kind": "handoff", "version": 1]).isErrandRequest)
        let done = entry(7, "approval", data: ["kind": "errand", "approved": false, "reason": "Not now."])
        XCTAssertEqual(WorkFeedView.row(done).headline, "You declined the errand")
    }

    func testSessionClosedQuestionKeepsItsOptions() {
        let q: JSON = ["question": "A session was closed. Resume, restart it, or close the work?", "header": "Session closed",
                       "options": [["label": "Resume"], ["label": "Restart the session"], ["label": "Close the work"]]]
        let e = entry(5, "owner_question", data: ["kind": "session_closed", "role": "worker", "questions": [q], "context": "The worker session was closed."], from: "system")
        XCTAssertTrue(e.isSessionClosed)
        XCTAssertTrue(e.needsOwner)
        XCTAssertEqual(e.questions.count, 1)
        XCTAssertEqual(e.questions[0].options.map(\.label), ["Resume", "Restart the session", "Close the work"])
        XCTAssertEqual(WorkFeedView.row(e).headline, "A session was closed")
        XCTAssertFalse(entry(6, "owner_question").isSessionClosed)
    }

    func testOpenConsultsAreNotNeedsYou() {
        let detail = WorkDetail(["work": ["id": "w1", "phase": "implementing"], "needs_you": 0,
                                 "open_consults": [["id": 9, "kind": "consult", "data": ["question": "Q?", "kind": "blocker"]]]] as JSON)!
        XCTAssertEqual(detail.openConsults.map(\.id), [9])
        XCTAssertEqual(detail.openConsults[0].consultQuestion, "Q?")
        XCTAssertEqual(detail.needsYou, 0)
        XCTAssertEqual(WorkNeeds.items(detail.openConsults).count, 0, "a consult is not an owner item")
        XCTAssertTrue(WorkDetail(["work": ["id": "w1"]] as JSON)!.openConsults.isEmpty)
    }

    func testStalledShowsItsCause() {
        let e = entry(1, "stalled", title: "The worker could not be started", body: "Starting the worker failed 3 times: boom", from: "system")
        XCTAssertEqual(WorkNeeds.noticeTitle(e), "The worker could not be started")
        XCTAssertEqual(WorkFeedView.row(e).headline, "Stalled: The worker could not be started")
        XCTAssertEqual(WorkNeeds.noticeTitle(entry(2, "stalled")), "Stalled")
        XCTAssertEqual(WorkNeeds.noticeTitle(entry(3, "violation", title: "x")), "Read-only violation")
    }

    func testMenuTextAndRestartRoles() {
        XCTAssertEqual(WorkMenuText.pauseTitle(paused: false), "Pause Commission")
        XCTAssertEqual(WorkMenuText.pauseTitle(paused: true), "Resume Commission")
        XCTAssertTrue(WorkMenuText.resumeHelp.contains("closed by hand"))
        XCTAssertEqual(WorkMenuText.restartRoles(workerSession: ""), ["manager"])
        XCTAssertEqual(WorkMenuText.restartRoles(workerSession: "s2"), ["manager", "worker"])
        XCTAssertEqual(WorkMenuText.restartTitle("worker"), "Restart Builder")
    }

    func testSeparateSessionOnlyBeforeAWorkerExists() {
        XCTAssertTrue(work().canStartSeparateSession)
        XCTAssertFalse(work(["worker_session": "s2"]).canStartSeparateSession)
        XCTAssertFalse(work(["closed": true]).canStartSeparateSession)
        XCTAssertFalse(work(["phase": "cancelled"]).canStartSeparateSession)
    }

    func testSidebarChildrenAreManagerWorkerThenHandoffs() {
        let sessions: [(id: String, role: String)] = [("h1", ""), ("w", "worker"), ("h2", "quick"), ("m", "manager")]
        XCTAssertEqual(WorkOrder.sortedChildren(sessions, role: \.role).map(\.id), ["m", "w", "h1", "h2"], "ties keep the order given")
        XCTAssertEqual(WorkOrder.sortedChildren([(id: "w", role: "worker")], role: \.role).map(\.id), ["w"])
        let flat = WorkOrder.flatten(top: ["s1", "w:a"], children: ["w:a": WorkOrder.sortedChildren(sessions, role: \.role).map(\.id)])
        XCTAssertEqual(flat, ["s1", "w:a", "m", "w", "h1", "h2"])
    }

    func testRestrictedRolesAreManagerWorkerAndReadOnly() {
        XCTAssertTrue(WorkRole.isRestricted(role: "manager", policy: ""))
        XCTAssertTrue(WorkRole.isRestricted(role: "worker", policy: ""))
        XCTAssertTrue(WorkRole.isRestricted(role: "", policy: "readonly"))
        XCTAssertFalse(WorkRole.isRestricted(role: "quick", policy: ""))
        XCTAssertFalse(WorkRole.isRestricted(role: "", policy: ""))
    }

    // MARK: Roles

    func testRoleChipsAndSourceLabels() {
        XCTAssertEqual(WorkRole.chip("manager"), "Master")
        XCTAssertEqual(WorkRole.chip("worker"), "Builder")
        XCTAssertEqual(WorkRole.chip("quick"), "Errand")
        for other in ["", "reviewer", "owner", "Manager", "planner"] {
            XCTAssertNil(WorkRole.chip(other), "\"\(other)\" has no chip")
        }
        XCTAssertNil(WorkRole.sourceLabel(""))
        XCTAssertNil(WorkRole.sourceLabel("owner"))
        XCTAssertEqual(WorkRole.sourceLabel("manager"), "From master")
        XCTAssertEqual(WorkRole.sourceLabel("worker"), "From builder")
        XCTAssertEqual(WorkRole.sourceLabel("system"), "System")
    }

    func testAnalyticsRoleRowsReadInGuildWordsAndKeepOtherValues() {
        XCTAssertEqual(["manager", "worker", "reviewer", "quick"].map(WorkRole.analyticsLabel), ["Master", "Builder", "Reviewer", "Errand"])
        for other in ["ordinary", "request page", "", "Manager"] {
            XCTAssertEqual(WorkRole.analyticsLabel(other), other, "an unknown role value is shown as it is")
        }
    }

    func testRequestPageAgentRowsUsePlainWords() {
        XCTAssertEqual(WorkRole.sourceLabel("reviewer"), "From reviewer")
        XCTAssertEqual(WorkRole.agentName("reviewer"), "Reviewer")
        XCTAssertEqual(WorkRole.agentName("manager"), "Master")
        XCTAssertEqual(WorkRole.agentName("worker"), "Builder")
        for role in ["manager", "worker", "reviewer"] {
            XCTAssertEqual(WorkRole.agentStatusWords(role: role, status: "waiting"), "Idle")
            XCTAssertEqual(WorkRole.agentStatusWords(role: role, status: "approval"), "Needs approval")
            XCTAssertEqual(WorkRole.agentStatusWords(role: role, status: "working"), "Working")
        }
        XCTAssertEqual(WorkRole.agentStatusWords(role: "", status: "waiting"), "Waiting for you")
    }

    func testSourceTagIsStrippedOnlyWhenLeading() {
        XCTAssertEqual(WorkRole.stripSourceTag("[from manager · #17] Use the cache."), "Use the cache.")
        XCTAssertEqual(WorkRole.stripSourceTag("  [from system · #2]\nDo this"), "Do this")
        XCTAssertEqual(WorkRole.stripSourceTag("Use [from here] please"), "Use [from here] please")
        XCTAssertEqual(WorkRole.stripSourceTag("plain"), "plain")
        XCTAssertEqual(WorkRole.stripSourceTag("[from worker"), "[from worker", "an unclosed tag is not one")
    }
}
