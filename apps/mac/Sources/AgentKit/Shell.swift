import Foundation

// The business shell's selection ids, request kinds and the data behind the request cards and Settings > Projects.
// Pure logic only; the views are in Sources/Guild.

// MARK: Selection ids

extension SidebarID {
    /// True for any selection that is a session: not a request ("w:<id>").
    public static func isSession(_ selection: String?) -> Bool {
        guard let s = selection else { return false }
        return !s.hasPrefix("w:")
    }
}

// MARK: Requests, grouped

public enum RequestGroupKind: String, CaseIterable, Sendable {
    case waiting, inProgress, delivered, cancelled

    public var title: String {
        switch self {
        case .waiting: return "Waiting for you"
        case .inProgress: return "In progress"
        case .delivered: return "Delivered"
        case .cancelled: return "Closed"
        }
    }
}

/// A fast lane request: a quick session with no plan. It is a request in the business shell, not a session.
public struct FastLaneItem: Equatable, Sendable {
    public let id: String
    public let name: String
    public let project: String
    public let status: String
    public let exited: Bool
    public let updatedAt: String
    public let costUSD: Double?

    public init(id: String, name: String, project: String, status: String, exited: Bool, updatedAt: String = "", costUSD: Double? = nil) {
        self.id = id
        self.name = name
        self.project = project
        self.status = status
        self.exited = exited
        self.updatedAt = updatedAt
        self.costUSD = costUSD
    }

    public var group: RequestGroupKind {
        if exited { return .delivered }
        switch status {
        case "working": return .inProgress
        case "approval": return .waiting
        default: return .delivered
        }
    }

    public var stage: String {
        if exited { return "Delivered" }
        switch status {
        case "working": return "Building"
        case "approval": return "Waiting for your approval"
        default: return "Delivered"
        }
    }
}

public enum RequestGrouping {
    public static func kind(of w: WorkItem) -> RequestGroupKind {
        let phase = WorkPhase(rawValue: w.phase)
        if phase == .merged || (phase == .done && w.closed) { return .delivered }
        if w.isReadOnly { return .cancelled }
        if w.needsYou > 0 { return .waiting }
        return .inProgress
    }
}

// MARK: Navigation

public enum ShellNav {
    /// The selection after moving `delta` rows from `current`; stops at the ends, and starts at an end
    /// when nothing (or something no longer listed) is selected.
    public static func move(_ ids: [String], from current: String?, by delta: Int) -> String? {
        guard !ids.isEmpty else { return nil }
        let index = current.flatMap { c in ids.firstIndex(of: c) }.map { $0 + delta } ?? (delta > 0 ? 0 : ids.count - 1)
        return ids[max(0, min(ids.count - 1, index))]
    }

    /// The nth row (1-based) for Command-number.
    public static func jump(_ ids: [String], to n: Int) -> String? { n >= 1 && n <= ids.count ? ids[n - 1] : nil }
}

// MARK: Request summaries (Home cards and the request page header)

public struct RequestSummary: Equatable, Sendable {
    public let id: String
    public let title: String
    public let project: String
    public let stage: String
    /// 0 to 8 over WorkPhase.steps; nil for a cancelled request.
    public let stageIndex: Int?
    public let stageCount: Int
    public let paused: Bool
    public let cancelled: Bool
    public let spendText: String
    public let spendUSD: Double?
    public let budgetUSD: Double?
    /// "$1.20 of $5.00", or the spend alone when there is no budget; "" when nothing was priced.
    public let spendLine: String
    public let planner: String
    public let lastActivity: String
    public let pieces: PieceProgress?
    public let deliverables: [Deliverable]
    public let duration: String
    public let needsYou: Int

    /// Spend over budget, 0 to 1; nil without a budget.
    public var spendFraction: Double? {
        guard let spend = spendUSD, let cap = budgetUSD, cap > 0 else { return nil }
        return min(1, max(0, spend / cap))
    }
}

public enum RequestSummaries {
    /// `detail` and `entries` are what the page holds for the request; without them the card is built from the summary row.
    public static func make(work w: WorkItem, detail: WorkDetail? = nil, entries: [WorkEntry] = [], fallbackSpend: Double? = nil) -> RequestSummary {
        let item = detail?.work ?? w
        let stepper = WorkStepper(phase: item.phase, paused: item.paused, closed: item.closed)
        // A legacy delivery has no current step; its last reached one is the last done.
        let index = stepper.steps.firstIndex { $0.state == .current } ?? (WorkPhase.isLegacyDelivery(item.phase, closed: item.closed) ? stepper.steps.lastIndex { $0.state == .done } : nil)
        let spend: Double? = detail?.costMicros.map { Double($0) / 1_000_000 } ?? fallbackSpend
        let budget = detail?.capUSD
        var line = ""
        if let spend {
            line = Money.usd(spend)
            if let budget, budget > 0 { line += " of " + Money.usd(budget) }
        }
        let managerModel = detail?.sessions.first { $0.role == "manager" }?.json.str("model") ?? ""
        let plannerID = item.plannerModel.isEmpty ? managerModel : item.plannerModel
        let planner = ModelNames.friendly(plannerID)
        let links = Deliverables.from(sessions: (detail?.sessions ?? []).map(\.json), entries: entries)
        return RequestSummary(
            id: item.id, title: item.title, project: item.repo,
            stage: item.isCancelled ? "Cancelled" : item.phaseWithPause,
            stageIndex: item.isCancelled ? nil : index, stageCount: stepper.steps.count,
            paused: item.paused && !item.isCancelled, cancelled: item.isCancelled,
            spendText: spend.map { Money.usd($0) } ?? "", spendUSD: spend, budgetUSD: budget, spendLine: line,
            planner: planner, lastActivity: ActivityText.lastLine(entries) ?? "",
            pieces: detail?.pieces ?? item.pieces, deliverables: links,
            duration: DurationText.between(item.createdAt, item.updatedAt),
            needsYou: item.isReadOnly ? 0 : (detail?.needsYou ?? item.needsYou))
    }
}

// MARK: Projects

/// One more project folder of an errand: its own branch and worktree, from `extra_worktrees` of a session row.
public struct SessionWorktree: Identifiable, Equatable, Hashable, Sendable {
    public let repo: String
    public let repoPath: String
    public let branch: String
    public let baseBranch: String
    public let worktree: String
    public var id: String { repo }

    /// The `extra_worktrees` of a session row; empty from an older daemon or a one-project session.
    public static func list(from row: JSON) -> [SessionWorktree] { row.list("extra_worktrees").compactMap(SessionWorktree.init) }

    public init?(_ j: JSON) {
        repo = j.str("repo")
        guard !repo.isEmpty else { return nil }
        repoPath = j.str("repo_path")
        branch = j.str("branch")
        baseBranch = j.str("base_branch")
        worktree = j.str("worktree")
    }
}

/// A project's display name. The name (the repo's identifier) is what requests and sessions store; the title is only
/// what the app shows, and is empty when the owner has not given one.
public enum ProjectNames {
    public static let maxLength = 60

    /// The title to show for a project name: its display name, else the name itself.
    public static func title(_ name: String, titles: [String: String]) -> String {
        let t = (titles[name] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty ? name : t
    }

    /// Every project of a request, titles joined with " + " ("Guild + Guild mobile"); the main project comes first.
    public static func joined(_ names: [String], titles: [String: String]) -> String {
        names.filter { !$0.isEmpty }.map { title($0, titles: titles) }.joined(separator: " + ")
    }

    /// The names of a request's or session's projects, the main one first, without empty or repeated ones.
    public static func names(main: String, extras: [String]) -> [String] {
        var seen = Set<String>()
        return ([main] + extras).filter { !$0.isEmpty && seen.insert($0).inserted }
    }

    /// A session's projects as "A + B": its main project, then each extra folder's.
    public static func joined(main: String, extras: [SessionWorktree], titles: [String: String]) -> String {
        joined([main] + extras.map(\.repo), titles: titles)
    }

    /// name to title, for the repos that have a title, from GET /v1/repos.
    public static func titles(from repos: [JSON]) -> [String: String] {
        var out: [String: String] = [:]
        for r in repos {
            let t = r.str("title").trimmingCharacters(in: .whitespacesAndNewlines)
            if !t.isEmpty { out[r.str("name")] = t }
        }
        return out
    }

    /// What the owner typed as a display name, trimmed; nil when it is empty or longer than the daemon accepts.
    public static func cleaned(_ text: String) -> String? {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        return t.isEmpty || t.count > maxLength ? nil : t
    }

    /// The name to suggest when adding a folder or a web address: the last part of it, without ".git".
    public static func suggested(from location: String) -> String {
        var s = location.trimmingCharacters(in: .whitespacesAndNewlines)
        while s.hasSuffix("/") { s.removeLast() }
        var last = s.split(whereSeparator: { $0 == "/" || $0 == ":" }).last.map(String.init) ?? ""
        if last.hasSuffix(".git") { last.removeLast(4) }
        return last
    }
}

/// The projects ticked in a project picker, in the order they were ticked; the first one is the main project.
public enum ProjectPicks {
    /// `picked` after `name` is ticked or unticked. When `several` is false, ticking replaces the selection.
    public static func toggled(_ picked: [String], _ name: String, several: Bool) -> [String] {
        if picked.contains(name) { return picked.filter { $0 != name } }
        return several ? picked + [name] : [name]
    }

    /// `picked` cut to the main project when several projects are not allowed.
    public static func limited(_ picked: [String], several: Bool) -> [String] {
        several ? picked : Array(picked.prefix(1))
    }

    /// `picked` without the names that are gone from `names`; when none is left, `fallback` (nothing when it is empty).
    public static func kept(_ picked: [String], in names: [String], fallback: String) -> [String] {
        let still = picked.filter { names.contains($0) }
        if !still.isEmpty { return still }
        return fallback.isEmpty ? [] : [fallback]
    }

    /// The chip text: "Choose a project" for none, else the projects' titles joined with " + ".
    public static func label(_ picked: [String], titles: [String: String]) -> String {
        picked.isEmpty ? "Choose a project" : ProjectNames.joined(picked, titles: titles)
    }
}

public struct ProjectSummary: Identifiable, Equatable, Sendable {
    public let name: String
    /// What the apps show: the project's display name, or its name when it has none.
    public let title: String
    public let path: String
    public let active: Int
    public let delivered: Int
    public let spendUSD: Double
    public let requestIDs: [String]
    public var id: String { name }

    public var line: String {
        var parts = ["\(active) active", "\(delivered) delivered"]
        if spendUSD > 0 { parts.append(Money.usd(spendUSD)) }
        return parts.joined(separator: " · ")
    }
}

public enum Projects {
    /// The longest deploy workflow a project can name, in characters (the daemon's limit).
    public static let maxDeployWorkflow = 200

    /// The request that sets a project's deploy workflow.
    public static func deployWorkflowPath(_ name: String) -> String {
        "/v1/repos/" + (name.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? name) + "/deploy"
    }

    /// The body that sets a project's deploy workflow, trimmed; an empty one clears it. Nil when it is longer than the
    /// daemon allows.
    public static func deployWorkflowBody(_ workflow: String) -> JSON? {
        let text = workflow.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.unicodeScalars.count <= maxDeployWorkflow ? ["workflow": text] : nil
    }

    /// Repos as projects, in the order given, then any project a request names that is no longer in the list. A request counts
    /// in each of its projects; its spend (dollars by work id, `spend`) stays with the main project.
    public static func summarize(repos: [(name: String, path: String)], works: [WorkItem], spend: [String: Double],
                                 titles: [String: String] = [:]) -> [ProjectSummary] {
        var names = repos.map(\.name)
        for w in works { for repo in ProjectNames.names(main: w.repo, extras: w.extraRepos) where !names.contains(repo) { names.append(repo) } }
        return names.map { name in
            let mine = works.filter { ProjectNames.names(main: $0.repo, extras: $0.extraRepos).contains(name) }
            let kinds = mine.map(RequestGrouping.kind(of:))
            return ProjectSummary(
                name: name, title: ProjectNames.title(name, titles: titles), path: repos.first { $0.name == name }?.path ?? "",
                active: kinds.filter { $0 == .inProgress || $0 == .waiting }.count,
                delivered: kinds.filter { $0 == .delivered }.count,
                spendUSD: mine.filter { $0.repo == name }.reduce(0) { $0 + (spend[$1.id] ?? 0) },
                requestIDs: WorkOrder.sorted(mine).map(\.id))
        }
    }
}

// MARK: Start modes

/// How the Home composer starts work: a job (a planner writes a plan you approve, then a manager runs it) or a task (one agent
/// starts right away). The raw values are kept from before the rename.
public enum StartMode: String, CaseIterable, Sendable {
    case plan, quick

    public var title: String { self == .plan ? "Commission" : "Errand" }
    public var symbol: String { self == .plan ? "list.bullet.clipboard" : "bolt" }
    public var detail: String {
        self == .plan ? "It is planned, then built, reviewed and tested for you." : "Starts right away, for quick things."
    }
    public var placeholder: String { self == .plan ? "Describe what you want built" : "Describe the quick errand" }
    public var sendHelp: String { self == .plan ? "Start the commission" : "Start the errand" }
}
