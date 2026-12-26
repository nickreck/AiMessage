import AgentKit
import AppKit
import SwiftUI

/// One row from GET /v1/sessions or /v1/history.
struct Session: Identifiable, Hashable {
    let id: String
    let name: String
    let repo: String
    let repoPath: String
    let branch: String
    let baseBranch: String
    let tool: String
    let model: String
    let status: String
    let activity: String
    let worktree: String
    /// The errand's other projects, each with its own branch and folder; empty for a one-project session or an older daemon.
    let extraWorktrees: [SessionWorktree]
    let prompt: String
    let prNumber: Int64
    let prURL: String
    let prState: String
    let gitSummary: String
    let gitTone: String
    /// How far the agent is through its own task list; nil when it keeps none.
    let progress: AgentProgress?
    let exited: Bool
    let exitCode: Int64?
    let actions: [String]
    let startedAt: String
    let pinned: Bool
    let lastPromptAt: Date?
    /// "chat" when the session is a conversation the app draws itself, empty for the agent's own terminal.
    let mode: String
    /// Whether Claude runs with its Chrome extension, so it can use the browser.
    let chrome: Bool
    /// "quick" for a session started from the Quick panel or a to-do; empty for an ordinary one.
    let role: String
    /// The work item this session belongs to (its manager, its worker, or a session started from its plan).
    let workID: String
    /// "readonly" for a session that cannot change files.
    let policy: String
    /// Closed: its pull request was merged or closed, or the owner closed it. A closed task is Done and opens read-only.
    let closed: Bool
    /// Never sent to the cloud, even in a project that syncs.
    let isPrivate: Bool

    init?(_ row: JSON) {
        let id = row.str("id")
        guard !id.isEmpty else { return nil }
        self.id = id
        name = row.str("name").isEmpty ? "session" : row.str("name")
        repo = row.str("repo")
        repoPath = row.str("repo_path")
        branch = row.str("branch")
        baseBranch = row.str("base_branch")
        tool = row.str("tool")
        model = row.str("model")
        status = row.str("status")
        activity = row.str("activity")
        worktree = row.str("worktree")
        extraWorktrees = SessionWorktree.list(from: row)
        prompt = row.str("prompt")
        prNumber = row.int("pr_number") ?? 0
        prURL = row.str("pr_url")
        prState = row.str("pr_state")
        let git = row.obj("git")
        gitSummary = git.str("summary")
        gitTone = git.str("tone")
        progress = AgentProgress(row.obj("progress"))
        exited = row.bool("exited")
        exitCode = row.int("exit_code")
        actions = row.strings("actions")
        startedAt = row.str("started_at")
        pinned = row.bool("pinned")
        mode = row.str("mode")
        chrome = row.bool("chrome")
        role = row.str("role")
        workID = row.str("work_id")
        policy = row.str("policy")
        closed = row.bool("closed")
        isPrivate = row.bool("private")
        lastPromptAt = SessionOrder.date(row.str("last_prompt_at"))
    }

    var isChat: Bool { mode == "chat" }
    var isQuick: Bool { role == "quick" }
    var isReadOnly: Bool { policy == "readonly" }
    /// A manager or worker: driven by its work item, so it never raises its own attention badge or notification.
    var isWorkAgent: Bool { role == "manager" || role == "worker" || role == "reviewer" }

    var canChangeModel: Bool { WorkRole.canChangeModel(role: role) }
    /// Chat only and fixed: no terminal view, no other tool, no permission mode switching (the daemon enforces the same).
    var isRestricted: Bool { WorkRole.isRestricted(role: role, policy: policy) }
    /// Whether the daemon says this session can switch between its terminal and the chat view.
    var workdir: String { worktree.isEmpty ? repoPath : worktree }
    var needsAttention: Bool { status == "waiting" || status == "approval" }

    /// Every project it changes, the main one first.
    var repos: [String] { ProjectNames.names(main: repo, extras: extraWorktrees.map(\.repo)) }

    /// Its projects (display titles), branch and model on one line.
    func subtitle(titles: [String: String]) -> String {
        [ProjectNames.joined(repos, titles: titles), branch, model].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    var searchText: String {
        [name, repos.joined(separator: " "), branch, tool, model, status, prompt].joined(separator: " ").lowercased()
    }

    func can(_ action: String) -> Bool { !closed && (actions.isEmpty || actions.contains(action)) }
}

/// What the session list shows under a name, from GET /v1/sessions/stats.
struct SessionStat: Hashable {
    let prNumber: Int64
    let prState: String
    /// passing, failing, pending, none or empty when unknown.
    let ci: String
    let checksPassed: Int64
    let checksTotal: Int64
    /// Nil when nothing was priced.
    let costUSD: Double?
    let tokens: Int64

    init(_ row: JSON) {
        prNumber = row.int("pr_number") ?? 0
        prState = row.str("pr_state")
        ci = row.str("ci")
        checksPassed = row.int("checks_passed") ?? 0
        checksTotal = row.int("checks_total") ?? 0
        costUSD = row.int("cost_micros").map { Double($0) / 1_000_000 }
        tokens = row.int("tokens") ?? 0
    }
}

enum StatusStyle {
    static func tone(_ tone: String) -> Color {
        switch tone {
        case "accent": return .accentColor
        case "warning": return .orange
        case "danger": return .red
        default: return .secondary
        }
    }
}

/// What the terminal pane is showing.
enum OpenTarget: Hashable {
    case session(String)
    case helper(id: String, title: String)
    /// A work item's page (WorkView).
    case work(String)

    var key: String {
        switch self {
        case .session(let id): return "s:" + id
        case .helper(let id, _): return "t:" + id
        case .work(let id): return "w:" + id
        }
    }

    var attachPath: String {
        switch self {
        case .session(let id): return "/v1/sessions/\(id)/attach"
        case .helper(let id, _): return "/v1/terminals/\(id)/attach"
        case .work: return ""
        }
    }

    var sessionID: String? {
        if case .session(let id) = self { return id }
        return nil
    }

    var workID: String? {
        if case .work(let id) = self { return id }
        return nil
    }
}

enum SheetKind: Identifiable, Hashable {
    case newSession(background: Bool, compare: Bool)
    /// New request: the objective, project, involvement, planner and budget of a new request.
    case newRequest
    case ship(String)
    case changeModel(String)
    case rename(String)
    case diff(String)
    case analytics
    case memory
    case todos
    case palette
    /// The quick switcher: every job or session as a tile.
    case switcher
    case history
    /// Every bug, grouped by the commission or errand it was found in.
    case bugs
    /// How the commissions and errands of one project (by name) build on each other.
    case workMap(String)
    case doctor
    case help
    case issue
    case update
    case onboarding
    /// The setup wizard again, from a running app: it shows what is already set up and lets you add or remove pieces.
    case setup
    /// A teammate's commission or errand, by its list id: read-only, acted on by sending commands to their Mac.
    case teammate(String)
    /// A commission's settings, by its id: how involved the owner wants to be and its related work.
    case workSettings(String)

    var id: String {
        switch self {
        case .newSession(let bg, let cmp): return "new-\(bg)-\(cmp)"
        case .ship(let id): return "ship-" + id
        case .changeModel(let id): return "model-" + id
        case .rename(let id): return "rename-" + id
        case .diff(let id): return "diff-" + id
        case .teammate(let id): return "teammate-" + id
        case .workSettings(let id): return "work-settings-" + id
        default: return String(describing: self)
        }
    }
}

/// Text formatting shared across views.
enum Fmt {
    static func tokens(_ n: Int64) -> String { AnalyticsFormat.tokens(n) }

    static func duration(_ seconds: Int64) -> String { formatSeconds(seconds) }

    static func dollars(_ value: Double) -> String { Money.usd(value) }
}

extension NSColor {
    /// Parses #RRGGBB or #RRGGBBAA; nil when invalid or fully transparent (the "follow the system" marker).
    convenience init?(hex: String) {
        var s = hex.trimmingCharacters(in: .whitespaces)
        if s.hasPrefix("#") { s.removeFirst() }
        guard s.count == 6 || s.count == 8, let v = UInt64(s, radix: 16) else { return nil }
        let a: CGFloat = s.count == 8 ? CGFloat(v & 0xff) / 255 : 1
        let rgb = s.count == 8 ? v >> 8 : v
        if a == 0 { return nil }
        self.init(srgbRed: CGFloat((rgb >> 16) & 0xff) / 255, green: CGFloat((rgb >> 8) & 0xff) / 255,
                  blue: CGFloat(rgb & 0xff) / 255, alpha: a)
    }
}

/// A notice inside the window: something needs the owner, finished, changed or closed. Clicking it opens what it is about,
/// unless that is closed.
struct AppAlert: Identifiable, Equatable {
    let id: String
    let title: String
    var body: String
    var kind: NotifyKind
    /// The job it is about, or empty.
    let workID: String
    /// The session it is about, or empty.
    let sessionID: String
    /// What the notice can be answered with in place, or nil when it can only be opened.
    var prompt: NotifyPrompt? = nil
}
