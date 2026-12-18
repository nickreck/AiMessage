import AgentKit
import Foundation

/// A quarter of work for the business report's preview page ("fixture:report" of Snapshot, preview builds only): ten requests
/// across three projects and every type, so the report can be looked at without a daemon. The totals are added up from the
/// requests, so the page agrees with itself.
extension SnapshotFixture {
    static var businessReport: JSON {
        // title, project, type key, started, delivered (nil: still going), lead hours, your minutes, spend, estimate low, high, PR, merged
        let rows: [(String, String, String, String, String?, Double, Double, Double, Double, Double, Int, Bool)] = [
            ("Invoice export to CSV", "Billing", "feature", "2026-10-06", "2026-10-08", 41, 38, 46.20, 30, 60, 211, true),
            ("Fix duplicate receipts", "Billing", "fix", "2026-10-13", "2026-10-14", 19, 12, 11.40, 8, 16, 214, true),
            ("Saved customer views", "Customer portal", "feature", "2026-10-20", "2026-10-26", 118, 74, 88.10, 50, 90, 220, true),
            ("Faster page loads", "Customer portal", "improvement", "2026-11-03", "2026-11-05", 52, 31, 39.70, 25, 45, 226, true),
            ("Upgrade payment library", "Billing", "maintenance", "2026-11-09", "2026-11-10", 27, 18, 18.30, 12, 25, 229, true),
            ("Why do renewals fail?", "Data pipeline", "investigation", "2026-11-12", "2026-11-13", 22, 26, 14.90, 10, 20, 0, false),
            ("Nightly sync rewrite", "Data pipeline", "feature", "2026-11-17", "2026-11-26", 214, 96, 131.60, 70, 110, 233, true),
            ("Fix login timeout", "Customer portal", "fix", "2026-12-02", "2026-12-03", 16, 9, 9.80, 6, 12, 238, false),
            ("Weekly summary email", "Billing", "feature", "2026-12-08", "2026-12-12", 88, 52, 62.40, 35, 55, 241, false),
            ("Clean up old reports", "Data pipeline", "maintenance", "2026-12-14", nil, 70, 21, 24.50, 15, 30, 0, false),
        ]
        let labels = ["feature": "New feature", "fix": "Fix", "improvement": "Improvement", "maintenance": "Maintenance", "investigation": "Investigation"]
        let total = rows.reduce(0) { $0 + $1.7 }
        func spend(by key: ((String, String, String, String, String?, Double, Double, Double, Double, Double, Int, Bool)) -> String,
                   label: (String) -> String) -> [JSON] {
            var order: [String] = []
            var sums: [String: (Double, Int)] = [:]
            for r in rows {
                let k = key(r)
                if sums[k] == nil { order.append(k) }
                sums[k, default: (0, 0)].0 += r.7
                sums[k, default: (0, 0)].1 += 1
            }
            return order.sorted { sums[$0]!.0 > sums[$1]!.0 }.map {
                ["key": $0.lowercased(), "label": label($0), "spend_usd": sums[$0]!.0, "requests": sums[$0]!.1] as JSON
            }
        }
        let requests: [JSON] = rows.enumerated().map { i, r in
            var j: JSON = ["id": "w_\(i)", "title": r.0, "project": r.1, "type": r.2, "type_label": labels[r.2] ?? "", "type_source": "planner",
                           "state": r.4 == nil ? "in_progress" : "delivered", "started_at": r.3 + "T10:00:00Z",
                           "lead_time_sec": r.5 * 3600, "owner_sec": r.6 * 60, "agent_sec": r.5 * 1500, "spend_usd": r.7,
                           "est_low_usd": r.8, "est_high_usd": r.9, "pr_merged": r.11]
            if let d = r.4 { j["delivered_at"] = d + "T16:00:00Z" }
            if r.10 > 0 { j["pr_number"] = r.10; j["pr_url"] = "https://github.com/example/app/pull/\(r.10)" }
            return j
        }
        let rework = total * 0.103
        let planning = total * 0.13, checking = total * 0.15
        let building = total - planning - checking - rework
        func stages(_ p: Double, _ a: Double, _ b: Double, _ c: Double, _ w: Double) -> JSON {
            ["planning_sec": p * 3600, "awaiting_approval_sec": a * 3600, "building_sec": b * 3600, "checking_sec": c * 3600, "waiting_on_you_sec": w * 3600]
        }
        let timeByType: [JSON] = [
            ["key": "feature", "label": "New feature", "requests": 4, "avg_lead_time_sec": 115.0 * 3600, "stages": stages(9, 6, 70, 16, 14)],
            ["key": "improvement", "label": "Improvement", "requests": 1, "avg_lead_time_sec": 52.0 * 3600, "stages": stages(5, 4, 30, 8, 5)],
            ["key": "fix", "label": "Fix", "requests": 2, "avg_lead_time_sec": 17.5 * 3600, "stages": stages(2, 1.5, 9, 3, 2)],
            ["key": "maintenance", "label": "Maintenance", "requests": 2, "avg_lead_time_sec": 48.5 * 3600, "stages": stages(3, 2, 28, 7, 8.5)],
            ["key": "investigation", "label": "Investigation", "requests": 1, "avg_lead_time_sec": 22.0 * 3600, "stages": stages(5, 0.5, 8, 1, 7.5)],
        ]
        let weekly: [JSON] = [
            ("2026-10-05", 1, 46.2, 41), ("2026-10-12", 1, 11.4, 19), ("2026-10-19", 1, 88.1, 118), ("2026-10-26", 0, 0, 0),
            ("2026-11-02", 1, 39.7, 52), ("2026-11-09", 3, 73.0, 88), ("2026-11-16", 1, 131.6, 214), ("2026-11-23", 0, 0, 0),
            ("2026-11-30", 1, 9.8, 16), ("2026-12-07", 1, 62.4, 88), ("2026-12-14", 0, 24.5, 0),
        ].map { ["week_start": $0.0, "delivered": $0.1, "spend_usd": $0.2, "avg_lead_time_sec": Double($0.3) * 3600] }
        return [
            "period": "quarter", "from": "2026-10-01", "to": "2026-12-31", "previous_from": "2026-07-01", "previous_to": "2026-09-30",
            "headline": [
                "delivered": ["value": 9, "previous": 7], "cancelled": ["value": 0, "previous": 1], "in_progress": ["value": 1, "previous": 2],
                "spend_usd": ["value": total, "previous": 322.4], "cost_per_delivered_usd": ["value": total / 9, "previous": 46.06],
                "avg_lead_time_sec": ["value": 79.0 * 3600, "previous": 96.0 * 3600], "owner_sec": ["value": 377 * 60, "previous": 340 * 60],
                "agent_sec": ["value": 5000.0 * 3600 / 60, "previous": 3100.0 * 3600 / 60],
                "agent_hours_per_owner_hour": ["value": 13.3, "previous": 9.1], "waiting_on_you_sec": ["value": 37.0 * 3600, "previous": 31.0 * 3600],
            ] as JSON,
            "budget": ["month_spend_usd": 96.7, "month_projection_usd": 214.0, "month_budget_usd": 250.0] as JSON,
            "spend_by_project": spend(by: { $0.1 }, label: { $0 }),
            "spend_by_type": spend(by: { $0.2 }, label: { labels[$0] ?? $0 }),
            "spend_by_stage": [
                ["key": "planning", "label": "Planning", "spend_usd": planning], ["key": "building", "label": "Building", "spend_usd": building],
                ["key": "checking", "label": "Checking", "spend_usd": checking], ["key": "rework", "label": "Redoing work", "spend_usd": rework],
            ] as [JSON],
            "rework": ["spend_usd": rework, "share_pct": 10.3] as JSON,
            "time_by_type": timeByType, "weekly": weekly,
            "predictability": ["estimated": 9, "within": 6, "over": 2, "under": 1, "first_try_pct": 81.0, "merged_pct": 78.0] as JSON,
            "requests": requests,
            "notes": ["Time by stage is only known for requests run since the request log recorded it.",
                      "Your time counts what you typed and the minutes a request page was on screen."],
        ]
    }
}
