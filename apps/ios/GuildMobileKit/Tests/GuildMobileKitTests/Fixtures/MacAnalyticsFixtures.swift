import AgentKit
import Foundation

/// The Mac's own Analytics fixtures (apps/mac/Sources/Guild: AnalyticsFixture, BusinessReportFixture,
/// DeliveryReportFixture, BugsFixture's quality report and SnapshotFixture's questions), copied here as the bodies a Mac
/// replies with, since the phone's tests can't import the Mac app. Explore answers come from AgentKit's ExploreFixture.
enum MacFixtures {
    /// The commission the quality report and the questions name.
    static let workID = "fixture-request"

    static var analyticsReport: JSON {
        let days: [JSON] = (1...14).map { d in
            let weekend = d % 7 == 6 || d % 7 == 0
            return ["day": String(format: "2026-12-%02d", d),
                    "typed_sec": weekend ? 1_200 : 5_400 + d * 300, "viewed_sec": weekend ? 900 : 7_200 + d * 120,
                    "agent_sec": weekend ? 3_600 : 14_400 + d * 900, "meeting_sec": weekend ? 0 : 3_600]
        }
        func sum(_ key: String) -> Int { days.reduce(0) { $0 + Int($1.int(key) ?? 0) } }
        let repos: [JSON] = [
            ["repo": "billing", "typed_sec": 36_000, "viewed_sec": 41_000, "agent_sec": 98_000, "meeting_sec": 7_200],
            ["repo": "customer-portal", "typed_sec": 22_000, "viewed_sec": 30_500, "agent_sec": 61_000, "meeting_sec": 3_600],
            ["repo": "data-pipeline", "typed_sec": 14_500, "viewed_sec": 18_000, "agent_sec": 52_000, "meeting_sec": 0],
            ["repo": "", "typed_sec": 3_000, "viewed_sec": 2_000, "agent_sec": 0, "meeting_sec": 25_200],
        ]
        let csv = "day,typed,viewed,agents,meetings\n" + days.map {
            "\($0.str("day")),\($0.str("typed_sec")),\($0.str("viewed_sec")),\($0.str("agent_sec")),\($0.str("meeting_sec"))"
        }.joined(separator: "\n") + "\n"
        return [
            "from": "2026-12-01T00:00:00Z", "to": "2027-01-01T00:00:00Z",
            "overview": ["typed_sec": sum("typed_sec"), "viewed_sec": sum("viewed_sec"), "agent_sec": sum("agent_sec"),
                         "meeting_sec": sum("meeting_sec"), "history_sec": 0, "out_of_office_sec": 28_800, "worked_out_of_office_sec": 2_700,
                         "prompts": 412, "tool_calls": 5_830],
            "time": days,
            "repos": repos,
            "categories": [
                ["category": "Deep work", "work_sec": 86_000, "meeting_sec": 0, "ooo_sec": 0, "total_sec": 86_000],
                ["category": "Customers", "work_sec": 9_000, "meeting_sec": 18_000, "ooo_sec": 0, "total_sec": 27_000],
                ["category": "Holiday", "work_sec": 2_700, "meeting_sec": 0, "ooo_sec": 28_800, "total_sec": 31_500],
            ],
            "branches": [
                ["repo": "billing", "branch": "weekly-summary-email", "typed_sec": 9_000, "viewed_sec": 12_000, "agent_sec": 31_000],
                ["repo": "customer-portal", "branch": "fix-login-timeout", "typed_sec": 2_400, "viewed_sec": 3_000, "agent_sec": 8_800],
                ["repo": "data-pipeline", "branch": "clean-up-old-reports", "typed_sec": 4_100, "viewed_sec": 5_200, "agent_sec": 17_500],
            ],
            "pull_requests": [
                ["repo": "billing", "number": 241, "title": "Weekly summary email", "state": "OPEN", "review": "REVIEW_REQUIRED", "ci": "passing",
                 "additions": 412, "deletions": 38, "changed_files": 9, "typed_sec": 9_000, "viewed_sec": 12_000, "agent_sec": 31_000],
                ["repo": "customer-portal", "number": 238, "title": "Fix login timeout", "state": "MERGED", "review": "APPROVED", "ci": "passing",
                 "additions": 61, "deletions": 12, "changed_files": 3, "typed_sec": 2_400, "viewed_sec": 3_000, "agent_sec": 8_800],
                ["repo": "data-pipeline", "number": 236, "title": "Nightly sync rewrite", "state": "OPEN", "draft": true, "ci": "failing",
                 "additions": 1_204, "deletions": 880, "changed_files": 27, "typed_sec": 4_100, "viewed_sec": 5_200, "agent_sec": 17_500],
            ],
            "sessions": [
                ["session_id": "a1b2c3d4e5", "repo": "billing", "tool": "claude", "agent_sec": 31_000, "typed_sec": 9_000, "viewed_sec": 12_000],
                ["session_id": "f6a7b8c9d0", "repo": "data-pipeline", "tool": "claude", "agent_sec": 17_500, "typed_sec": 4_100, "viewed_sec": 5_200],
                ["session_id": "0e1f2a3b4c", "repo": "customer-portal", "tool": "grok", "agent_sec": 8_800, "typed_sec": 2_400, "viewed_sec": 3_000],
            ],
            "spend": [
                "tools": [
                    ["tool": "claude", "spend": "318.40", "total_tokens": 41_200_000, "spend_budget": 500, "token_budget": 80_000_000],
                    ["tool": "grok", "spend": "42.10", "total_tokens": 6_900_000],
                ],
                "note": "Spend is estimated from token use at list prices.",
            ],
            "hours": (0..<24).map { h -> JSON in
                let work = (9...18).contains(h) ? 1 : 0
                return ["hour": h, "typed_sec": work * (2_400 + h * 60), "viewed_sec": work * 3_000 + 300, "agent_sec": work * 7_200 + (h % 6) * 600]
            },
            "weekdays": ["Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"].enumerated().map { i, name -> JSON in
                let weekend = i >= 5
                return ["weekday": (i + 1) % 7, "name": name, "typed_sec": weekend ? 1_200 : 14_000 + i * 900,
                        "viewed_sec": weekend ? 900 : 16_000 + i * 400, "agent_sec": weekend ? 3_600 : 40_000 + i * 2_000]
            },
            "hours_csv": csv,
            "history": false,
            "idle_min": 5,
        ]
    }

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
            "notes": ["Time by stage is only known for jobs run since the job log recorded it.",
                      "Your time counts what you typed and the minutes a job page was on screen."],
        ]
    }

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
             ["Taking longer than most similar jobs (12 days so far)"]),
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
            "notes": ["Expected finish dates come from how long similar delivered jobs took; they need at least 3 delivered jobs to learn from."],
        ]
    }

    static var qualityReport: JSON {
        func spread(_ count: Int, _ median: Double, _ p90: Double) -> JSON { ["count": count, "median_sec": median, "p90_sec": p90] }
        let none: JSON = ["count": 0, "median_sec": NSNull(), "p90_sec": NSNull()]
        func group(_ value: String, _ bugs: Int, _ fixed: Int, _ cost: Double) -> JSON { ["value": value, "bugs": bugs, "fixed": fixed, "fix_cost_usd": cost] }
        func breakdown(_ key: String, _ label: String, _ groups: [JSON]) -> JSON { ["key": key, "label": label, "groups": groups] }
        let hour = 3600.0, day = 86_400.0
        return [
            "period": "month", "from": "2026-12-01", "to": "2026-12-31",
            "counts": ["found": 9, "fixed": 5, "fixed_in_window": 4, "fixing": 1, "awaiting_deploy": 1, "open": 2, "wont_fix": 1, "duplicate": 0, "reopens": 1, "reopened_bugs": 1,
                       "merged_commissions": 12, "commissions_with_bugs": 4, "bugs_in_merged": 9, "changed_lines": 7400,
                       "fix_rate_pct": 55.6, "reopen_rate_pct": 11.1, "escape_rate_pct": 33.3,
                       "bugs_per_merged_commission": 0.75, "bugs_per_thousand_lines": 1.2] as JSON,
            "times": ["merge_to_found": spread(9, 2 * day, 9 * day), "found_to_fix_started": spread(6, 5 * hour, 2 * day),
                      "found_to_fixed": spread(5, 1.5 * day, 4 * day), "merge_to_deployed": spread(2, 2 * hour, 5 * hour),
                      "in_status": [["status": "open", "label": "Waiting to be fixed", "count": 9, "median_sec": 5 * hour, "p90_sec": 2 * day] as JSON,
                                    ["status": "fixing", "label": "Being fixed", "count": 6, "median_sec": 20 * hour, "p90_sec": 3 * day] as JSON]] as JSON,
            "cost": ["total_usd": 38.4, "median_usd": 6.2, "bugs_with_fix": 5, "feature_cost_usd": 412.0, "fix_share_pct": 9.3] as JSON,
            "triage": ["triaged": 8, "failed": 1, "kind_compared": 6, "kind_agreed": 5, "kind_agreement_pct": 83.3,
                       "severity_compared": 6, "severity_agreed": 4, "severity_agreement_pct": 66.7,
                       "category_compared": 5, "category_agreed": 4, "category_agreement_pct": 80.0,
                       "impact_compared": 5, "impact_agreed": 4, "impact_agreement_pct": 80.0] as JSON,
            "breakdowns": [
                breakdown("severity", "How serious", [group("Critical", 1, 1, 14.2), group("High", 2, 1, 9.8), group("Medium", 4, 2, 11.0), group("Low", 2, 1, 3.4)]),
                breakdown("source", "Where it was reported", [group("owner", 7, 4, 33.0), group("github_issue", 2, 1, 5.4)]),
                breakdown("project", "Project", [group("Storefront", 6, 4, 30.1), group("Billing", 3, 1, 8.3)]),
                breakdown("fix_kind", "How it was fixed", [group("errand", 6, 4, 22.4), group("commission", 1, 1, 16.0)]),
                breakdown("category", "Kind of bug", [group("User-facing", 5, 3, 20.1), group("Deployment", 1, 0, 0), group("Security", 1, 1, 5.0),
                                                      group("Performance", 1, 1, 13.3)]),
                breakdown("impact", "Who it hits", [group("One person", 2, 1, 6.0), group("Some people", 4, 3, 22.0), group("Everyone", 2, 1, 10.4)]),
            ] as [JSON],
            "by_category": [
                ["category": "user_facing", "label": "User-facing", "found": 5, "fixed": 3, "open": 2,
                 "found_to_fixed": spread(3, 1.2 * day, 3 * day), "severities": [group("High", 1, 1, 9.8), group("Medium", 2, 1, 11.0)]] as JSON,
                ["category": "deployment", "label": "Deployment", "found": 1, "fixed": 0, "open": 1,
                 "found_to_fixed": none, "severities": [group("High", 1, 0, 0)]] as JSON,
                ["category": "security", "label": "Security", "found": 1, "fixed": 1, "open": 0,
                 "found_to_fixed": spread(1, 0.5 * day, 0.5 * day), "severities": [group("Critical", 1, 1, 14.2)]] as JSON,
            ] as [JSON],
            "weekly": [["week_start": "2026-12-01", "found": 2, "fixed": 1], ["week_start": "2026-12-08", "found": 4, "fixed": 2],
                       ["week_start": "2026-12-15", "found": 3, "fixed": 2]] as [JSON],
            "top_commissions": [["work_id": workID, "title": "Add a login page with lockout", "project": "Storefront", "bugs": 4, "open": 2, "fix_cost_usd": 21.5] as JSON,
                                ["work_id": "fx-4", "title": "Export invoices as CSV", "project": "Billing", "bugs": 3, "open": 0, "fix_cost_usd": 8.3] as JSON],
            "pr_flow": ["done_to_draft_ready": spread(11, 25 * 60, 2 * hour), "draft_ready_to_ready": spread(10, 3 * hour, day),
                        "ready_to_merged": spread(9, hour, 6 * hour), "merge_wait": none,
                        "commissions_with_ci": 11, "ci_failures": 7, "ci_failures_per_commission": 0.6,
                        "auto_mend": ["runs": 5, "judged": 4, "succeeded": 3, "success_pct": 75.0] as JSON,
                        "manual_mend": ["runs": 1, "judged": 0, "succeeded": 0] as JSON,
                        "merged": 12, "not_merged": 1, "not_merged_pct": 7.7] as JSON,
            "notes": ["Pull requests merged before bugs were tracked are not counted."],
        ]
    }

    static var questions: JSON {
        return [
            "questions": [
                ["id": 31, "work_id": workID, "work_title": "Add login", "piece": "login", "asker_role": "builder", "asker_model": "claude-sonnet-4-5",
                 "question": "Should a wrong password lock the account after five tries?", "context": "I am writing the login handler and the plan does not say.",
                 "asked_at": "2026-12-18T10:10:00Z", "status": "with_owner", "went_to_owner": true, "disposition": "ask", "wait_seconds": 0],
                ["id": 30, "work_id": workID, "work_title": "Add login", "piece": "login", "asker_role": "reviewer", "asker_model": "claude-sonnet-4-5",
                 "question": "Is plain-text logging of the username allowed?", "asked_at": "2026-12-18T10:05:00Z", "status": "answered", "answer": "Yes, usernames are not secret.",
                 "went_to_owner": false, "disposition": "inform", "wait_seconds": 45],
                ["id": 29, "work_id": workID, "work_title": "Add login", "piece": "ui", "asker_role": "builder", "asker_model": "claude-sonnet-4-5",
                 "question": "Which file holds the sign-in button style?", "asked_at": "2026-12-18T10:01:00Z", "status": "answered", "answer": "Sources/Login.swift, the loginButton style.",
                 "went_to_owner": false, "disposition": "decide", "wait_seconds": 20],
            ] as [JSON],
            "summary": ["asked": 3, "answered_alone": 1, "answered_and_told": 1, "sent_to_owner": 1, "waiting": 1, "median_wait_seconds": 32.0] as JSON,
        ]
    }

    /// What Explore can ask about: two datasets, each with its dimensions and measures.
    static var schema: JSON {
        ["datasets": [
            ["key": "activity", "label": "Activity", "about": "What you and the agents did, minute by minute.",
             "dims": [["key": "day", "label": "Day"], ["key": "repo", "label": "Project"], ["key": "model", "label": "Model"],
                      ["key": "session", "label": "Errand"]],
             "measures": [["key": "active_sec", "label": "Active time", "unit": "sec"], ["key": "cost", "label": "Spend", "unit": "usd"],
                          ["key": "prompts", "label": "Prompts", "unit": "count"]]] as JSON,
            ["key": "git", "label": "Git", "about": "Commits, pull requests and reviews.",
             "dims": [["key": "kind", "label": "Kind"], ["key": "repo", "label": "Project"]],
             "measures": [["key": "commits", "label": "Commits", "unit": "count"]]] as JSON,
        ] as [JSON]]
    }
}
