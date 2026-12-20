import Foundation

// The business-owner vocabulary of the v2 shell: friendly model names, plain-language activity,
// decisions, deliverables and the New request form. Pure logic only; the views are in Sources/AiMessage.
// Developer terms (session, worker, manager, worktree, branch, ledger) never appear in what these produce.

// MARK: Model names

public enum ModelNames {
    private static let families = ["opus", "sonnet", "haiku", "fable"]

    /// "claude-opus-5-5" reads "Opus 5.5", "claude-sonnet-4-5-20250929" "Sonnet 4.5", "claude-3-5-haiku" "Haiku 3.5",
    /// "opus[1m]" "Opus", "grok-4-fast" "Grok 4 Fast". An empty id reads "the default model".
    public static func friendly(_ id: String) -> String {
        var raw = id.trimmingCharacters(in: .whitespaces).lowercased()
        if raw.isEmpty { return "the default model" }
        if raw == "opusplan" { return "Opus Plan" }
        if let bracket = raw.firstIndex(of: "[") { raw = String(raw[..<bracket]) }
        var tokens = raw.split { $0 == "-" || $0 == "_" || $0 == " " }.map(String.init)
        if tokens.first == "claude" { tokens.removeFirst() }
        tokens.removeAll { $0 == "latest" || $0 == "preview" || ($0.count == 8 && Int($0) != nil) }
        let digits = tokens.filter { Int($0) != nil }
        let words = tokens.filter { Int($0) == nil }
        guard let first = words.first else { return digits.isEmpty ? id : digits.joined(separator: ".") }
        var out = [cap(first)]
        if !digits.isEmpty { out.append(digits.joined(separator: ".")) }
        out += words.dropFirst().map(cap)
        return out.joined(separator: " ")
    }

    private static func cap(_ s: String) -> String { s.prefix(1).uppercased() + s.dropFirst() }

    /// The model family ("opus", "sonnet", "haiku", "fable"), or nil for any other.
    public static func family(_ id: String) -> String? {
        let raw = id.lowercased()
        return families.first { raw.contains($0) }
    }

    /// A short cost hint for the planner picker. The models list carries no prices, so it speaks of the family.
    public static func costHint(_ id: String) -> String {
        switch family(id) {
        case "opus": return "Most capable. Highest cost."
        case "fable": return "Most capable. Highest cost."
        case "sonnet": return "Balanced. Moderate cost."
        case "haiku": return "Fastest. Lowest cost."
        default: return ""
        }
    }

    /// "Opus 5.5 (high effort)", or just the name when there is no effort.
    public static func withEffort(_ id: String, effort: String) -> String {
        let name = friendly(id)
        return effort.isEmpty ? name : "\(name) (\(effort == "xhigh" ? "extra high" : effort) effort)"
    }
}

/// What the planner and fast lane pickers offer, from GET /v1/models.
public enum PlannerChoices {
    /// Claude models only (the planner is read-only, which only Claude can enforce), as given.
    public static func models(_ all: [JSON]) -> [JSON] { all.filter { $0.str("tool") == "claude" } }

    /// The planner to start on: the setting `work_planner_model`, else `work_manager_model`, else the app's
    /// model when it is a Claude one, else the daemon's default Claude model, else the first one. Empty when no Claude model is known and none is set.
    public static func defaultPlanner(_ models: [JSON], settings: JSON) -> String {
        for key in ["work_planner_model", "work_manager_model"] {
            let want = settings.str(key)
            if !want.isEmpty { return want }
        }
        let claude = Self.models(models)
        // The app's own model (Opus Plan unless changed), when it is a Claude model.
        let app = settings.str("model")
        if !app.isEmpty, claude.contains(where: { $0.str("id") == app }) { return app }
        return claude.first { $0.bool("default") }?.str("id") ?? claude.first?.str("id") ?? ""
    }

    public static func defaultEffort(settings: JSON) -> String {
        settings.str("work_planner_effort").isEmpty ? settings.str("work_manager_effort") : settings.str("work_planner_effort")
    }

    /// The model a quick fix starts on: the app's own model when it is offered, else the Claude
    /// default, else the cheap builder. Never another tool's default.
    public static func appModel(_ models: [JSON], settings: JSON) -> String {
        let app = settings.str("model")
        if !app.isEmpty, models.contains(where: { $0.str("id") == app }) { return app }
        return Self.models(models).first { $0.bool("default") }?.str("id") ?? fastLaneModel(models)
    }

    /// The one cheap builder of the fast lane: a Haiku model when there is one, else a Sonnet, else "" (the agent's own default).
    public static func fastLaneModel(_ models: [JSON]) -> String {
        let claude = Self.models(models)
        for family in ["haiku", "sonnet"] {
            if let m = claude.first(where: { ModelNames.family($0.str("id")) == family }) { return m.str("id") }
        }
        return ""
    }
}

// MARK: Fast start

/// Pure choices behind the sidebar's fast start (and the composer's project memory).
public enum FastStart {
    /// The project to use: the last one the owner chose, else the fallback memory, else the first project. "" when there are none.
    public static func project(remembered: String?, fallback: String?, names: [String]) -> String {
        for candidate in [remembered, fallback] {
            if let c = candidate, !c.isEmpty, names.contains(c) { return c }
        }
        return names.first ?? ""
    }

    /// The request's title: its first line, shortened. Empty text gives "".
    public static func title(_ text: String) -> String {
        var d = RequestDraft()
        d.objective = text
        return d.effectiveTitle
    }
}

// MARK: The New request form

/// The kinds of job the wizard offers, in the order shown. The id is the `shape` the daemon takes; "" lets the planner judge.
public enum JobKind {
    public struct Choice: Identifiable, Equatable, Sendable {
        public let id: String
        public let label: String
        public let help: String
    }

    public static let choices: [Choice] = [
        Choice(id: "", label: "Let the master decide", help: "The master judges from your request."),
        Choice(id: "solution", label: "I know the fix", help: "Plan the fix you describe; don't swap it for another."),
        Choice(id: "outcome", label: "I know the result I want", help: "You know the result; the master picks the way there."),
        Choice(id: "experiment", label: "Try something out", help: "A test to learn from. The changes may be thrown away."),
        Choice(id: "exploratory", label: "Explore options first", help: "The master lists options and waits for your pick."),
    ]

    public static func choice(_ id: String) -> Choice { choices.first { $0.id == id } ?? choices[0] }
}

/// The two per-job limits on review and questions, and the Settings values they fall back to. 0 in a draft means "use Settings".
public enum ReviewStrictness {
    public static let roundsRange = 1...10
    public static let consultRange = 1...100
    public static let defaultConsultLimit = 4

    /// work_review_rounds from GET /v1/settings, or the default when unset or 0.
    public static func effectiveRounds(_ settings: JSON) -> Int {
        let n = settings.int("work_review_rounds") ?? 0
        return n > 0 ? Int(n) : ReviewSettings.defaultRounds
    }

    /// work_consult_limit from GET /v1/settings, or the default when unset or 0.
    public static func effectiveConsultLimit(_ settings: JSON) -> Int {
        let n = settings.int("work_consult_limit") ?? 0
        return n > 0 ? Int(n) : defaultConsultLimit
    }
}

/// What the composer holds, and whether it may start. Fast lane skips planning: no autonomy, planner or budget.
public struct RequestDraft: Equatable, Sendable {
    public var objective = ""
    public var project = ""
    public var fastLane = false
    public var level = 5
    public var plannerModel = ""
    public var plannerEffort = ""
    public var budgetText = ""
    public var title = ""
    /// The kind of job (`JobKind`); "" lets the planner judge.
    public var shape = ""
    /// Per-job limits; 0 means the Settings value applies (`ReviewStrictness`).
    public var reviewRounds = 0
    public var consultLimit = 0
    /// The fine-tuned dials (`WorkDials`); nil follows the preset of `level`. Only custom dials are sent.
    public var dials: WorkDials?

    public init() {}

    /// The budget in dollars; nil for an empty field (the Settings default applies) or text that is not a number.
    public var budgetUSD: Double? {
        let t = budgetText.trimmingCharacters(in: .whitespaces)
        return t.isEmpty ? nil : WorkCostCap.parseCap(t)
    }

    public var budgetIsValid: Bool {
        fastLane || budgetText.trimmingCharacters(in: .whitespaces).isEmpty || WorkCostCap.parseCap(budgetText) != nil
    }

    /// What is missing or wrong, in plain words; empty when the request can start.
    public var issues: [String] {
        var out: [String] = []
        if objective.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { out.append("Describe what you want.") }
        if project.trimmingCharacters(in: .whitespaces).isEmpty { out.append("Choose a project.") }
        if !budgetIsValid { out.append("The budget must be a number of dollars, 0 or more.") }
        return out
    }

    public var canStart: Bool { issues.isEmpty }

    /// A title from the first line of the request, when none was typed.
    public var effectiveTitle: String {
        let typed = title.trimmingCharacters(in: .whitespaces)
        if !typed.isEmpty { return typed }
        let first = objective.split(separator: "\n", omittingEmptySubsequences: true).first.map(String.init) ?? ""
        let line = first.trimmingCharacters(in: .whitespaces)
        return line.count > 60 ? String(line.prefix(57)) + "..." : line
    }

    /// The body of POST /v1/work for a planned request (not the fast lane).
    public func workBody(attachments: [[String: String]] = [], confirmBudget: Bool = false) -> JSON {
        WorkCreateBody.make(repo: project, objective: objective.trimmingCharacters(in: .whitespacesAndNewlines),
                            title: title.trimmingCharacters(in: .whitespaces), shape: shape, autonomy: level,
                            managerModel: plannerModel, managerEffort: plannerEffort,
                            attachments: attachments, costCapUSD: budgetUSD, confirmBudget: confirmBudget,
                            reviewRounds: reviewRounds, consultLimit: consultLimit, dials: dials)
    }
}

public enum WorkCreateBody {
    /// The body of POST /v1/work. Empty optional fields are sent empty, as the daemon takes them.
    /// The two review limits are sent only when set (above 0); otherwise the Settings values apply.
    public static func make(repo: String, objective: String, title: String = "", base: String = "", branch: String = "",
                            shape: String = "", autonomy: Int, managerModel: String = "", managerEffort: String = "",
                            attachments: [[String: String]] = [], costCapUSD: Double? = nil, confirmBudget: Bool = false,
                            reviewRounds: Int = 0, consultLimit: Int = 0, dials: WorkDials? = nil) -> JSON {
        var body: JSON = [
            "repo": repo, "objective": objective, "title": title, "base": base, "branch": branch, "shape": shape,
            "autonomy": autonomy, "manager_model": managerModel, "manager_effort": managerEffort,
            "confirm_budget": confirmBudget,
        ]
        if let cap = costCapUSD, cap > 0 { body["cost_cap_usd"] = cap }
        if reviewRounds > 0 { body["review_rounds"] = reviewRounds }
        if consultLimit > 0 { body["consult_limit"] = consultLimit }
        if let dials { body["dials"] = dials.json }
        if !attachments.isEmpty { body["attachments"] = attachments }
        return body
    }
}

// MARK: Activity

/// The activity feed in plain sentences: no ledger, consult, worker or manager. Every entry kind in
/// docs/work.md has a sentence, and a kind this app does not know reads as a generic update.
public enum ActivityText {
    public static func row(_ e: WorkEntry, entries: [WorkEntry] = []) -> WorkFeedView.Row {
        let d = e.data
        switch e.kind {
        case "checkpoint" where e.isCompletion:
            return WorkFeedView.Row(symbol: "flag.checkered", headline: "Delivered" + suffix(e.title), detail: e.body)
        case "checkpoint" where e.isCostCapWarning:
            let detail = [e.body, WorkSupervision.capText(e) ?? ""].filter { !$0.isEmpty }.joined(separator: "\n")
            return WorkFeedView.Row(symbol: "dollarsign.circle", headline: "Close to the budget" + suffix(e.title), detail: detail)
        case "checkpoint":
            let word: String
            switch d.str("checkpoint_kind") {
            case "finding": word = "Found"
            case "hypothesis": word = "Idea"
            case "risk": word = "Risk"
            case "alternative": word = "Alternative"
            case "shape": word = "Kind of commission"
            case "decision", "direction": word = "Master's note"
            default: word = "Update"
            }
            return WorkFeedView.Row(symbol: "flag", headline: word + suffix(e.title), detail: e.body)
        case "decision":
            let how: String
            switch d.str("disposition") {
            case "ask": how = "The master needs your decision"
            case "inform": how = "The master decided and is telling you"
            default: how = "The master decided"
            }
            return WorkFeedView.Row(symbol: "arrow.triangle.branch", headline: how + suffix(e.title), detail: e.body)
        case "owner_question" where e.isSessionClosed:
            return WorkFeedView.Row(symbol: "exclamationmark.arrow.triangle.2.circlepath", headline: "Something stopped working", detail: e.context)
        case "owner_question" where e.isLoopGuard:
            return WorkFeedView.Row(symbol: "arrow.triangle.2.circlepath", headline: "Work paused: going in circles", detail: e.context)
        case "owner_question" where PieceDecisions.isPieceDecision(e):
            return WorkFeedView.Row(symbol: "questionmark.bubble", headline: PieceDecisions.headline(e) ?? "Asked you", detail: "")
        case "owner_question":
            let first = e.questions.first?.question ?? e.title
            return WorkFeedView.Row(symbol: "questionmark.bubble", headline: "Asked you" + suffix(first), detail: e.context)
        case "owner_answer":
            if d.bool("you_decide") { return WorkFeedView.Row(symbol: "person.fill.checkmark", headline: "You left the decision to the master", detail: "") }
            return WorkFeedView.Row(symbol: "arrowshape.turn.up.left", headline: "You answered", detail: e.body)
        case "plan_revised":
            let proposed = d.str("state") == "proposed"
            return WorkFeedView.Row(symbol: "doc.text", headline: proposed ? "A change to the plan is waiting for you (version \(e.version))" : "Plan updated (version \(e.version))", detail: e.body)
        case "approval_request":
            if e.isBudgetRequest {
                let detail = [e.budgetWarning, WorkSupervision.capText(e) ?? ""].filter { !$0.isEmpty }.joined(separator: "\n")
                return WorkFeedView.Row(symbol: "dollarsign.circle", headline: e.isCostCapRequest ? "The budget was reached" : "Waiting for you to approve going over budget", detail: detail)
            }
            let what = e.approvalKind == "plan_revision" ? "a change to the plan" : "the plan"
            return WorkFeedView.Row(symbol: "hand.raised", headline: "Asked you to approve \(what) (version \(e.version))", detail: "")
        case "approval":
            if d.bool("approved") {
                return WorkFeedView.Row(symbol: "checkmark.seal", headline: d.bool("auto") ? "Plan approved automatically (version \(e.version))" : "You approved the plan (version \(e.version))", detail: "")
            }
            return WorkFeedView.Row(symbol: "xmark.seal", headline: "You sent the plan back (version \(e.version))", detail: d.str("reason"))
        case "phase":
            if d.bool("closed") { return WorkFeedView.Row(symbol: "archivebox", headline: "Commission closed", detail: e.body) }
            if d["paused"] != nil {
                return WorkFeedView.Row(symbol: d.bool("paused") ? "pause.circle" : "play.circle", headline: d.bool("paused") ? "Paused" : "Resumed", detail: e.body)
            }
            let stage = WorkPhase.label(e.title.lowercased().replacingOccurrences(of: " ", with: "_"))
            return WorkFeedView.Row(symbol: "arrow.right.circle", headline: e.title.isEmpty ? "Moved to the next stage" : "Now: " + stage, detail: e.body)
        case "autonomy_changed":
            let name = d.str("name")
            return WorkFeedView.Row(symbol: "slider.horizontal.3", headline: name.isEmpty ? "Your involvement changed" : "You chose to be involved: \(name)", detail: "")
        case "directive" where e.isMirroredOwnerMessage:
            let prefix = "The owner told the worker:"
            let text = e.body.hasPrefix(prefix) ? String(e.body.dropFirst(prefix.count)).trimmingCharacters(in: .whitespacesAndNewlines) : e.body
            return WorkFeedView.Row(symbol: "arrow.turn.up.right", headline: "You messaged the journeyman, and the master was told", detail: text)
        case "directive":
            if e.fromRole == "owner" { return WorkFeedView.Row(symbol: "text.bubble", headline: "You messaged the master", detail: e.body) }
            if e.title == "Kickoff" { return WorkFeedView.Row(symbol: "paperplane", headline: "Commission sent to the master", detail: "") }
            return WorkFeedView.Row(symbol: "text.bubble", headline: "Note to the master", detail: e.body, quiet: true)
        case "planner_reply":
            return WorkFeedView.Row(symbol: "text.bubble", headline: "The master replied" + suffix(plain(e.body.isEmpty ? e.title : e.body)), detail: "")
        case "consult":
            let reply = WorkConsult.answer(to: e, in: entries)
            return WorkFeedView.Row(symbol: "bubble.left.and.bubble.right", headline: "The journeyman asked the master" + suffix(e.consultQuestion),
                                    detail: reply.map { "Master answered: " + $0.body } ?? d.str("context"),
                                    chip: WorkConsult.kindLabel(e.consultKind), state: reply == nil ? "Waiting" : "Answered")
        case "consult_answer":
            return WorkFeedView.Row(symbol: "arrowshape.turn.up.left", headline: "The master answered the journeyman", detail: e.body)
        case "worker_idle":
            return WorkFeedView.Row(symbol: "moon.zzz", headline: "The journeyman is waiting for the master", detail: "", quiet: true)
        case "stalled":
            let detail = ([e.body] + WorkSupervision.loopRounds(e)).filter { !$0.isEmpty }.joined(separator: "\n")
            return WorkFeedView.Row(symbol: "exclamationmark.triangle", headline: "Stuck" + suffix(WorkNeeds.noticeTitle(e) == "Stalled" ? "" : WorkNeeds.noticeTitle(e)), detail: detail)
        case "violation":
            return WorkFeedView.Row(symbol: "lock.trianglebadge.exclamationmark", headline: "The master tried to change files and was stopped", detail: e.body)
        case "progress" where e.isRefresh:
            return WorkFeedView.Row(symbol: "arrow.triangle.2.circlepath", headline: "The master looked at the journeyman's latest work", detail: "")
        case "progress":
            if d.bool("pr_ended") { return WorkFeedView.Row(symbol: "arrow.triangle.merge", headline: "The deliverable was merged or closed", detail: e.body) }
            if d.bool("done") {
                let detail = [d.str("summary"), d.str("verification")].filter { !$0.isEmpty }.joined(separator: "\n")
                return WorkFeedView.Row(symbol: "checkmark.circle", headline: "The journeyman says it is finished", detail: detail)
            }
            if !d.str("milestone").isEmpty { return WorkFeedView.Row(symbol: "target", headline: "Progress" + suffix(d.str("milestone")), detail: d.str("summary")) }
            if e.title == "Worker started" { return WorkFeedView.Row(symbol: "play.circle", headline: "Building started", detail: d.int("plan_version").map { "From plan version \($0)" } ?? "") }
            if e.title.hasSuffix(" restarted") {
                let who = e.title.lowercased().hasPrefix("worker") ? "The journeyman" : "The master"
                return WorkFeedView.Row(symbol: "arrow.clockwise.circle", headline: who + " was restarted", detail: "", quiet: true)
            }
            if d["handoff_session"] != nil { return WorkFeedView.Row(symbol: "play.circle", headline: "A separate run was started from the plan", detail: "") }
            return WorkFeedView.Row(symbol: "info.circle", headline: e.title.isEmpty ? "Progress" : plain(e.title), detail: plain(e.body))
        default:
            if let p = PieceDecisions.activity(e) {
                return WorkFeedView.Row(symbol: p.symbol, headline: plain(p.headline), detail: plain(p.detail))
            }
            return WorkFeedView.Row(symbol: "circle", headline: e.title.isEmpty ? "Update" : plain(e.title), detail: plain(e.body))
        }
    }

    /// One line for the newest thing that happened, for a request card: nil when nothing is worth saying.
    public static func lastLine(_ entries: [WorkEntry]) -> String? {
        for e in entries.sorted(by: { $0.id > $1.id }) {
            if WorkFeedView.isQuiet(e) { continue }
            let r = row(e, entries: entries)
            if r.quiet { continue }
            return r.headline
        }
        return nil
    }

    private static func suffix(_ text: String) -> String { text.isEmpty ? "" : ": " + text }

    /// Developer words in text this app composes itself are swapped for the business ones.
    public static func plain(_ text: String) -> String {
        var out = text
        for (from, to) in [("workers", "journeymen"), ("Workers", "Journeymen"), ("worker", "journeyman"), ("Worker", "Journeyman"),
                           ("managers", "masters"), ("Managers", "Masters"), ("manager", "master"), ("Manager", "Master")] {
            out = out.replacingOccurrences(of: from, with: to)
        }
        return out
    }
}

// MARK: Decisions

/// One thing waiting on the owner, as Home and Needs you list it.
public struct DecisionItem: Identifiable, Equatable, Sendable {
    public let workID: String
    public let workTitle: String
    public let project: String
    public let entryID: Int64
    public let kind: String
    public let headline: String
    public var id: String { "\(workID)/\(entryID)" }
}

public enum DecisionText {
    /// What a waiting item asks, in a few plain words.
    public static func headline(_ e: WorkEntry) -> String {
        if e.isBudgetRequest { return e.isCostCapRequest ? "Raise the budget?" : "Approve going over budget?" }
        if e.isSessionClosed { return "Something stopped. Resume it?" }
        if e.isLoopGuard { return "Work is going in circles. How to go on?" }
        if e.kind == "approval_request" { return e.approvalKind == "plan_revision" ? "Approve a change to the plan?" : "Approve the plan?" }
        if let h = PieceDecisions.headline(e) { return h }
        let first = e.questions.first?.question ?? ""
        if !first.isEmpty { return first }
        return e.context.isEmpty ? (e.title.isEmpty ? "A question for you" : e.title) : e.context
    }

    /// The label of the decision's kind, for a small tag.
    public static func kindLabel(_ e: WorkEntry) -> String {
        if e.isBudgetRequest { return "Budget" }
        if e.kind == "approval_request" { return "Approval" }
        if let k = PieceDecisions.kindLabel(e) { return k }
        return "Decision"
    }

    /// Every decision waiting across requests, oldest first. A closed or cancelled request waits on nobody.
    public static func collect(_ requests: [(work: WorkItem, open: [WorkEntry])]) -> [DecisionItem] {
        var out: [(Int64, DecisionItem)] = []
        for r in requests where !r.work.isReadOnly {
            for e in WorkNeeds.items(r.open) {
                out.append((e.id, DecisionItem(workID: r.work.id, workTitle: r.work.title, project: r.work.repo, entryID: e.id,
                                               kind: kindLabel(e), headline: headline(e))))
            }
        }
        return out.sorted { $0.0 != $1.0 ? $0.0 < $1.0 : $0.1.workID < $1.1.workID }.map(\.1)
    }
}

// MARK: Pieces and deliverables

/// "3 of 5 tasks", from whatever the daemon sends about a plan graph; nil when it sends nothing usable.
public struct PieceProgress: Equatable, Sendable {
    public let done: Int
    public let total: Int

    public init(done: Int, total: Int) {
        self.done = done
        self.total = total
    }

    private static let finished: Set<String> = ["done", "merged", "skipped", "delivered", "complete", "completed", "verified"]

    /// Reads `pieces_total` and `pieces_done` (a list row), else `piece_counts` (a detail), else the graph's own pieces.
    public init?(_ j: JSON) {
        if let total = j.int("pieces_total"), total > 0 {
            self.init(done: Int(min(max(j.int("pieces_done") ?? 0, 0), total)), total: Int(total))
            return
        }
        let counts = j.obj("piece_counts")
        let all = counts.values.compactMap { ($0 as? NSNumber)?.intValue }.reduce(0, +)
        if all > 0 {
            let done = Int(counts.int("merged") ?? 0) + Int(counts.int("skipped") ?? 0)
            self.init(done: min(all, max(0, done)), total: all)
            return
        }
        for list in [j.obj("graph").list("pieces"), j.list("pieces")] where !list.isEmpty {
            self.init(done: list.filter { Self.finished.contains($0.str("status")) }.count, total: list.count)
            return
        }
        return nil
    }

    public var text: String { "\(done) of \(total) piece\(total == 1 ? "" : "s")" }
}

public struct Deliverable: Identifiable, Equatable, Sendable {
    public let url: String
    public let label: String
    public var id: String { url }
}

public enum Deliverables {
    /// The pull requests a request produced: from its sessions' rows and from `progress` entries that name them,
    /// each once, in the order found.
    public static func from(sessions: [JSON], entries: [WorkEntry]) -> [Deliverable] {
        var urls: [String] = []
        for s in sessions { urls.append(s.str("pr_url")) }
        for e in entries where e.kind == "progress" {
            urls.append(e.data.str("pr_url"))
            for item in (e.data["prs"] as? [Any]) ?? [] {
                if let s = item as? String { urls.append(s) } else if let o = item as? JSON { urls.append(o.str("url")) }
            }
        }
        var seen = Set<String>()
        return urls.filter { !$0.isEmpty && seen.insert($0).inserted }.map { Deliverable(url: $0, label: label(url: $0)) }
    }

    /// "Deliverable #12" for a pull request URL, "Deliverable" for any other link.
    public static func label(url: String) -> String {
        if let r = url.range(of: "/pull/") {
            let n = url[r.upperBound...].prefix { $0.isNumber }
            if !n.isEmpty { return "Deliverable #\(n)" }
        }
        return "Deliverable"
    }
}

// MARK: Duration

public enum DurationText {
    /// "under a minute", "12m", "2h 5m", "3d 4h".
    public static func text(seconds: Int) -> String {
        let s = max(0, seconds)
        if s < 60 { return "under a minute" }
        if s < 3600 { return "\(s / 60)m" }
        if s < 86_400 { return "\(s / 3600)h \((s % 3600) / 60)m" }
        return "\(s / 86_400)d \((s % 86_400) / 3600)h"
    }

    /// From a request's start to its last change, or to `now` while it is still going.
    public static func between(_ from: String, _ to: String) -> String {
        guard let a = SessionOrder.date(from), let b = SessionOrder.date(to) else { return "" }
        return text(seconds: Int(b.timeIntervalSince(a)))
    }
}

// MARK: Plan summary

/// The plan as a readable summary first: its heading, the opening paragraph and how long it is. The full text
/// and the version diff stay behind a "Full plan" disclosure.
public struct PlanSummary: Equatable, Sendable {
    public let heading: String
    public let excerpt: String
    public let sections: [String]
    public let words: Int

    private static func headingText(_ line: String) -> String? {
        let t = line.trimmingCharacters(in: .whitespaces)
        guard t.hasPrefix("#") else { return nil }
        let text = t.drop { $0 == "#" }.trimmingCharacters(in: .whitespaces)
        return text.isEmpty ? nil : text
    }

    public init(body: String, excerptLimit: Int = 320) {
        let lines = body.components(separatedBy: "\n")
        sections = lines.compactMap(Self.headingText)
        let firstIndex = lines.firstIndex { !$0.trimmingCharacters(in: .whitespaces).isEmpty }
        var startOfBody = 0
        if let i = firstIndex {
            if let h = Self.headingText(lines[i]) {
                heading = h
            } else {
                heading = String(lines[i].trimmingCharacters(in: .whitespaces).prefix(100))
            }
            startOfBody = i + 1
        } else {
            heading = ""
        }
        // The first paragraph after the first line: consecutive non-empty, non-heading lines.
        var para: [String] = []
        for l in lines.dropFirst(startOfBody) {
            let t = l.trimmingCharacters(in: .whitespaces)
            if t.isEmpty { if para.isEmpty { continue } else { break } }
            if Self.headingText(l) != nil { if para.isEmpty { continue } else { break } }
            para.append(t)
        }
        let joined = para.joined(separator: " ")
        excerpt = joined.count > excerptLimit ? String(joined.prefix(excerptLimit - 1)) + "…" : joined
        words = body.split { $0 == " " || $0 == "\n" || $0 == "\t" }.count
    }

    public var isEmpty: Bool { heading.isEmpty && excerpt.isEmpty }

    /// "6 sections · about 2 min read", or just the length when the plan has no headings.
    public var lengthLine: String {
        let minutes = max(1, Int((Double(words) / 200).rounded()))
        let read = "about \(minutes) min read"
        return sections.count > 1 ? "\(sections.count) sections · \(read)" : read
    }
}
