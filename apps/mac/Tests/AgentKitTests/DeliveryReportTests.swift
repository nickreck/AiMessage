import Foundation
import Testing
@testable import AgentKit

@Suite("Delivery report")
struct DeliveryReportTests {
    private let sample: JSON = [
        "period": "month", "from": "2026-12-01", "to": "2026-12-31",
        "now": [
            "in_flight": [
                ["id": "w1", "title": "Weekly summary email", "project": "Billing", "type_label": "New feature", "stage": "building", "stage_label": "Building",
                 "age_sec": 86_400, "tasks_total": 5, "tasks_done": 3, "expected_finish_p50": "2026-12-22", "expected_finish_p85": "2026-12-27",
                 "health": "at_risk", "health_reasons": ["Waiting on you for 2 days"]] as JSON,
                ["id": "w2", "title": "Dark mode", "project": "Portal", "type_label": "", "stage": "planning", "stage_label": "Planning",
                 "age_sec": 3600, "tasks_total": 0, "tasks_done": 0, "expected_finish_p50": NSNull(), "expected_finish_p85": NSNull(),
                 "health": "blocked", "health_reasons": []] as JSON,
            ] as [JSON],
            "waiting_on_you": ["count": 1, "oldest_sec": 172_800, "items": [
                ["id": "w1", "title": "Weekly summary email", "project": "Billing", "kind": "approval", "since": "2026-12-16T09:00:00Z", "wait_sec": 172_800] as JSON,
            ]] as JSON,
            "projects": [["key": "billing", "label": "Billing", "active": 1, "blocked": 0, "at_risk": 1, "waiting_on_you": 1,
                          "delivered_in_window": 2, "avg_cycle_sec": 3600, "health": "at_risk"] as JSON],
        ] as JSON,
        "headline": ["started": ["value": 9, "previous": 7], "finished": ["value": 4, "previous": 2], "first_try_pct": ["value": 80, "previous": 70]] as JSON,
        "flow": ["weekly": [["week_start": "2026-12-07", "started": 3, "finished": 2] as JSON],
                 "wip_daily": [["day": "2026-12-01", "planning": 1, "waiting_on_you": 2, "building": 3, "checking": 4] as JSON]] as JSON,
        "bottlenecks": [["key": "building", "label": "Building", "avg_sec": 7200, "share_pct": 40.5] as JSON],
        "blocked_task_sec": 3600,
        "scope_quality": ["avg_tasks_per_request": 4.5, "tasks_added_after_approval": 2, "merge_conflicts": 1] as JSON,
    ]

    @Test func decodesTheReport() {
        let r = DeliveryReport(sample)
        #expect(r.period == "month" && r.rangeText == "Dec 1 to Dec 31, 2026")
        #expect(r.inFlight.count == 2 && r.inFlight[0].tasksDone == 3 && r.inFlight[0].health == .atRisk)
        #expect(r.inFlight[0].finishP50 == "2026-12-22" && r.inFlight[1].finishP50 == nil)
        #expect(r.inFlight[1].typeLabel == "Not tagged yet" && r.inFlight[1].health == .blocked)
        #expect(r.waitingCount == 1 && r.oldestWaitSec == 172_800 && r.waiting[0].kindText == "Plan to approve")
        #expect(r.projects[0].health == .atRisk && r.projects[0].delivered == 2)
        #expect(r.started == .init(value: 9, previous: 7) && r.finished.previous == 2 && r.firstTryPct.value == 80)
        #expect(r.weeks[0].finished == 2 && r.wip[0].checking == 4 && r.wip[0].waitingOnYou == 2)
        #expect(r.bottlenecks[0].sharePct == 40.5 && r.blockedTaskSec == 3600)
        #expect(r.scope.tasksAddedAfterApproval == 2 && r.scope.mergeConflicts == 1 && r.scope.failedTasks == 0)
        #expect(r.count(.atRisk) == 1 && r.count(.blocked) == 1 && r.count(.onTrack) == 0)
        #expect(!r.isEmpty)
    }

    @Test func missingKeysReadAsEmpty() {
        let r = DeliveryReport([:])
        #expect(r.inFlight.isEmpty && r.waiting.isEmpty && r.projects.isEmpty && r.weeks.isEmpty && r.wip.isEmpty)
        #expect(r.started.value == 0 && r.notes.isEmpty && r.isEmpty)
        #expect(DeliveryReport.Health("something new") == .onTrack)
    }

    @Test func progressIsAFractionOfTasks() {
        let r = DeliveryReport(sample)
        #expect(abs(r.inFlight[0].progress - 0.6) < 0.0001 && r.inFlight[1].progress == 0)
    }

    @Test func expectedFinishReadsInPlainWords() {
        #expect(DeliveryFormat.finish(p50: "2026-12-22", p85: "2026-12-27") == "Likely Dec 22, by Dec 27 at the latest")
        #expect(DeliveryFormat.finish(p50: "2026-12-22", p85: "2026-12-22") == "Likely Dec 22")
        #expect(DeliveryFormat.finish(p50: nil, p85: nil) == "Not enough history yet")
        #expect(DeliveryFormat.finish(p50: nil, p85: "2026-12-27") == "By Dec 27 at the latest")
    }

    @Test func taskProgressAndWaits() {
        #expect(DeliveryFormat.tasks(done: 3, total: 5) == "3 of 5 pieces")
        #expect(DeliveryFormat.tasks(done: 0, total: 1) == "0 of 1 piece")
        #expect(DeliveryFormat.tasks(done: 0, total: 0) == "No pieces yet")
        #expect(DeliveryFormat.waited(30 * 3600) == "waiting 30 hrs")
        #expect(DeliveryFormat.waited(3 * 86_400) == "waiting 3 days")
        #expect(DeliveryFormat.reasonsText([]) == "Nothing is holding this up.")
        #expect(DeliveryFormat.reasonsText(["a", "b"]) == "a\nb")
        #expect(DeliveryReport.Health.blocked.text == "Blocked" && DeliveryReport.Health.onTrack.text == "On track")
    }

    @Test func inFlightIsGroupedByProjectInTheOrderProjectsFirstCome() {
        func row(_ id: String, _ project: String) -> JSON {
            ["id": id, "title": id, "project": project, "health": "on_track"]
        }
        let r = DeliveryReport(["now": ["in_flight": [row("a", "Portal"), row("b", "Billing"), row("c", "Portal"), row("d", "Data")]] as JSON])
        let groups = r.inFlightByProject
        #expect(groups.map(\.project) == ["Portal", "Billing", "Data"])
        #expect(groups.map { $0.rows.map(\.id) } == [["a", "c"], ["b"], ["d"]])
        #expect(DeliveryReport([:]).inFlightByProject.isEmpty)
    }

    @Test func versusNamesTheEarlierAverageOnlyWhenThereIsOne() {
        #expect(DeliveryFormat.versus(.init(value: 3600, previous: 10_800), since: "last month") == "Average. Was 3 hrs last month.")
        #expect(DeliveryFormat.versus(.init(value: 3600, previous: 0), since: "last month") == "Average over this period.")
    }
}
