import AgentKit
import Foundation

/// A fortnight of hours for the Analytics window's preview pages (Snapshot's "fixture:analytics", preview builds only): what
/// GET /v1/analytics returns, made up so the window draws without a daemon. Explore answers come from ExploreFixture and the
/// business report from `businessReport`.
extension SnapshotFixture {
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
}
