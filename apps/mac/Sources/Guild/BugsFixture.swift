import AgentKit
import Foundation

/// Bugs and a quality report for the preview pages "fixture:request:bugs" and "fixture:analytics:quality" of Snapshot (preview
/// builds only), so both can be looked at without a daemon.
extension SnapshotFixture {
    /// The commission's bugs, newest first: one deployment bug waiting for its deploy, one still being sorted, one with a
    /// suggestion, one with a suggested commission, one whose sorting failed, one being fixed, one fixed after a reopen (from a
    /// GitHub issue), one closed as a duplicate and one that will not be fixed. Most carry the kind, impact and area triage gave
    /// them, and the owner has changed one.
    static var bugs: JSON {
        func bug(_ id: String, _ title: String, _ description: String, status: String = "open", severity: String = "", source: String = "owner",
                 triage: String = "done", kind: String = "", reason: String = "", extra: JSON = [:]) -> JSON {
            var j: JSON = ["id": id, "work_id": workID, "repo": "storefront", "title": title, "description": description, "status": status,
                           "source": source, "reopen_count": 0, "triage_state": triage, "found_at": "2026-12-17T09:00:00Z",
                           "created_at": "2026-12-17T09:00:00Z", "updated_at": "2026-12-17T09:00:00Z", "events": [] as [JSON]]
            if !severity.isEmpty { j["severity"] = severity; j["suggested_severity"] = severity; j["severity_source"] = "haiku" }
            if !kind.isEmpty { j["triage_kind"] = kind; j["triage_reason"] = reason }
            for (k, v) in extra { j[k] = v }
            return j
        }
        var list: [JSON] = [
            bug("b8", "Deploy leaves the old build running", "After the release the storefront still serves yesterday's build until a restart.",
                status: "awaiting_deploy", severity: "high", kind: "errand", reason: "A workflow step that restarts the service.",
                extra: ["fix_kind": "errand", "fix_session_id": "fx-d", "fix_pr_number": 61,
                        "fix_pr_url": "https://github.com/acme/storefront/pull/61", "deploy_failures": 1,
                        "deploy_run_url": "https://github.com/acme/storefront/actions/runs/88", "deploy_waiting_at": "2026-12-17T12:00:00Z",
                        "deploy_sha": "3f9c2a1"]),
            bug("b7", "", "The cart page shows the price without tax after a coupon is applied, and the total at checkout is higher.",
                triage: "pending"),
            bug("b6", "Coupon total ignores tax", "The cart shows the price without tax after a coupon is applied.", severity: "medium",
                kind: "errand", reason: "One calculation in one file, with a clear fix."),
            bug("b5", "Sign-in locks everyone out after a server restart", "After the server restarts, every sign-in fails until the cache is cleared.",
                severity: "critical", kind: "commission", reason: "It touches the session store and its tests across several files."),
            bug("b4", "Footer link is broken on small screens", "Tapping Contact in the footer does nothing on a phone.", triage: "failed"),
            bug("b3", "Password reset email has the wrong link", "The link opens the home page instead of the reset form.", status: "fixing",
                severity: "high", kind: "errand", reason: "A one-line template fix.",
                extra: ["fix_kind": "errand", "fix_session_id": "fx-w", "fixing_at": "2026-12-17T11:00:00Z"]),
            bug("b2", "Order list is slow with many orders", "The page takes ten seconds with 2,000 orders.", status: "fixed", severity: "low",
                source: "github_issue", kind: "errand", reason: "A missing index.",
                extra: ["issue_number": 12, "issue_url": "https://github.com/acme/storefront/issues/12", "reopen_count": 1,
                        "fix_kind": "errand", "fix_session_id": "fx-q1", "fix_pr_number": 57,
                        "fix_pr_url": "https://github.com/acme/storefront/pull/57", "fixed_at": "2026-12-16T15:00:00Z"]),
            bug("b1", "Cart total is wrong with a coupon", "The same problem as the coupon bug, reported by a customer.", status: "duplicate",
                severity: "medium", kind: "errand", reason: "A small fix.", extra: ["duplicate_of": "b6"]),
            bug("b0", "Checkout button label is cut off", "The label is clipped in German.", status: "wont_fix", severity: "low",
                kind: "errand", reason: "A text change."),
        ]
        let classes: [String: JSON] = [
            "b8": ["category": "deployment", "category_source": "haiku", "suggested_category": "deployment",
                   "impact": "everyone", "impact_source": "haiku", "suggested_impact": "everyone",
                   "area": "Release workflow", "area_source": "haiku", "suggested_area": "Release workflow"],
            "b6": ["category": "user_facing", "category_source": "haiku", "suggested_category": "user_facing",
                   "impact": "some", "impact_source": "haiku", "suggested_impact": "some",
                   "area": "Checkout: coupons", "area_source": "haiku", "suggested_area": "Checkout: coupons"],
            "b5": ["category": "security", "category_source": "owner", "suggested_category": "user_facing",
                   "impact": "everyone", "impact_source": "haiku", "suggested_impact": "everyone",
                   "area": "Sign-in", "area_source": "haiku", "suggested_area": "Sign-in"],
            "b3": ["category": "user_facing", "category_source": "haiku", "suggested_category": "user_facing",
                   "impact": "one", "impact_source": "haiku", "suggested_impact": "one",
                   "area": "Password reset", "area_source": "haiku", "suggested_area": "Password reset"],
            "b2": ["category": "performance", "category_source": "haiku", "suggested_category": "performance",
                   "impact": "some", "impact_source": "haiku", "suggested_impact": "some",
                   "area": "Orders", "area_source": "haiku", "suggested_area": "Orders"],
        ]
        for i in list.indices {
            guard let id = list[i]["id"] as? String, let c = classes[id] else { continue }
            for (k, v) in c { list[i][k] = v }
        }
        return ["bugs": list]
    }

    /// The Quality tab's report, or one for a period with nothing in it ("fixture:analytics:quality:empty"): every rate and
    /// time is null, as the daemon sends it.
    static var qualityReport: JSON {
        if qualityEmpty { return emptyQualityReport }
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

    private static var emptyQualityReport: JSON {
        let none: JSON = ["count": 0, "median_sec": NSNull(), "p90_sec": NSNull()]
        let mend: JSON = ["runs": 0, "judged": 0, "succeeded": 0, "success_pct": NSNull()]
        return [
            "period": "day", "from": "2026-12-19", "to": "2026-12-19",
            "counts": ["found": 0, "fixed": 0, "merged_commissions": 0, "fix_rate_pct": NSNull(), "reopen_rate_pct": NSNull(), "escape_rate_pct": NSNull(),
                       "bugs_per_merged_commission": NSNull(), "bugs_per_thousand_lines": NSNull()] as JSON,
            "times": ["merge_to_found": none, "found_to_fix_started": none, "found_to_fixed": none, "in_status": [] as [JSON]] as JSON,
            "cost": ["total_usd": 0, "median_usd": NSNull(), "bugs_with_fix": 0, "feature_cost_usd": 0, "fix_share_pct": NSNull()] as JSON,
            "triage": ["triaged": 0, "failed": 0, "kind_compared": 0, "kind_agreement_pct": NSNull(), "severity_compared": 0, "severity_agreement_pct": NSNull()] as JSON,
            "breakdowns": [] as [JSON], "weekly": [] as [JSON], "top_commissions": [] as [JSON],
            "pr_flow": ["done_to_draft_ready": none, "draft_ready_to_ready": none, "ready_to_merged": none, "merge_wait": none,
                        "commissions_with_ci": 0, "ci_failures": 0, "ci_failures_per_commission": NSNull(), "auto_mend": mend, "manual_mend": mend,
                        "merged": 0, "not_merged": 0, "not_merged_pct": NSNull()] as JSON,
            "notes": [] as [String],
        ]
    }
}
