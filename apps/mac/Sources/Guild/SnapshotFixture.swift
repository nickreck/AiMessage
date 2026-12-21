import AgentKit
import Foundation

/// A request with graded pieces, reviews and questions, for the page id "fixture:request" of Snapshot (preview
/// builds only). It lets the pieces board, the review findings and the Questions section be looked at without a
/// daemon, a logged-in agent or real work.
@MainActor
enum SnapshotFixture {
    static let workID = "fixture-request"

    /// Preview builds only: the Home box starts in Task mode (GUILD_SNAPSHOT_MODE=quick).
    static var startsQuick: Bool {
        Bundle.main.bundleURL.lastPathComponent.contains("Preview") && ProcessInfo.processInfo.environment["GUILD_SNAPSHOT_MODE"] == "quick"
    }

    /// True while the snapshot hook draws a page that would otherwise ask the daemon (preview builds only).
    static var useFixtures = false
    /// True while the snapshot hook wants every collapsible section open.
    static var openAll = false
    /// True while the snapshot hook wants the planner chat drawer open ("fixture:chat").
    static var openChat = false
    /// The page of the request the snapshot hook wants shown ("fixture:request:master", "fixture:request:login", "fixture:request:pr").
    static var page = WorkPage.overview
    /// True while the snapshot hook draws the Quality or Forecasts tab for a period with nothing in it ("fixture:analytics:quality:empty").
    static var emptyPeriod = false
    /// The pieces of the fixture request, for "fixture:request:<piece>".
    static let pieceIDs = ["login", "ui", "docs", "old"]

    /// Preview snapshots of the whole window (GUILD_SNAPSHOT_LIST=1): requests, quick fixes and projects that stand in for the
    /// daemon's lists, so the request list has something to show. nil otherwise.
    static var shellWorks: [WorkItem]?
    static var shellFast: [FastLaneItem]?
    static var shellProjects: [JSON]?

    /// An ISO time this long before now, so the list's times read the same whenever the snapshot is taken.
    private static func ago(_ seconds: Double) -> String {
        ISO8601DateFormatter().string(from: Date().addingTimeInterval(-seconds))
    }

    static func makeShellProjects() -> [JSON] {
        [["name": "web", "title": "Storefront", "path": "/tmp/web"], ["name": "api", "title": "", "path": "/tmp/api"]]
    }

    static func makeShellFast() -> [FastLaneItem] {
        [FastLaneItem(id: "fx-q1", name: "Fix the typo on the pricing page", project: "web", status: "working", exited: false, updatedAt: ago(40 * 60)),
         FastLaneItem(id: "fx-q2", name: "Make the logo link home", project: "web", status: "waiting", exited: true, updatedAt: ago(30 * 3600))]
    }

    static func makeShellWorks() -> [WorkItem] {
        func w(_ id: String, _ title: String, _ phase: String, needs: Int = 0, at: Double, pieces: (Int, Int)? = nil, repo: String = "web", closed: Bool = false) -> JSON {
            var j: JSON = ["id": id, "title": title, "repo": repo, "phase": phase, "needs_you": needs, "closed": closed,
                           "created_at": ago(at + 3600), "updated_at": ago(at), "manager_status": "working"]
            if let pieces { j["pieces_total"] = pieces.1; j["pieces_done"] = pieces.0 }
            return j
        }
        let min = 60.0, hour = 3600.0, day = 86400.0
        let list: [JSON] = [
            w("fx-2", "Speed up the search results", "implementing", at: 8 * min, pieces: (4, 5), repo: "api"),
            w(workID, "Add a login page with lockout", "implementing", needs: 1, at: 25 * min, pieces: (2, 4)),
            w("fx-3", "Dark mode for settings", "planning", at: 55 * min),
            w("fx-5", "Rename the Team page", "awaiting_approval", needs: 2, at: 3 * hour),
            w("fx-4", "Export invoices as CSV", "verifying", at: 5 * hour, pieces: (3, 3), repo: "api"),
            w("fx-6", "Fix the broken footer link", "done", at: 1.2 * day),
            w("fx-7", "Add a refund button to orders", "done", at: 3 * day, repo: "api"),
            w("fx-8", "Try a new checkout flow", "cancelled", at: 4 * day, closed: true),
            w("fx-9", "Update the privacy page text", "done", at: 9 * day),
        ]
        return list.compactMap(WorkItem.init)
    }

    /// What the live box shows: a planner thinking, and the tool it is running.
    static var live: LiveSnapshot {
        LiveSnapshot(thinking: "The review says the token is compared with ==, which leaks timing. I should send the same builder back with the exact fix, "
                     + "then check that the login screen posts to the new endpoint before I accept the task. Let me look at how the session code compares tokens first.",
                     doing: "Reading internal/auth/session.go", last: "Searching for ConstantTimeCompare", working: true)
    }

    /// The planner conversation: your message, its reply, an open question, a decision and a plan update.
    static var chat: JSON {
        func item(_ id: Int, _ at: String, _ from: String, _ kind: String, _ text: String, title: String = "", extra: JSON = [:]) -> JSON {
            var j: JSON = ["id": id, "at": at, "from": from, "kind": kind, "text": text]
            if !title.isEmpty { j["title"] = title }
            for (k, v) in extra { j[k] = v }
            return j
        }
        let lock: [JSON] = [["question": "How long should a wrong password lock the account?", "header": "Lockout", "multi_select": false,
                             "options": [["label": "5 minutes", "description": "Short, hard to abuse."], ["label": "30 minutes", "description": "Slower for an attacker."],
                                         ["label": "Until reset by email", "description": "Safest, most support."]] as [JSON]] as JSON]
        return ["unread": 2, "last_read": 3, "messages": [
            item(1, "2026-12-18T09:40:00Z", "you", "message", "Please also lock the account after five wrong passwords."),
            item(2, "2026-12-18T09:41:00Z", "planner", "reply", "Good call. I added a lockout to the plan as version 2. It touches the login endpoint and its tests, so I am sending that task back with the change."),
            item(3, "2026-12-18T09:41:30Z", "planner", "update", "", title: "Plan updated to version 2: lock the account after five wrong passwords"),
            item(4, "2026-12-18T10:20:00Z", "planner", "update", "Skipped the ten-minute cool-down: five tries are enough for now.", title: "Decision: no cool-down between tries"),
            item(5, "2026-12-18T10:21:00Z", "planner", "question", "The plan does not say how long a lockout lasts.", title: "Lockout length",
                 extra: ["question_id": 41, "open": true, "questions": lock]),
        ] as [JSON]]
    }

    /// Which part of the Rubrics pane the snapshot "settings:rubrics-review" and "settings:rubrics-questions" draw.
    static var rubricSection: RubricSection = .grading

    /// A grading rubric for the Rubrics pane: the shipped shape with a customized Security category and one added category.
    static func gradingRubric(customized: Bool) -> JSON {
        func cat(_ id: String, _ label: String, _ desc: String, _ w: Double, _ facts: [(String, String, Int)]) -> JSON {
            ["id": id, "label": label, "description": desc, "weight": w, "facts": facts.map { ["id": $0.0, "question": $0.1, "level": $0.2] as JSON }]
        }
        var cats: [JSON] = [
            cat("ambiguity", "How unclear", "Fully specified or still contested", 0.2, [("small_choices_only", "Only small choices are left open", 2), ("design_choices_remain", "A real design choice is still open", 4)]),
            cat("blast_radius", "How much it touches", "One file or the whole system", 0.15, [("several_files", "Changes several files", 2), ("touches_shared_code", "Touches code other tasks depend on", 3), ("spans_layers", "Spans several layers", 4)]),
            cat("security", "Security", "Nothing sensitive or secrets, permissions and limits", 0.15,
                [("handles_untrusted_input", "Parses or acts on input from users, files, the network or agents", 3), ("touches_auth_or_permissions", "Changes who may sign in or what they may do", 4)]
                + (customized ? [("calls_the_production_database", "Reads or writes the production database", 5)] : [])),
            cat("external_impact", "Outside effects", "Internal only or public contracts and things that cannot be undone", 0.1, [("changes_public_api_or_cli", "Changes a public API or command", 3), ("irreversible_or_publishes_outside", "Publishes something or cannot be undone", 5)]),
        ]
        if customized { cats.append(cat("accessibility", "Accessibility", "Affects people using assistive tools", 0.1, [("changes_keyboard_or_screen_reader_behaviour", "Changes keyboard or screen reader behaviour", 4)])) }
        return ["categories": cats,
                "floors": [["category": "security", "at_least": 5, "grade": 4], ["category": "security", "at_least": 4, "grade": 3]] as [JSON],
                "risk": ["high": [["category": "security", "at_least": 4]] as [JSON], "medium": [["category": "security", "at_least": 3], ["category": "external_impact", "at_least": 3]] as [JSON]] as JSON,
                "context": ["large": ["rules": [["category": "blast_radius", "at_least": 4]] as [JSON], "scope_entries_over": 8] as JSON,
                            "medium": ["rules": [["category": "blast_radius", "at_least": 3]] as [JSON], "scope_entries_over": 3] as JSON] as JSON,
                "code_facts": ["several_files": "several_files", "touches_shared_code": "touches_shared_code", "spans_layers": "spans_layers", "cross_cutting": "",
                               "shared_code_dependents": 3, "layer_areas": 3, "cross_cutting_areas": 5] as JSON]
    }

    static func questionRubric() -> JSON {
        ["facts": [["id": "changes_acceptance_or_scope", "question": "The answer changes the acceptance criteria or the scope of the work.", "forces_class": "scope", "important": true],
                   ["id": "irreversible_or_external", "question": "The answer leads to something that cannot be undone or that reaches outside the repository.", "forces_class": "risky", "important": true],
                   ["id": "adds_cost", "question": "The answer adds cost.", "important": true],
                   ["id": "owner_preference_only", "question": "It comes down to the owner's preference.", "important": false]] as [JSON],
         "none_rule": ["default_class": "approach", "by_fact": [["fact": "owner_preference_only", "class": "assumption"]] as [JSON]] as JSON]
    }

    /// The routing reply, as GET /v1/work/routing sends it, with a customized table and sensitive paths.
    static var routing: JSON {
        let table: JSON = [
            "1": [["model": "claude-haiku-4-5", "effort": "low"]],
            "2": [["model": "claude-haiku-4-5", "effort": "medium"], ["model": "claude-sonnet-4-5", "effort": "low"]],
            "3": [["model": "claude-sonnet-4-5", "effort": "medium", "kinds": ["ui", "backend"]], ["model": "claude-sonnet-4-5", "effort": "high"]],
            "4": [["model": "claude-opus-4-5", "effort": "medium"]],
            "5": [["model": "claude-opus-4-5", "effort": "high"]],
        ]
        let weights: JSON = ["ambiguity": 0.2, "blast_radius": 0.15, "security": 0.15, "external_impact": 0.1, "cost": 0.05, "latency": 0.05, "novelty": 0.15, "verifiability": 0.15]
        var grade: JSON = [:]
        for g in 1...5 { grade[String(g)] = ["input": 40_000 * g, "output": 8_000 * g, "cache_read": 200_000 * g, "requests": 6 * g] as JSON }
        let estimates: JSON = ["grade": grade, "kind_scale": ["docs": 0.5, "ui": 1, "backend": 1.1, "test": 0.8], "effort_scale": ["low": 0.7, "medium": 1, "high": 1.4],
                               "context_scale": ["small": 0.6, "medium": 1, "large": 1.6], "low_factor": 0.6, "high_factor": 2.0]
        let sensitive: JSON = ["**/auth/**": "touches_auth_or_permissions", ".github/workflows/**": "irreversible_or_publishes_outside",
                               "migrations/**": "changes_stored_data_or_schema", "**/*.env": "handles_secrets"]
        let facts = { (cat: String, rows: [(String, String, Int)]) -> JSON in
            ["id": cat, "facts": rows.map { ["id": $0.0, "question": $0.1, "level": $0.2] as JSON }]
        }
        return ["table": table, "weights": weights, "estimates": estimates, "sensitive_paths": sensitive,
                "defaults": ["table": table, "weights": weights, "estimates": estimates, "sensitive_paths": ["**/auth/**": "touches_auth_or_permissions"]] as JSON,
                "customized": ["table": true, "weights": false, "estimates": false, "sensitive_paths": true, "review_rubric": true, "grading_rubric": true, "question_rubric": false] as JSON,
                "rubric": [facts("ambiguity", [("small_choices_only", "Only small choices are left open", 2), ("design_choice_open", "A real design choice is still open", 4)]),
                           facts("security", [("touches_auth_or_permissions", "Changes who may sign in or what they may do", 4), ("handles_secrets", "Handles secrets or keys", 5)]),
                           facts("external_impact", [("changes_public_api_or_cli", "Changes a public API or command", 3), ("irreversible_or_publishes_outside", "Publishes something or cannot be undone", 5)])] as [JSON],
                "review_rubric": [["id": "tests_pass", "question": "The tests pass", "required": true],
                                  ["id": "matches_plan", "question": "The change does what the plan says and nothing more", "required": true],
                                  ["id": "security", "question": "No secrets or unchecked input", "required": true, "when": "security >= 3"]] as [JSON],
                "review_rubric_default": [["id": "tests_pass", "question": "The tests pass", "required": true]] as [JSON],
                "models": [["model": "claude-haiku-4-5", "tool": "claude", "installed": true, "rate_limited": false, "input_per_mtok": 1.0],
                           ["model": "claude-sonnet-4-5", "tool": "claude", "installed": true, "rate_limited": false, "input_per_mtok": 3.0],
                           ["model": "claude-opus-4-5", "tool": "claude", "installed": true, "rate_limited": false, "input_per_mtok": 5.0]] as [JSON],
                "kinds": ["ui", "backend", "refactor", "test", "docs", "investigation", "infra", "other"], "risks": ["low", "medium", "high"],
                "contexts": ["small", "medium", "large"], "efforts": ["low", "medium", "high", "xhigh", "max"],
                "grading_rubric": gradingRubric(customized: true), "grading_rubric_default": gradingRubric(customized: false),
                "question_rubric": questionRubric(), "question_rubric_default": questionRubric(),
                "decision_classes": ["approach", "assumption", "handoff", "plan_revision", "scope", "risky"]]
    }

    /// GET /v1/skills for the Skills pane: a read-only database skill whose credential is set, and a cloud skill that lacks one.
    static var skills: JSON {
        ["skills": [
            ["id": "prod-db", "name": "Production database", "description": "Query the read replica to check how real data looks before changing a query.",
             "projects": ["api"], "read_only": true, "plugin": true,
             "mcp_servers": ["pg": ["command": "pg-mcp", "args": ["--ro", "--port", "5432"], "env": ["PGPASSWORD": "keychain:DB_PASSWORD"]] as JSON] as JSON,
             "env": ["DB_PASSWORD": "keychain:DB_PASSWORD"], "allow_commands": [] as [String], "risk": ["changes_stored_data_or_schema"],
             "secrets": [["name": "DB_PASSWORD", "ref": "keychain:DB_PASSWORD", "set": true]] as [JSON]] as JSON,
            ["id": "aws", "name": "AWS", "description": "Look at the staging account: logs, queues and deploys.",
             "projects": ["*"], "read_only": false, "plugin": true,
             "mcp_servers": ["aws": ["type": "http", "url": "https://mcp.example.test/aws", "headers": ["Authorization": "keychain:AWS_TOKEN"]] as JSON] as JSON,
             "env": ["AWS_TOKEN": "keychain:AWS_TOKEN", "AWS_REGION_TOKEN": "env:AWS_REGION_TOKEN"], "allow_commands": [] as [String], "risk": [] as [String],
             "secrets": [["name": "AWS_TOKEN", "ref": "keychain:AWS_TOKEN", "set": false], ["name": "AWS_REGION_TOKEN", "ref": "env:AWS_REGION_TOKEN", "set": true]] as [JSON]] as JSON,
            ["id": "design-notes", "name": "Design notes", "description": "The team's writing and design guidelines.",
             "projects": ["web", "api"], "read_only": true, "plugin": true, "mcp_servers": [:] as JSON, "env": [:] as JSON,
             "allow_commands": [] as [String], "risk": [] as [String], "secrets": [] as [JSON]] as JSON,
        ] as [JSON]]
    }

    /// What POST /v1/work/routing/simulate answers for two true facts.
    static var simulation: JSON {
        ["status": "ok", "model": "claude-opus-4-5", "effort": "medium", "tier": 4, "tier_steps": ["Level 4 from the grade"],
         "reason": "Level 4: Opus 4.5 is the cheapest builder at this level that can run.", "est_low_usd": 0.4, "est_high_usd": 1.3,
         "grade": ["final": 4, "risk": "high", "categories": [["id": "security", "score": 4, "yes": ["touches_auth_or_permissions"], "code": []],
                                                             ["id": "external_impact", "score": 3, "yes": ["changes_public_api_or_cli"], "code": []]] as [JSON]] as JSON,
         "candidates": [["model": "claude-opus-4-5", "effort": "medium", "eligible": true, "chosen": true],
                        ["model": "claude-sonnet-4-5", "effort": "high", "eligible": false, "rejected": "below the level"]] as [JSON]]
    }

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
            piece("login", "Login endpoint", "reviewing", grade: 4, extra: ["acceptance": ["POST /v1/login returns a session token", "A wrong password returns 401"], "scope": ["internal/auth/**", "internal/daemon/api_login.go"], "skills": ["prod-db", "aws"], "review_round": 2, "rejections": 1, "review": review, "session": "fx-w"]),
            piece("ui", "Login screen", "verifying", grade: 3, extra: ["review_round": 1, "reviewer_session": "fx-r", "review": ["round": 1, "verdict": "changes_requested", "summary": "Accepted by the planner with a reason.",
                "findings": [["severity": "minor", "file": "Sources/Login.swift", "line": 20, "what": "The button label is not localised.", "fix": "Use the string table."]] as [JSON]] as JSON]),
            piece("docs", "Docs for login", "merged", grade: 2, extra: ["review_round": 1, "review": ["round": 1, "verdict": "approved", "findings": [] as [JSON]] as JSON]),
            ["id": "old", "title": "An older errand", "kind": "docs", "status": "merged", "grade": 3, "tier": 3, "grade_detail": ["final": 3] as JSON,
             "model": "claude-haiku-4-5", "effort": "low", "depends_on": [] as [String]] as JSON,
        ]
        let detail: JSON = [
            "work": ["id": workID, "title": "Add login", "repo": "storefront", "base": "main", "objective": "Let people sign in with a password.", "shape": "build",
                     "autonomy": 5, "phase": "implementing", "manager_session": "fx-m", "planner_model": "opusplan", "plan_version": 1, "approved_version": 1, "created_at": "2026-12-18T09:00:00Z", "updated_at": "2026-12-18T10:30:00Z"] as JSON,
            "policy": ["level": 5, "name": "Balanced"] as JSON,
            "plan": ["version": 1, "body": "Add a login endpoint and screen.", "state": "current", "created_at": "2026-12-18T09:05:00Z"] as JSON,
            "open_items": [] as [JSON], "needs_you": 0, "open_consults": [] as [JSON], "chat_unread": 2,
            "sessions": [["id": "fx-m", "name": "Planner", "role": "manager", "status": "working", "model": "opusplan", "work_id": workID, "mode": "chat"] as JSON,
                         ["id": "fx-w", "name": "Builder", "role": "worker", "status": "working", "model": "claude-sonnet-4-5", "work_id": workID, "mode": "chat"] as JSON,
                         ["id": "fx-r", "name": "Reviewer", "role": "reviewer", "status": "working", "model": "claude-sonnet-4-5", "work_id": workID, "mode": "chat"] as JSON],
            "cost": ["cost": "1.83", "cost_micros": 1_830_000, "lower_bound": false] as JSON,
            "graph": ["plan_grade": 4, "est_low_micros": 1_200_000, "est_high_micros": 3_900_000, "pieces": pieces] as JSON, "plan_grade": 4,
            "deliverables": [["url": "https://github.com/acme/storefront/pull/42", "number": 42, "title": "Add login", "state": "draft"] as JSON],
        ]
        let entries: [JSON] = [
            ["id": 3, "kind": "piece_started", "from_role": "manager", "to_role": "worker", "title": "Login endpoint", "body": "",
             "data": ["piece": "login"] as JSON],
            ["id": 1, "kind": "piece_accepted", "from_role": "manager", "to_role": "owner", "title": "Task ui accepted although the review asked for changes", "body": "",
             "data": ["piece": "ui", "waived": true, "waive_reason": "The label is localised in a later task, so I accept it as it is.", "review_round": 1] as JSON],
            ["id": 2, "kind": "review", "from_role": "reviewer", "to_role": "manager", "title": "Review of the whole change, round 1: changes_requested", "body": "",
             "data": ["piece": "", "integration": true, "round": 1, "verdict": "changes_requested", "summary": "The tasks fit together, but the login screen does not call the new endpoint yet.",
                      "findings": [["severity": "major", "file": "Sources/Login.swift", "line": 55, "what": "The screen still posts to /v1/session.", "fix": "Post to /v1/login."]] as [JSON]] as JSON],
        ]
        c.seed(detail: detail, entries: entries, questions: questions(all: false), chat: chat, pullRequest: pullRequest(variant: pullRequestVariant), bugs: bugs)
    }

    /// The pull request of the request: a draft whose checks fail, with a labelled description, comments and two Mend runs.
    /// Which state of the pull request "fixture:request:pr:<variant>" draws: green, review, merge or stale.
    static var pullRequestVariant = ""

    /// The pull request in one of its states: the default (draft, failing checks), "green" (draft ready), "review" (in review,
    /// Merge offered), "merge" (a merge waiting for GitHub) and "stale" (the last refresh failed).
    static func pullRequest(variant: String) -> JSON {
        var pr = basePullRequest
        let waiting: JSON = ["entry_id": 9, "at": "2026-12-18T11:30:00Z", "state": "BLOCKED", "reason": "A required check has not passed yet."]
        let green: [JSON] = [["name": "build", "state": "passing", "url": "https://github.com/acme/storefront/actions/runs/1"],
                             ["name": "test (ubuntu)", "state": "passing", "url": "https://github.com/acme/storefront/actions/runs/2"],
                             ["name": "lint", "state": "passing"]]
        let finished: JSON = ["session": "fx-w", "auto": true, "fix": "ci", "started_at": "2026-12-18T10:10:00Z", "finished_at": "2026-12-18T10:25:00Z"]
        switch variant {
        case "green":
            pr.overlay(["phase": "draft_ready", "ci": "passing", "checks": green, "merge_state": "CLEAN", "mend_runs": [finished]])
        case "review":
            pr.overlay(["phase": "in_review", "draft": false, "ci": "passing", "checks": green, "merge_state": "CLEAN", "mend_runs": [finished]])
        case "merge":
            pr.overlay(["phase": "in_review", "draft": false, "ci": "pending", "merge_state": "BLOCKED", "merge": waiting, "mend_runs": [finished]])
        case "stale":
            pr.overlay(["error": "gh: HTTP 502"])
        default: break
        }
        return pr
    }

    private static let basePullRequest: JSON = [
        "number": 42, "url": "https://github.com/acme/storefront/pull/42", "title": "Add login with a lockout after five wrong passwords",
        "body": "Adds a login endpoint and screen.\n\n- Wrong passwords return 401\n- Five wrong passwords lock the account for 15 minutes\n\n```\ngo test ./internal/auth\n```",
        "state": "OPEN", "draft": true, "head": "guild/login", "base": "main", "review": "REVIEW_REQUIRED", "ci": "failing", "phase": "pr_open",
        "additions": 412, "deletions": 38, "changed_files": 9, "labels": ["minor", "auth"],
        "head_sha": "9f2c1ab", "merge_state": "UNSTABLE",
        "checks": [["name": "build", "state": "passing", "url": "https://github.com/acme/storefront/actions/runs/1"] as JSON,
                   ["name": "test (ubuntu)", "state": "failing", "url": "https://github.com/acme/storefront/actions/runs/2"] as JSON,
                   ["name": "lint", "state": "pending"] as JSON],
        "comments": [["id": "c1", "author": "ann", "kind": "comment", "body": "Can the lockout time be a setting?", "url": "https://github.com/acme/storefront/pull/42#c1"] as JSON,
                     ["id": "c2", "author": "ben", "kind": "inline", "path": "internal/auth/session.go",
                      "body": "Use `subtle.ConstantTimeCompare` here.", "url": "https://github.com/acme/storefront/pull/42#c2"] as JSON],
        "mend_runs": [["session": "fx-w", "auto": true, "fix": "ci", "model": "claude-sonnet-4-5", "started_at": "2026-12-18T10:10:00Z", "finished_at": "2026-12-18T10:25:00Z"] as JSON,
                      ["session": "fx-r", "auto": false, "fix": "comments", "note": "Keep the lockout time as it is.", "started_at": "2026-12-18T11:00:00Z"] as JSON],
        "polled_at": "2026-12-18T11:05:00Z",
    ]

    /// The questions of the request, or (all) the same plus a few from other requests, as the Analytics tab lists them.
    static func questions(all: Bool) -> JSON {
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
}

private extension Dictionary where Key == String, Value == Any {
    mutating func overlay(_ other: [String: Any]) { merge(other) { _, new in new } }
}
