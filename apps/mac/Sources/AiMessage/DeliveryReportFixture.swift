import AgentKit
import Foundation

/// December 2026 as a project manager would see it, for the delivery report's preview page ("fixture:delivery" of Snapshot,
/// preview builds only): eight open requests across three projects (some on track, some at risk, some blocked), the waits that
/// follow from them, and a month of flow. No daemon needed.
extension SnapshotFixture {
    static var deliveryReport: JSON {
        func day(_ n: Int) -> String { n > 31 ? String(format: "2027-01-%02d", n - 31) : String(format: "2026-12-%02d", n) }
        func hrs(_ h: Double) -> Double { h * 3600 }
        // title, project, type label, stage key, stage label, age days, tasks done, total, p50 day, p85 day, health, reasons
        let open: [(String, String, String, String, String, Double, Int, Int, Int?, Int?, String, [String])] = [
            ("Weekly summary email", "Billing", "New feature", "building", "Building", 6, 3, 5, 22, 27, "on_track", []),
            ("Refund approval flow", "Billing", "New feature", "waiting_on_you", "Waiting on your answer", 9, 2, 6, 24, 30, "blocked",
             ["1 task is blocked", "Waiting on you for 2 days"]),
            ("Fix duplicate invoices", "Billing", "Fix", "checking", "Checking", 2, 2, 2, 19, 21, "on_track", []),
            ("Saved customer views", "Customer portal", "New feature", "building", "Building", 12, 4, 7, 29, 36, "at_risk",
             ["Taking longer than most similar requests (12 days so far)"]),
            ("Faster page loads", "Customer portal", "Improvement", "waiting_on_you", "Waiting for your approval", 3, 0, 4, 23, 28, "at_risk",
             ["Waiting on you for 30 hours"]),
            ("Dark mode for the portal", "Customer portal", "Not tagged yet", "planning", "Planning", 1, 0, 0, nil, nil, "on_track", []),
            ("Nightly sync rewrite", "Data pipeline", "New feature", "building", "Building", 15, 5, 9, 31, 40, "blocked",
             ["1 task has failed", "Work stalled in the last day"]),
            ("Clean up old reports", "Data pipeline", "Maintenance", "building", "Building", 4, 1, 3, 21, 25, "on_track", []),
        ]
        let inFlight: [JSON] = open.enumerated().map { i, r in
            var j: JSON = ["id": "w_\(i)", "title": r.0, "project": r.1, "type": r.2.lowercased(), "type_label": r.2 == "Not tagged yet" ? "Not tagged yet" : r.2,
                           "stage": r.3, "stage_label": r.4, "age_sec": r.5 * 86_400, "tasks_total": r.7, "tasks_done": r.6,
                           "health": r.10, "health_reasons": r.11]
            if let a = r.8, let b = r.9 { j["expected_finish_p50"] = day(a); j["expected_finish_p85"] = day(b) }
            return j
        }
        let waiting: [JSON] = [
            ["id": "w_1", "title": "Refund approval flow", "project": "Billing", "kind": "question", "since": "2026-12-16T09:00:00Z", "wait_sec": 2.1 * 86_400],
            ["id": "w_4", "title": "Faster page loads", "project": "Customer portal", "kind": "approval", "since": "2026-12-17T06:00:00Z", "wait_sec": hrs(30)],
            ["id": "w_6", "title": "Nightly sync rewrite", "project": "Data pipeline", "kind": "question", "since": "2026-12-18T08:00:00Z", "wait_sec": hrs(4)],
        ]
        let projects: [JSON] = [
            ["key": "billing", "label": "Billing", "active": 3, "blocked": 1, "at_risk": 0, "waiting_on_you": 1, "delivered_in_window": 4, "avg_cycle_sec": hrs(52), "health": "blocked"],
            ["key": "portal", "label": "Customer portal", "active": 3, "blocked": 0, "at_risk": 2, "waiting_on_you": 1, "delivered_in_window": 2, "avg_cycle_sec": hrs(70), "health": "at_risk"],
            ["key": "pipeline", "label": "Data pipeline", "active": 2, "blocked": 1, "at_risk": 0, "waiting_on_you": 1, "delivered_in_window": 1, "avg_cycle_sec": hrs(120), "health": "blocked"],
        ]
        let weekly: [JSON] = [("2026-11-30", 3, 2), ("2026-12-07", 4, 3), ("2026-12-14", 2, 2)].map {
            ["week_start": $0.0, "started": $0.1, "finished": $0.2]
        }
        // Requests in progress at the end of each day, 1 to 17 December: a build-up, a plateau and approvals piling up lately.
        let wip: [JSON] = (1...17).map { d in
            let ramp = min(d, 8)
            let waitingOn = d < 6 ? 0 : (d < 12 ? 1 : (d < 15 ? 2 : 3))
            return ["day": day(d), "planning": d % 4 == 0 ? 2 : 1, "waiting_on_you": waitingOn, "building": max(1, ramp - 3) + (d > 10 ? 1 : 0), "checking": d % 3 == 0 ? 1 : 0]
        }
        return [
            "period": "month", "from": "2026-12-01", "to": "2026-12-31", "previous_from": "2026-11-01", "previous_to": "2026-11-30",
            "now": ["in_flight": inFlight, "waiting_on_you": ["count": 3, "oldest_sec": 2.1 * 86_400, "items": waiting] as JSON, "projects": projects] as JSON,
            "headline": [
                "started": ["value": 9, "previous": 7], "finished": ["value": 7, "previous": 6], "throughput_per_week": ["value": 2.6, "previous": 1.4],
                "cycle_time_p50_sec": ["value": hrs(46), "previous": hrs(58)], "cycle_time_p85_sec": ["value": hrs(120), "previous": hrs(140)],
                "avg_approval_response_sec": ["value": hrs(11), "previous": hrs(7)], "avg_answer_response_sec": ["value": hrs(19), "previous": hrs(22)],
                "plan_changes_after_approval": ["value": 2, "previous": 3], "first_try_pct": ["value": 81, "previous": 74],
                "delivered_not_merged": ["value": 2, "previous": 1],
            ] as JSON,
            "flow": ["weekly": weekly, "wip_daily": wip] as JSON,
            "cycle_by_type": [
                ["key": "feature", "label": "New feature", "delivered": 3, "p50_sec": hrs(88), "p85_sec": hrs(214)],
                ["key": "fix", "label": "Fix", "delivered": 2, "p50_sec": hrs(18), "p85_sec": hrs(24)],
                ["key": "improvement", "label": "Improvement", "delivered": 1, "p50_sec": hrs(52), "p85_sec": hrs(52)],
                ["key": "maintenance", "label": "Maintenance", "delivered": 1, "p50_sec": hrs(27), "p85_sec": hrs(27)],
            ] as [JSON],
            "bottlenecks": [
                ["key": "planning", "label": "Planning", "avg_sec": hrs(6), "share_pct": 11.5],
                ["key": "awaiting_approval", "label": "Waiting for your approval", "avg_sec": hrs(9), "share_pct": 17.3],
                ["key": "building", "label": "Building", "avg_sec": hrs(21), "share_pct": 40.4],
                ["key": "checking", "label": "Checking", "avg_sec": hrs(7), "share_pct": 13.5],
                ["key": "waiting_on_you", "label": "Waiting on your answers", "avg_sec": hrs(9), "share_pct": 17.3],
            ] as [JSON],
            "blocked_task_sec": hrs(31),
            "scope_quality": ["avg_tasks_per_request": 4.6, "tasks_added_after_approval": 3, "avg_review_rounds_per_task": 1.3, "merge_conflicts": 2,
                              "failed_tasks": 1, "escalated_tasks": 2, "plan_revisions": 4] as JSON,
            "notes": ["Expected finish dates come from how long similar delivered requests took; they need at least 3 delivered requests to learn from."],
        ]
    }
}
