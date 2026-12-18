import AgentKit
import Foundation

/// A request with graded pieces, reviews and questions, for the page id "fixture:request" of Snapshot (preview
/// builds only). It lets the pieces board, the review findings and the Questions section be looked at without a
/// daemon, a logged-in agent or real work.
@MainActor
enum SnapshotFixture {
    static let workID = "fixture-request"

    static func load(into c: WorkController) {
        let fact = { (id: String, cat: String, level: Int, by: String, why: String) -> JSON in
            ["id": id, "category": cat, "level": level, "set_by": by, by == "code" ? "reason" : "evidence": why]
        }
        let cats: [JSON] = [
            ["id": "ambiguity", "score": 2, "yes": ["small_choices_only"], "code": []],
            ["id": "blast_radius", "score": 3, "yes": [], "code": ["touches_shared_code"]],
            ["id": "security", "score": 4, "yes": ["touches_auth_or_permissions"], "code": []],
            ["id": "external_impact", "score": 3, "yes": ["changes_public_api_or_cli"], "code": []],
            ["id": "cost", "score": 1, "yes": [], "code": []],
            ["id": "latency", "score": 1, "yes": [], "code": []],
            ["id": "novelty", "score": 2, "yes": ["variation_of_existing_pattern"], "code": []],
            ["id": "verifiability", "score": 2, "yes": ["needs_new_tests"], "code": []],
        ]
        let facts: [JSON] = [
            fact("touches_auth_or_permissions", "security", 4, "planner", "adds a permission check in internal/auth/session.go"),
            fact("touches_shared_code", "blast_radius", 3, "code", "the scope reaches 4 files in 2 areas"),
            fact("changes_public_api_or_cli", "external_impact", 3, "planner", "adds POST /v1/login"),
            fact("small_choices_only", "ambiguity", 2, "planner", "the plan names every file"),
        ]
        func piece(_ id: String, _ title: String, _ status: String, grade: Int, extra: JSON = [:]) -> JSON {
            var p: JSON = [
                "id": id, "title": title, "kind": "backend", "status": status, "grade": grade, "tier": grade,
                "model": "claude-sonnet-4-5", "effort": "high", "depends_on": [] as [String], "est_low_micros": 400_000, "est_high_micros": 1_320_000,
                "cost_micros": 610_000, "review_round": 0, "rejections": 0,
                "grade_detail": ["final": grade, "floor": 3, "risk": grade >= 4 ? "high" : "medium", "context": "medium", "categories": cats, "facts": facts] as JSON,
                "assignment": ["tier": grade, "model": "claude-sonnet-4-5", "effort": "high",
                               "reason": "Level \(grade): Sonnet 4.5 is the cheapest builder at this level that can run."] as JSON,
            ]
            for (k, v) in extra { p[k] = v }
            return p
        }
        let review: JSON = [
            "round": 2, "verdict": "changes_requested", "summary": "The login works, but two things need fixing before it can merge.",
            "findings": [
                ["severity": "blocker", "file": "internal/auth/session.go", "line": 88, "what": "The token is compared with ==, which leaks timing.", "fix": "Use subtle.ConstantTimeCompare."],
                ["severity": "major", "file": "internal/daemon/api_login.go", "line": 41, "what": "A wrong password returns 500 instead of 401.", "fix": "Map ErrBadPassword to 401."],
                ["severity": "minor", "file": "internal/auth/session.go", "line": 12, "what": "The comment on Session is out of date.", "fix": "Update it."],
            ] as [JSON],
        ]
        let pieces: [JSON] = [
            piece("login", "Login endpoint", "reviewing", grade: 4, extra: ["review_round": 2, "rejections": 1, "review": review]),
            piece("ui", "Login screen", "verifying", grade: 3, extra: ["review_round": 1, "review": ["round": 1, "verdict": "changes_requested", "summary": "Accepted by the planner with a reason.",
                "findings": [["severity": "minor", "file": "Sources/Login.swift", "line": 20, "what": "The button label is not localised.", "fix": "Use the string table."]] as [JSON]] as JSON]),
            piece("docs", "Docs for login", "merged", grade: 2, extra: ["review_round": 1, "review": ["round": 1, "verdict": "approved", "findings": [] as [JSON]] as JSON]),
            ["id": "old", "title": "An older piece", "kind": "docs", "status": "merged", "grade": 3, "tier": 3, "grade_detail": ["final": 3] as JSON,
             "model": "claude-haiku-4-5", "effort": "low", "depends_on": [] as [String]] as JSON,
        ]
        let detail: JSON = [
            "work": ["id": workID, "title": "Add login", "repo": "storefront", "base": "main", "objective": "Let people sign in with a password.", "shape": "build",
                     "autonomy": 5, "phase": "implementing", "plan_version": 1, "approved_version": 1, "created_at": "2026-12-18T09:00:00Z", "updated_at": "2026-12-18T10:30:00Z"] as JSON,
            "policy": ["level": 5, "name": "Balanced"] as JSON,
            "plan": ["version": 1, "body": "Add a login endpoint and screen.", "state": "current", "created_at": "2026-12-18T09:05:00Z"] as JSON,
            "open_items": [] as [JSON], "needs_you": 0, "open_consults": [] as [JSON], "sessions": [] as [JSON],
            "cost": ["cost": "1.83", "cost_micros": 1_830_000, "lower_bound": false] as JSON,
            "graph": ["plan_grade": 4, "est_low_micros": 1_200_000, "est_high_micros": 3_900_000, "pieces": pieces] as JSON, "plan_grade": 4,
            "deliverables": [] as [JSON],
        ]
        let entries: [JSON] = [
            ["id": 1, "kind": "piece_accepted", "from_role": "manager", "to_role": "owner", "title": "Piece ui accepted although the review asked for changes", "body": "",
             "data": ["piece": "ui", "waived": true, "waive_reason": "The label is localised in a later piece, so I accept it as it is.", "review_round": 1] as JSON],
            ["id": 2, "kind": "review", "from_role": "reviewer", "to_role": "manager", "title": "Review of the whole change, round 1: changes_requested", "body": "",
             "data": ["piece": "", "integration": true, "round": 1, "verdict": "changes_requested", "summary": "The pieces fit together, but the login screen does not call the new endpoint yet.",
                      "findings": [["severity": "major", "file": "Sources/Login.swift", "line": 55, "what": "The screen still posts to /v1/session.", "fix": "Post to /v1/login."]] as [JSON]] as JSON],
        ]
        let questions: JSON = [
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
        c.seed(detail: detail, entries: entries, questions: questions)
    }
}
