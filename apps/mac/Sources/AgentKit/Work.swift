import Foundation

// Structured work: what the app reads from /v1/work and how it is ordered, filtered and drawn.
// Pure logic only (see docs/work.md for the API); the views live in Sources/Guild.

// MARK: Phases

/// Where a work item is in its life. `paused` is a separate flag on the item, not a phase.
public enum WorkPhase: String, Sendable, CaseIterable {
    case planning
    case awaitingApproval = "awaiting_approval"
    case ready
    case implementing
    case verifying
    /// The master has finished and the pull request is being opened; a legacy item that is closed in this phase was delivered.
    case done
    /// The draft pull request is open and its checks run or fail.
    case prOpen = "pr_open"
    /// A tweak round is building on the open pull request's branch: the owner asked for changes before merging.
    case tweaking
    /// The draft pull request passes its checks and waits for the owner.
    case draftReady = "draft_ready"
    /// The pull request is marked ready for review.
    case inReview = "in_review"
    case merged
    /// The pull request was closed without being merged.
    case notMerged = "not_merged"
    case cancelled

    /// The phases the stepper shows, in order. Cancelled and not merged are not steps: they replace the stepper's progress.
    public static let steps: [WorkPhase] = [.planning, .awaitingApproval, .ready, .implementing, .verifying, .prOpen, .draftReady, .inReview, .merged]

    /// A legacy delivery: closed in `done`, from before the pull request flow. Nobody knows whether it was merged,
    /// so the stepper stops at the last step it did reach (Reviewing).
    public static func isLegacyDelivery(_ raw: String, closed: Bool) -> Bool { raw == done.rawValue && closed }

    /// Where the item sits among `steps`: an open `done` is at the pull request opening.
    /// Nil for cancelled, not merged, a legacy delivery and a phase this app does not know.
    public static func stepIndex(of raw: String, closed: Bool = false) -> Int? {
        guard let phase = WorkPhase(rawValue: raw), !isLegacyDelivery(raw, closed: closed) else { return nil }
        if phase == .done || phase == .tweaking { return steps.firstIndex(of: .prOpen) }
        return steps.firstIndex(of: phase)
    }

    /// Whether the master has called the work complete: the phases from `done` on, except cancelled.
    public var masterFinished: Bool {
        switch self {
        case .done, .prOpen, .tweaking, .draftReady, .inReview, .merged, .notMerged: return true
        default: return false
        }
    }

    /// The words for the phase. `done` reads "Opening PR" until the item closes; closed, it is a legacy delivery.
    public func label(closed: Bool = false) -> String {
        switch self {
        case .planning: return "Planning"
        case .awaitingApproval: return "Waiting for your approval"
        case .ready: return "Ready"
        case .implementing: return "Building"
        case .verifying: return "Reviewing"
        case .done: return closed ? "Delivered" : "Opening PR"
        case .prOpen: return "PR open"
        case .tweaking: return "Making changes"
        case .draftReady: return "Draft ready"
        case .inReview: return "In review"
        case .merged: return "Merged"
        case .notMerged: return "Closed, not merged"
        case .cancelled: return "Cancelled"
        }
    }

    public var label: String { label() }

    /// Words for a phase the app does not know yet (a newer daemon): "some_phase" reads "Some phase".
    public static func label(_ raw: String, closed: Bool = false) -> String {
        if let p = WorkPhase(rawValue: raw) { return p.label(closed: closed) }
        let words = raw.replacingOccurrences(of: "_", with: " ")
        return words.prefix(1).uppercased() + words.dropFirst()
    }

    /// Whether the item ended: cancelled, merged, closed unmerged, or a legacy delivery.
    public static func isEnded(_ raw: String, closed: Bool) -> Bool {
        switch WorkPhase(rawValue: raw) {
        case .cancelled, .merged, .notMerged: return true
        case .done: return closed
        default: return false
        }
    }
}

/// One step of the phase stepper.
public struct WorkStep: Equatable, Sendable {
    public enum State: String, Sendable { case done, current, upcoming }
    public let phase: WorkPhase
    public let label: String
    public let state: State
}

/// The stepper for a work item: every step marked done, current or upcoming. A cancelled or not merged item has
/// no current step; a paused one keeps its step and says so.
public struct WorkStepper: Equatable, Sendable {
    public let steps: [WorkStep]
    public let cancelled: Bool
    /// The pull request was closed without being merged.
    public let notMerged: Bool
    public let paused: Bool
    /// "Planning", or "Planning · paused", or "Cancelled".
    public let caption: String

    public init(phase: String, paused: Bool = false, closed: Bool = false) {
        let current = WorkPhase(rawValue: phase)
        let isCancelled = current == .cancelled
        let isNotMerged = current == .notMerged
        let stopped = isCancelled || isNotMerged
        let isPaused = paused && !stopped
        // A legacy delivery has every step up to Reviewing behind it and none after.
        let reached = WorkPhase.isLegacyDelivery(phase, closed: closed) ? WorkPhase.steps.firstIndex(of: .verifying).map { $0 + 1 } : nil
        let index = WorkPhase.stepIndex(of: phase, closed: closed) ?? reached
        cancelled = isCancelled
        notMerged = isNotMerged
        self.paused = isPaused
        steps = WorkPhase.steps.enumerated().map { i, p in
            let state: WorkStep.State
            if let index, !stopped { state = i < index ? .done : (i == index && reached == nil ? .current : .upcoming) } else { state = .upcoming }
            return WorkStep(phase: p, label: p.label, state: state)
        }
        caption = WorkPhase.label(phase, closed: closed) + (isPaused ? " · paused" : "")
    }
}

// MARK: Work item

/// One work item, from GET /v1/work (a summary) or the `work` of a detail.
public struct WorkItem: Identifiable, Equatable, Sendable {
    public let id: String
    public let title: String
    public let repo: String
    public let base: String
    public let objective: String
    public let shape: String
    public let autonomy: Int
    public let phase: String
    public let paused: Bool
    public let managerSession: String
    public let workerSession: String
    public let planVersion: Int
    public let approvedVersion: Int
    public let createdAt: String
    public let updatedAt: String
    public let closed: Bool
    /// Open items waiting on the owner (summaries only; a detail carries them as `needs_you`).
    public var needsYou: Int
    /// The manager session's status (summaries only).
    public let managerStatus: String
    /// The planner's model and effort when the daemon reports them (`planner_model`, else `manager_model`); empty otherwise.
    public let plannerModel: String
    public let plannerEffort: String
    /// Pieces done of all pieces, when the daemon sends a plan graph; nil otherwise. Read tolerantly.
    public let pieces: PieceProgress?
    /// Messages from the planner the owner has not seen (0 from a daemon that does not send it).
    public let chatUnread: Int
    /// What kind of request it was ("New feature", "Fix"), set by the planner when it delivers; empty until then.
    public let typeLabel: String

    public init?(_ j: JSON) {
        let id = j.str("id")
        guard !id.isEmpty else { return nil }
        self.id = id
        chatUnread = Int(j.int("chat_unread") ?? 0)
        typeLabel = j.str("type_label")
        title = j.str("title").isEmpty ? "Work" : j.str("title")
        repo = j.str("repo")
        base = j.str("base")
        objective = j.str("objective")
        shape = j.str("shape")
        autonomy = Int(j.int("autonomy") ?? 0)
        phase = j.str("phase")
        paused = j.bool("paused")
        managerSession = j.str("manager_session")
        workerSession = j.str("worker_session")
        planVersion = Int(j.int("plan_version") ?? 0)
        approvedVersion = Int(j.int("approved_version") ?? 0)
        createdAt = j.str("created_at")
        updatedAt = j.str("updated_at")
        closed = j.bool("closed")
        needsYou = Int(j.int("needs_you") ?? 0)
        managerStatus = j.str("manager_status")
        plannerModel = j.str("planner_model").isEmpty ? j.str("manager_model") : j.str("planner_model")
        plannerEffort = j.str("planner_effort").isEmpty ? j.str("manager_effort") : j.str("planner_effort")
        pieces = PieceProgress(j)
    }

    public var phaseLabel: String { WorkPhase.label(phase, closed: closed) }
    public var isCancelled: Bool { phase == WorkPhase.cancelled.rawValue }
    /// Closed and cancelled items accept no changes.
    public var isReadOnly: Bool { closed || isCancelled }
    public var phaseWithPause: String { paused && !isCancelled ? phaseLabel + " · paused" : phaseLabel }

    /// Whether anything is running for it: the manager mid-turn, or the work in its building phases.
    public var isWorking: Bool {
        guard !isReadOnly, !paused else { return false }
        return managerStatus == "working" || phase == WorkPhase.implementing.rawValue || phase == WorkPhase.verifying.rawValue
    }

    /// The plan card's "Start a separate session" button: only before a worker has been started.
    public var canStartSeparateSession: Bool { !isReadOnly && workerSession.isEmpty }

    public var searchText: String {
        [title, repo, objective, phaseLabel].joined(separator: " ").lowercased()
    }
}

/// The plan as one version of it.
public struct WorkPlan: Identifiable, Equatable, Sendable {
    public let version: Int
    public let body: String
    public let changeNote: String
    public let changeClass: String
    /// current, proposed, superseded or rejected.
    public let state: String
    public let createdAt: String
    public var id: Int { version }

    public init?(_ j: JSON) {
        let v = Int(j.int("version") ?? 0)
        guard v > 0 else { return nil }
        version = v
        body = j.str("body")
        changeNote = j.str("change_note")
        changeClass = j.str("change_class")
        state = j.str("state")
        createdAt = j.str("created_at")
    }

    public var isProposed: Bool { state == "proposed" }
}

/// One ledger entry. `data` depends on the kind (docs/work.md); the typed fields below are read from it.
public struct WorkEntry: Identifiable, @unchecked Sendable {
    public let id: Int64
    public let at: String
    public let kind: String
    public let fromRole: String
    public let toRole: String
    public let title: String
    public let cls: String
    public let body: String
    public let replyTo: Int64
    public let deliveredAt: String
    public let resolvedAt: String
    public let data: JSON

    public init?(_ j: JSON) {
        guard let id = j.int("id"), id > 0 else { return nil }
        self.id = id
        at = j.str("at")
        kind = j.str("kind")
        fromRole = j.str("from_role")
        toRole = j.str("to_role")
        title = j.str("title")
        cls = j.str("class")
        body = j.str("body")
        replyTo = j.int("reply_to") ?? 0
        deliveredAt = j.str("delivered_at")
        resolvedAt = j.str("resolved_at")
        data = j.obj("data")
    }

    public var isOpen: Bool { resolvedAt.isEmpty }
    /// An item the owner has to act on: an unanswered question or an unanswered approval request.
    public var needsOwner: Bool { isOpen && (kind == "owner_question" || kind == "approval_request") }

    /// The questions of an `owner_question`, in the shape the chat question card draws.
    public var questions: [ChatQuestion] { data.list("questions").map(ChatQuestion.init) }
    public var context: String { data.str("context").isEmpty ? body : data.str("context") }
    /// The plan version an approval request or plan revision names.
    public var version: Int { Int(data.int("version") ?? 0) }
    /// `handoff`, `plan_revision` or `budget` for an approval request.
    public var approvalKind: String { data.str("kind") }
    /// The skills the plan gives its builders, when the daemon names them (`data.skills`); empty otherwise.
    public var approvalSkills: [ApprovalSkill] { ApprovalSkill.list(data) }
    /// The manager's final report: a checkpoint with `data.completion`.
    public var isCompletion: Bool { kind == "checkpoint" && data.bool("completion") }
    /// A budget approval: the worker was not started because the monthly budget warning is active.
    public var isBudgetRequest: Bool { kind == "approval_request" && approvalKind == "budget" }
    /// A budget approval raised by the cost cap (100% of the cap): approving may raise the cap.
    public var isCostCapRequest: Bool { isBudgetRequest && data.bool("cost_cap") }
    /// The master asks to start an errand for side work: one agent, working at once, once you approve.
    public var isErrandRequest: Bool { kind == "approval_request" && approvalKind == "errand" }
    /// The errand's short name, what it is asked to do and why the master wants it (`data.title`, `prompt`, `reason`).
    public var errandTitle: String { data.str("title") }
    public var errandPrompt: String { data.str("prompt") }
    public var errandReason: String { data.str("reason") }
    /// The 80% warning of the cost cap.
    public var isCostCapWarning: Bool { kind == "checkpoint" && data.str("checkpoint_kind") == "cost_cap" }
    /// The loop guard's question: Continue, Redirect or Cancel the work.
    public var isLoopGuard: Bool { kind == "owner_question" && data.str("kind") == "loop_guard" }
    /// The owner's message to the worker, mirrored to the manager.
    public var isMirroredOwnerMessage: Bool { kind == "directive" && data.bool("mirrored") }
    /// The manager refreshed its checkout of the worker's branch.
    public var isRefresh: Bool { kind == "progress" && data.bool("refreshed") }
    /// The warning text of a budget approval request.
    public var budgetWarning: String { data.str("warning").isEmpty ? body : data.str("warning") }
    /// "A session was closed": an owner question whose options are Resume, Restart the session and Close the work.
    public var isSessionClosed: Bool { kind == "owner_question" && data.str("kind") == "session_closed" }
    /// The worker's question, for a `consult`.
    public var consultQuestion: String { data.str("question").isEmpty ? body : data.str("question") }
    public var consultKind: String { data.str("kind") }
}

/// The worker's consults with the manager.
public enum WorkConsult {
    /// "plan_gap" reads "Plan gap"; empty for no kind.
    public static func kindLabel(_ raw: String) -> String {
        guard !raw.isEmpty else { return "" }
        let words = raw.replacingOccurrences(of: "_", with: " ")
        return words.prefix(1).uppercased() + words.dropFirst()
    }

    /// The manager's reply to a consult, from the entries held, if one is there.
    public static func answer(to consult: WorkEntry, in entries: [WorkEntry]) -> WorkEntry? {
        entries.last { $0.kind == "consult_answer" && $0.replyTo == consult.id }
    }

    /// Every consult's reply by the consult's id, the newest when there are several, as `answer(to:in:)` finds it. O(n),
    /// so a list of rows looks each answer up once instead of searching the ledger per row.
    public static func answers(in entries: [WorkEntry]) -> [Int64: WorkEntry] {
        var out: [Int64: WorkEntry] = [:]
        for e in entries where e.kind == "consult_answer" { out[e.replyTo] = e }
        return out
    }
}

/// The manager's closing report, shown on its own card once the work is done.
public enum WorkReport {
    public static func final(_ entries: [WorkEntry], phase: String) -> WorkEntry? {
        guard WorkPhase(rawValue: phase)?.masterFinished == true else { return nil }
        return entries.last { $0.isCompletion }
    }
}

/// Words on the work menu. Resume also reopens a session closed by hand.
public enum WorkMenuText {
    public static func pauseTitle(paused: Bool) -> String { paused ? "Resume Commission" : "Pause Commission" }
    public static let resumeHelp = "Resume also reopens a master or builder that was closed by hand."
    /// The roles that can be restarted: the manager always, the worker once one has been started.
    public static func restartRoles(workerSession: String) -> [String] { workerSession.isEmpty ? ["manager"] : ["manager", "worker"] }
    public static func restartTitle(_ role: String) -> String { "Restart " + (role == "worker" ? "Builder" : "Master") }
}

// MARK: Detail

/// GET /v1/work/{id}. Two details are equal when the daemon sent the same JSON.
public struct WorkDetail: Sendable, Equatable {
    public let work: WorkItem
    public let level: Int
    public let policyName: String
    /// The job's eight dials, as stored; nil from a daemon that does not send them.
    public let dials: WorkDials?
    public let plan: WorkPlan?
    public let proposed: WorkPlan?
    public let openItems: [WorkEntry]
    public let needsYou: Int
    /// The worker's consults the manager has not answered. They wait on the manager, not on the owner.
    public let openConsults: [WorkEntry]
    /// The work's sessions, as session rows (the app maps them with its own Session type).
    public let sessions: [SessionRow]
    /// Messages from the planner the owner has not seen yet.
    public let chatUnread: Int
    public let costText: String
    public let costMicros: Int64?
    public let costLowerBound: Bool
    /// The cost cap in force (the item's own or the setting): micro-dollars, its text ("$5.00") and the share spent.
    public let capMicros: Int64?
    public let capLabel: String
    public let capPercent: Int?
    /// What the orchestrator reports about the item; nil from a daemon that does not send it.
    public let health: WorkSupervision.Health?
    /// Pieces done of all pieces when the daemon sends a plan graph (read tolerantly; nil without one).
    public let pieces: PieceProgress?
    /// The plan graph as a board of pieces; nil without a graph.
    public let board: PieceBoard?
    /// What planning was expected to cost and take; nil from a commission without an estimate.
    public let planningEstimate: PlanningEstimate?
    /// The pull requests the daemon lists as delivered (`deliverables`).
    public let deliverables: [DeliverableInfo]
    /// Other work in the same repo that touches the same files; empty from an older daemon.
    public let overlaps: [WorkOverlap]
    private let source: Source

    /// The detail's JSON as the daemon sent it, kept for equality.
    private struct Source: @unchecked Sendable {
        let json: JSON
    }

    /// A session row kept as the daemon sent it.
    public struct SessionRow: @unchecked Sendable {
        public let json: JSON
        public var id: String { json.str("id") }
        public var role: String { json.str("role") }
    }

    public init?(_ j: JSON) {
        guard var item = WorkItem(j.obj("work")) else { return nil }
        let needs = Int(j.int("needs_you") ?? 0)
        item.needsYou = needs
        work = item
        let policy = j.obj("policy")
        level = Int(policy.int("level") ?? Int64(item.autonomy))
        policyName = policy.str("name")
        dials = policy["dials"] is JSON ? WorkDials(policy.obj("dials")) : nil
        plan = j["plan"] is JSON ? WorkPlan(j.obj("plan")) : nil
        proposed = j["proposed_plan"] is JSON ? WorkPlan(j.obj("proposed_plan")) : nil
        openItems = j.list("open_items").compactMap(WorkEntry.init)
        needsYou = needs
        openConsults = j.list("open_consults").compactMap(WorkEntry.init)
        sessions = j.list("sessions").map(SessionRow.init)
        chatUnread = j.int("chat_unread").map { Int($0) } ?? item.chatUnread
        let cost = j.obj("cost")
        costText = spendText(cost.str("cost"))
        costMicros = cost.int("cost_micros")
        costLowerBound = cost.bool("lower_bound")
        capMicros = cost.int("cap_micros")
        capLabel = cost.str("cap")
        capPercent = cost.int("percent").map { Int($0) }
        health = WorkSupervision.Health(j.obj("health"))
        pieces = PieceProgress(j) ?? item.pieces
        board = PieceBoard(detail: j)
        planningEstimate = PlanningEstimate(j.obj("planning_estimate"))
        deliverables = DeliverableInfo.list(j)
        overlaps = WorkOverlap.list(j)
        source = Source(json: j)
    }

    /// The same detail with every planner message read, so the badge clears before the daemon answers.
    public func chatRead() -> WorkDetail {
        var j = source.json
        j["chat_unread"] = 0
        return WorkDetail(j) ?? self
    }

    public static func == (a: WorkDetail, b: WorkDetail) -> Bool {
        (a.source.json as NSDictionary).isEqual(to: b.source.json)
    }

    /// "$1.20", "at least $1.20" when some sessions were not priced, "unavailable" when none were.
    public var costLabel: String {
        costLowerBound && costText != "unavailable" ? "at least " + costText : costText
    }

    /// "$1.20 of $5.00 (24%)", nil without a cap.
    public var costCapLine: String? { WorkCostCap.line(cost: costLabel, cap: capLabel, percent: capPercent) }
    /// The cap in dollars, for suggesting a raise.
    public var capUSD: Double? { capMicros.map { Double($0) / 1_000_000 } }
}

// MARK: Ledger cursor

/// The ledger as the app holds it: oldest first, merged by entry id so that a page fetched twice, or an
/// event and a fetch that overlap, never duplicate a row. `last` is the cursor to pass as `after`.
public struct WorkFeed: Sendable {
    public private(set) var entries: [WorkEntry] = []
    public private(set) var last: Int64 = 0

    public init() {}

    /// Adds a page from GET .../entries: `{entries, last}`. Returns whether anything changed: an entry was new
    /// or the cursor moved. When nothing did, the value is left untouched.
    @discardableResult
    public mutating func merge(page: JSON) -> Bool {
        merge(page.list("entries").compactMap(WorkEntry.init), last: page.int("last"))
    }

    @discardableResult
    public mutating func merge(_ more: [WorkEntry], last newLast: Int64? = nil) -> Bool {
        var known = Set(entries.map(\.id))
        let fresh = more.filter { known.insert($0.id).inserted }
        let nextLast = max(last, newLast ?? 0, fresh.map(\.id).max() ?? 0)
        guard !fresh.isEmpty || nextLast != last else { return false }
        if !fresh.isEmpty { entries = (entries + fresh).sorted { $0.id < $1.id } }
        last = nextLast
        return true
    }

    /// The path to fetch what came after the cursor.
    public func path(work id: String, limit: Int = 200) -> String {
        "/v1/work/\(id)/entries?after=\(last)&limit=\(limit)"
    }

    public mutating func reset() { self = WorkFeed() }
}

// MARK: Needs you

public enum WorkNeeds {
    /// The open items the owner has to act on, oldest first. Questions and approval requests only.
    public static func items(_ open: [WorkEntry]) -> [WorkEntry] {
        open.filter(\.needsOwner).sorted { $0.id < $1.id }
    }

    /// How many things wait on the owner for a work item; a closed or cancelled one waits on nobody.
    public static func count(_ open: [WorkEntry], work: WorkItem?) -> Int {
        if let work, work.isReadOnly { return 0 }
        return items(open).count
    }

    /// The total for the dock badge over a list of work summaries.
    public static func total(_ works: [WorkItem]) -> Int {
        works.filter { !$0.isReadOnly }.reduce(0) { $0 + $1.needsYou }
    }

    /// Stalled and violation entries that came after `dismissed`, newest first, at most `limit`.
    public static func notices(_ entries: [WorkEntry], after dismissed: Int64 = 0, limit: Int = 3) -> [WorkEntry] {
        Array(entries.filter { ($0.kind == "stalled" || $0.kind == "violation") && $0.id > dismissed }
            .sorted { $0.id > $1.id }.prefix(limit))
    }

    /// The heading of a stalled or violation notice: the cause the daemon gave, else a plain word.
    public static func noticeTitle(_ e: WorkEntry) -> String {
        if e.kind == "violation" { return "Read-only violation" }
        return e.title.isEmpty ? "Stalled" : e.title
    }

    /// The text of a system notification for a `notify` event about work, from its `entry` kind.
    public static func notification(entryKind: String) -> String {
        switch entryKind {
        case "owner_question": return "Needs your decision"
        case "approval_request": return "Plan ready for your approval"
        case "stalled", "violation": return "Needs your attention"
        case "checkpoint": return "Update on your commission"
        default: return "Needs you"
        }
    }

    /// The text of a notification when the ledger entry behind it is known: a budget approval is not
    /// a plan approval, and the closing checkpoint means the request was delivered.
    public static func notification(entry: WorkEntry) -> String {
        if entry.isCompletion { return "Delivered" }
        if entry.isBudgetRequest { return "Needs your approval to continue" }
        if entry.isErrandRequest { return "The master wants to start an errand" }
        if entry.kind == "approval_request" && entry.approvalKind == "plan_revision" { return "Plan change needs your approval" }
        if entry.isCostCapWarning { return "Close to your budget" }
        return notification(entryKind: entry.kind)
    }
}

// MARK: Autonomy

/// What the policy lets the planner do about one kind of decision.
public struct WorkGate: Equatable, Sendable {
    public enum Disposition: String, Sendable { case decide, inform, ask }
    public let disposition: Disposition
    /// What an important decision becomes, when that differs (small assumptions are told, important ones asked).
    public let ifImportant: Disposition?
    public let note: String

    init?(_ j: JSON) {
        guard let d = Disposition(rawValue: j.str("disposition")) else { return nil }
        disposition = d
        ifImportant = Disposition(rawValue: j.str("if_important"))
        note = j.str("note")
    }

    public init(_ disposition: Disposition, ifImportant: Disposition? = nil, note: String = "") {
        self.disposition = disposition
        self.ifImportant = ifImportant
        self.note = note
    }
}

/// A slider position as GET /v1/work/policy describes it.
public struct WorkPreset: Equatable, Sendable {
    public let level: Int
    public let name: String
    public let decidesAlone: [String]
    public let decidesAndTells: [String]
    public let asksFirst: [String]
    public let discovery: String
    public let questions: String
    public let planDetail: String
    public let supervision: String
    /// What the policy lets it do for each decision class, as the daemon resolved it.
    public let gates: [String: WorkGate]
    /// The eight dials the preset sets; nil from a daemon without dials.
    public let dials: WorkDials?

    init?(_ j: JSON) {
        let level = Int(j.int("level") ?? 0)
        guard level > 0 else { return nil }
        self.level = level
        name = j.str("name")
        let g = j.obj("groups")
        decidesAlone = g.strings("decides_alone")
        decidesAndTells = g.strings("decides_and_tells")
        asksFirst = g.strings("asks_first")
        let p = j.obj("policy")
        discovery = p.str("discovery")
        questions = p.str("questions")
        planDetail = p.str("plan_detail")
        supervision = p.str("supervision")
        dials = WorkDials(p.obj("dials"))
        let raw = p.obj("gates")
        gates = Dictionary(uniqueKeysWithValues: raw.keys.compactMap { key in
            WorkGate(raw.obj(key)).map { (key, $0) }
        })
    }

    /// The three display groups in order, each with its heading. Empty groups are kept so the three always show.
    public var groups: [(title: String, items: [String])] {
        [("Decides alone", decidesAlone), ("Decides and tells you", decidesAndTells), ("Asks you first", asksFirst)]
    }
}

/// The presets of the autonomy slider.
public struct WorkPolicySet: Equatable, Sendable {
    public static let minLevel = 1
    public static let maxLevel = 9

    public let presets: [WorkPreset]
    public let defaultLevel: Int
    /// The eight fine-tuning dials in display order (GET /v1/work/policy `dials`).
    public let dialDefinitions: [WorkDial]

    public init(_ j: JSON) {
        presets = j.list("presets").compactMap(WorkPreset.init).sorted { $0.level < $1.level }
        defaultLevel = Self.clamp(Int(j.int("default") ?? 5))
        dialDefinitions = j.list("dials").compactMap(WorkDial.init)
    }

    public init(presets: [WorkPreset] = [], defaultLevel: Int = 5, dialDefinitions: [WorkDial] = []) {
        self.presets = presets
        self.defaultLevel = Self.clamp(defaultLevel)
        self.dialDefinitions = dialDefinitions
    }

    public static func clamp(_ level: Int) -> Int { min(max(level, minLevel), maxLevel) }

    /// The level after moving `delta` detents; stops at the ends.
    public static func step(_ level: Int, by delta: Int) -> Int { clamp(level + delta) }

    /// A level saved before the slider had nine positions (it had five) moves to the same preset:
    /// n becomes 2n-1. `scale` is the number of positions the level was saved under; nil means the old five.
    public static func migrated(_ level: Int, scale: Int?) -> Int {
        guard scale != maxLevel, (1...5).contains(level) else { return level }
        return 2 * level - 1
    }

    /// A level out of range (0 means unset) falls back to the default.
    public func resolve(_ level: Int) -> Int { (Self.minLevel...Self.maxLevel).contains(level) ? level : defaultLevel }

    public func preset(_ level: Int) -> WorkPreset? { presets.first { $0.level == level } }

    public func name(_ level: Int) -> String {
        preset(level)?.name ?? ["Free rein", "Hands off", "Light touch", "Plan check", "Balanced", "Careful", "Close", "Very close", "Strict"][Self.clamp(level) - 1]
    }

    /// The summary groups for a level; three empty groups when the presets have not loaded.
    public func groups(_ level: Int) -> [(title: String, items: [String])] {
        preset(level)?.groups ?? [("Decides alone", []), ("Decides and tells you", []), ("Asks you first", [])]
    }
}

// MARK: Plan diff

/// A line of a diff between two plan versions.
public struct PlanDiffLine: Equatable, Sendable {
    public enum Kind: String, Sendable { case same, added, removed }
    public let kind: Kind
    public let text: String
}

public enum PlanDiff {
    /// Lines of a text; the empty text has none.
    public static func lines(_ text: String) -> [String] {
        text.isEmpty ? [] : text.components(separatedBy: "\n")
    }

    /// A line diff from `old` to `new` by longest common subsequence. Common lines at both ends are
    /// trimmed first so a long plan with a small change stays cheap; a middle too large to compare
    /// (over about four million line pairs) is shown as removed then added.
    public static func diff(old: String, new: String) -> [PlanDiffLine] {
        let a = lines(old), b = lines(new)
        var head = 0
        while head < a.count, head < b.count, a[head] == b[head] { head += 1 }
        var tail = 0
        while tail < a.count - head, tail < b.count - head, a[a.count - 1 - tail] == b[b.count - 1 - tail] { tail += 1 }
        let x = Array(a[head..<(a.count - tail)]), y = Array(b[head..<(b.count - tail)])
        var out = a[..<head].map { PlanDiffLine(kind: .same, text: $0) }
        out += middle(x, y)
        out += a[(a.count - tail)...].map { PlanDiffLine(kind: .same, text: $0) }
        return out
    }

    private static func middle(_ x: [String], _ y: [String]) -> [PlanDiffLine] {
        if x.isEmpty { return y.map { PlanDiffLine(kind: .added, text: $0) } }
        if y.isEmpty { return x.map { PlanDiffLine(kind: .removed, text: $0) } }
        if x.count * y.count > 4_000_000 {
            return x.map { PlanDiffLine(kind: .removed, text: $0) } + y.map { PlanDiffLine(kind: .added, text: $0) }
        }
        // table[i][j] is the length of the longest common subsequence of x[i...] and y[j...].
        let w = y.count + 1
        var table = [Int](repeating: 0, count: (x.count + 1) * w)
        for i in stride(from: x.count - 1, through: 0, by: -1) {
            for j in stride(from: y.count - 1, through: 0, by: -1) {
                table[i * w + j] = x[i] == y[j] ? table[(i + 1) * w + j + 1] + 1 : max(table[(i + 1) * w + j], table[i * w + j + 1])
            }
        }
        var out: [PlanDiffLine] = []
        var i = 0, j = 0
        while i < x.count, j < y.count {
            if x[i] == y[j] {
                out.append(PlanDiffLine(kind: .same, text: x[i])); i += 1; j += 1
            } else if table[(i + 1) * w + j] >= table[i * w + j + 1] {
                out.append(PlanDiffLine(kind: .removed, text: x[i])); i += 1
            } else {
                out.append(PlanDiffLine(kind: .added, text: y[j])); j += 1
            }
        }
        while i < x.count { out.append(PlanDiffLine(kind: .removed, text: x[i])); i += 1 }
        while j < y.count { out.append(PlanDiffLine(kind: .added, text: y[j])); j += 1 }
        return out
    }

    /// "+3 −1 lines", or "No changes".
    public static func summary(_ diff: [PlanDiffLine]) -> String {
        let added = diff.filter { $0.kind == .added }.count, removed = diff.filter { $0.kind == .removed }.count
        if added == 0 && removed == 0 { return "No changes" }
        return "+\(added) −\(removed) line\(added + removed == 1 ? "" : "s")"
    }
}

// MARK: Sidebar

/// How the sidebar lists work next to sessions. A work row is selected by the id "w:<work id>".
public enum SidebarID {
    public static func work(_ id: String) -> String { "w:" + id }
    /// The work id behind a selection id, or nil for a session.
    public static func workID(_ selection: String?) -> String? {
        guard let s = selection, s.hasPrefix("w:") else { return nil }
        return String(s.dropFirst(2))
    }
}

/// One top-level row for ordering: a session that belongs to no work, or a work item.
public struct SidebarKey: Equatable, Sendable {
    public let id: String
    public let pinned: Bool
    public let rank: Int
    public let recency: Date?

    public init(id: String, pinned: Bool, rank: Int, recency: Date?) {
        self.id = id
        self.pinned = pinned
        self.rank = rank
        self.recency = recency
    }
}

public enum WorkOrder {
    /// The same scale as `SessionOrder.rank`: needs you comes with approvals (0), then working (2), then the rest (3).
    public static func rank(_ work: WorkItem) -> Int {
        if work.isReadOnly { return 3 }
        if work.needsYou > 0 { return 0 }
        return work.isWorking ? 2 : 3
    }

    /// Work items, most urgent first: needs you, then working, then the rest, each newest update first.
    public static func sorted(_ works: [WorkItem]) -> [WorkItem] {
        works.enumerated().sorted { a, b in
            let (x, y) = (a.element, b.element)
            let (rx, ry) = (rank(x), rank(y))
            if rx != ry { return rx < ry }
            let (ux, uy) = (SessionOrder.date(x.updatedAt) ?? .distantPast, SessionOrder.date(y.updatedAt) ?? .distantPast)
            if ux != uy { return ux > uy }
            return a.offset < b.offset
        }.map(\.element)
    }

    /// Top-level rows in order: pinned first, then by rank, then by recency, then as given.
    public static func order(_ keys: [SidebarKey]) -> [String] {
        keys.enumerated().sorted { a, b in
            let (x, y) = (a.element, b.element)
            if x.pinned != y.pinned { return x.pinned }
            if x.rank != y.rank { return x.rank < y.rank }
            let (px, py) = (x.recency ?? .distantPast, y.recency ?? .distantPast)
            if px != py { return px > py }
            return a.offset < b.offset
        }.map(\.element.id)
    }

    /// The rank of a session under its work item: the manager, then the worker, then sessions started from the plan.
    public static func childRank(role: String) -> Int { role == "manager" ? 0 : (role == "worker" ? 1 : 2) }

    /// A work item's sessions in display order; ties keep the order given.
    public static func sortedChildren<T>(_ items: [T], role: (T) -> String) -> [T] {
        items.enumerated().sorted { (childRank(role: role($0.element)), $0.offset) < (childRank(role: role($1.element)), $1.offset) }.map(\.element)
    }

    /// Every navigable row in display order: each top-level row followed by its children (a work
    /// item's sessions). This is what j and k, the next and previous session keys and Command-number walk.
    public static func flatten(top: [String], children: [String: [String]]) -> [String] {
        top.flatMap { [$0] + (children[$0] ?? []) }
    }
}

// MARK: Feed

/// What the activity feed can be narrowed to.
public enum WorkFeedFilter: String, CaseIterable, Sendable {
    case messages, checkpoints, decisions, plans, phase, autonomy

    public var label: String {
        switch self {
        case .messages: return "Messages"
        case .checkpoints: return "Updates"
        case .decisions: return "Decisions"
        case .plans: return "Plan changes"
        case .phase: return "Stages"
        case .autonomy: return "Involvement"
        }
    }

    /// The filter an entry kind belongs to; nil for kinds that always show (stalled, violation, unknown).
    public static func of(_ kind: String) -> WorkFeedFilter? {
        switch kind {
        case "directive", "planner_reply", "owner_answer", "owner_question", "consult", "consult_answer": return .messages
        case "checkpoint": return .checkpoints
        case "decision": return .decisions
        case "plan_revised", "approval_request", "approval": return .plans
        case "phase", "progress", "worker_idle": return .phase
        case "autonomy_changed": return .autonomy
        default: return nil
        }
    }

    public static let all = Set(WorkFeedFilter.allCases)
}

public enum WorkFeedView {
    /// A decision the manager only logged (`decide`) is noise by default.
    public static func isQuiet(_ e: WorkEntry) -> Bool { e.kind == "decision" && e.data.str("disposition") == "decide" }

    /// The entries to show, newest first. Quiet decisions are hidden unless `showQuiet`.
    public static func visible(_ entries: [WorkEntry], filters: Set<WorkFeedFilter> = WorkFeedFilter.all, showQuiet: Bool = false) -> [WorkEntry] {
        entries.filter { e in
            if !showQuiet && isQuiet(e) { return false }
            guard let f = WorkFeedFilter.of(e.kind) else { return true }
            return filters.contains(f)
        }.sorted { $0.id > $1.id }
    }

    /// One feed row: an SF Symbol, a headline, and the detail under it.
    public struct Row: Equatable, Sendable {
        public let symbol: String
        public let headline: String
        public let detail: String
        /// A small label beside the headline (a consult's kind).
        public var chip = ""
        /// A state word beside the headline ("Answered", "Waiting").
        public var state = ""
        /// Drawn dimmer: bookkeeping rather than news.
        public var quiet = false
    }

    /// `entries` is the ledger held, used to find the manager's reply to a consult.
    public static func row(_ e: WorkEntry, entries: [WorkEntry] = []) -> Row {
        let d = e.data
        switch e.kind {
        case "checkpoint" where e.isCompletion:
            return Row(symbol: "flag.checkered", headline: "Work complete" + (e.title.isEmpty ? "" : ": " + e.title), detail: e.body)
        case "consult":
            let reply = WorkConsult.answer(to: e, in: entries)
            return Row(symbol: "bubble.left.and.bubble.right", headline: "Builder asked: " + e.consultQuestion,
                       detail: reply.map { "Master answered: " + $0.body } ?? e.data.str("context"),
                       chip: WorkConsult.kindLabel(e.consultKind), state: reply == nil ? "Waiting" : "Answered")
        case "consult_answer":
            return Row(symbol: "arrowshape.turn.up.left", headline: "Master answered the builder", detail: e.body)
        case "worker_idle":
            return Row(symbol: "moon.zzz", headline: "Builder ended a turn without reporting", detail: "", quiet: true)
        case "checkpoint":
            let kind = d.str("checkpoint_kind")
            let spaced = kind.replacingOccurrences(of: "_", with: " ")
            let word = kind.isEmpty ? "Checkpoint" : spaced.prefix(1).uppercased() + spaced.dropFirst()
            if e.isCostCapWarning {
                let detail = [e.body, WorkSupervision.capText(e) ?? ""].filter { !$0.isEmpty }.joined(separator: "\n")
                return Row(symbol: "dollarsign.circle", headline: e.title.isEmpty ? word : "\(word): \(e.title)", detail: detail)
            }
            return Row(symbol: "flag", headline: e.title.isEmpty ? word : "\(word): \(e.title)", detail: e.body)
        case "decision":
            let how: String
            switch d.str("disposition") {
            case "ask": how = "Asked you"
            case "inform": how = "Decided and told you"
            default: how = "Decided"
            }
            return Row(symbol: "arrow.triangle.branch", headline: e.title.isEmpty ? how : "\(how): \(e.title)", detail: e.body)
        case "owner_question" where e.isSessionClosed:
            return Row(symbol: "exclamationmark.arrow.triangle.2.circlepath", headline: "A session was closed", detail: e.context)
        case "owner_question":
            let first = e.questions.first?.question ?? e.title
            return Row(symbol: "questionmark.bubble", headline: "Asked you: " + first, detail: e.context)
        case "owner_answer":
            if d.bool("you_decide") { return Row(symbol: "person.fill.checkmark", headline: "You left the decision to the master", detail: "") }
            return Row(symbol: "arrowshape.turn.up.left", headline: "You answered", detail: e.body)
        case "plan_revised":
            let v = e.version
            let proposed = d.str("state") == "proposed"
            return Row(symbol: "doc.text", headline: "Plan v\(v)" + (proposed ? " proposed" : " revised"), detail: e.body)
        case "approval_request":
            if e.isBudgetRequest {
                let detail = [e.budgetWarning, WorkSupervision.capText(e) ?? ""].filter { !$0.isEmpty }.joined(separator: "\n")
                return Row(symbol: "dollarsign.circle", headline: e.isCostCapRequest ? "The cost cap was reached" : "Asked you to approve starting the builder", detail: detail)
            }
            if e.isErrandRequest {
                return Row(symbol: "figure.walk", headline: "Asked to start an errand: " + e.errandTitle, detail: e.errandReason)
            }
            let what = e.approvalKind == "plan_revision" ? "a plan revision" : "the plan"
            return Row(symbol: "hand.raised", headline: "Asked you to approve \(what) (v\(e.version))", detail: "")
        case "approval" where d.str("kind") == "errand":
            return d.bool("approved")
                ? Row(symbol: "figure.walk", headline: "You approved the errand", detail: e.body)
                : Row(symbol: "xmark.seal", headline: "You declined the errand", detail: d.str("reason"))
        case "approval":
            let v = e.version
            if d.bool("approved") {
                return Row(symbol: "checkmark.seal", headline: d.bool("auto") ? "Plan v\(v) approved by the policy" : "You approved plan v\(v)", detail: "")
            }
            return Row(symbol: "xmark.seal", headline: "You rejected plan v\(v)", detail: d.str("reason"))
        case "phase":
            if d.bool("closed") { return Row(symbol: "archivebox", headline: "Closed", detail: e.body) }
            if d["paused"] != nil { return Row(symbol: d.bool("paused") ? "pause.circle" : "play.circle", headline: d.bool("paused") ? "Paused" : "Resumed", detail: e.body) }
            return Row(symbol: "arrow.right.circle", headline: e.title.isEmpty ? "Phase changed" : "Phase: " + WorkPhase.label(e.title.lowercased().replacingOccurrences(of: " ", with: "_")), detail: e.body)
        case "autonomy_changed":
            let name = d.str("name")
            return Row(symbol: "slider.horizontal.3", headline: name.isEmpty ? "Autonomy changed" : "Autonomy set to \(name)", detail: "")
        case "directive" where e.isMirroredOwnerMessage:
            let prefix = "The owner told the worker:"
            let text = e.body.hasPrefix(prefix) ? String(e.body.dropFirst(prefix.count)).trimmingCharacters(in: .whitespacesAndNewlines) : e.body
            return Row(symbol: "arrow.turn.up.right", headline: "You told the builder, and the master was told", detail: text)
        case "directive":
            let from = e.fromRole == "owner" ? "You to the master" : (e.title.isEmpty ? "Message to the master" : e.title)
            return Row(symbol: "text.bubble", headline: from, detail: e.body)
        case "stalled":
            let rounds = WorkSupervision.loopRounds(e)
            let detail = ([e.body] + rounds).filter { !$0.isEmpty }.joined(separator: "\n")
            return Row(symbol: "exclamationmark.triangle", headline: "Stalled: " + WorkNeeds.noticeTitle(e), detail: detail)
        case "violation":
            return Row(symbol: "lock.trianglebadge.exclamationmark", headline: e.title.isEmpty ? "Read-only violation" : e.title, detail: e.body)
        case "progress" where e.isRefresh:
            let sha = String(d.str("sha").prefix(7))
            return Row(symbol: "arrow.triangle.2.circlepath", headline: sha.isEmpty ? "Master refreshed its checkout" : "Master refreshed its checkout to " + sha,
                       detail: d.str("ref"))
        case "progress":
            if d.bool("pr_ended") { return Row(symbol: "arrow.triangle.merge", headline: "The builder's pull request ended", detail: e.body) }
            if d.bool("done") {
                let detail = [d.str("summary"), d.str("verification")].filter { !$0.isEmpty }.joined(separator: "\n")
                return Row(symbol: "checkmark.circle", headline: "Builder reports done", detail: detail)
            }
            if !d.str("milestone").isEmpty { return Row(symbol: "target", headline: "Builder milestone: " + d.str("milestone"), detail: d.str("summary")) }
            if e.title == "Worker started" {
                let v = d.int("plan_version") ?? 0
                let on = d.str("branch").isEmpty ? "" : " on " + d.str("branch")
                return Row(symbol: "play.circle", headline: "Builder started", detail: (v > 0 ? "Plan v\(v)" : "The plan") + on)
            }
            if e.title.hasSuffix(" restarted") { return Row(symbol: "arrow.clockwise.circle", headline: e.title, detail: e.body) }
            return Row(symbol: "info.circle", headline: e.title.isEmpty ? "Progress" : e.title, detail: e.body)
        default:
            return Row(symbol: "circle", headline: e.title.isEmpty ? e.kind : e.title, detail: e.body)
        }
    }
}

// MARK: Relative time

public enum RelativeTime {
    /// "just now", "5m ago", "2h ago", "3d ago"; an unreadable time is "".
    public static func text(_ iso: String, now: Date = Date()) -> String {
        guard let date = SessionOrder.date(iso) else { return "" }
        return text(from: date, now: now)
    }

    public static func text(from date: Date, now: Date = Date()) -> String {
        let s = Int(now.timeIntervalSince(date))
        if s < 45 { return "just now" }
        if s < 3600 { return "\(max(1, (s + 30) / 60))m ago" }
        if s < 86_400 { return "\(s / 3600)h ago" }
        return "\(s / 86_400)d ago"
    }
}

// MARK: Roles

/// How a session's role and a chat message's source read in the app.
public enum WorkRole {
    /// Roles whose sessions are chat-only and fixed: no terminal view, no other tool, no permission mode
    /// switching. The daemon enforces it (`sessions.Restricted`); the header uses this to hide the controls.
    public static func isRestricted(role: String, policy: String) -> Bool {
        role == "manager" || role == "worker" || policy == "readonly"
    }

    /// Whether the app offers to change a session's model. A builder or reviewer runs on the model its
    /// commission chose, so the control is hidden for them. The planner may switch, within Claude (see
    /// `modelTool`). Retry stays.
    public static func canChangeModel(role: String) -> Bool { role != "worker" && role != "reviewer" }

    /// The only tool a role's model may come from: the planner stays on Claude. Nil means any tool.
    public static func modelTool(role: String) -> String? { role == "manager" ? "claude" : nil }

    /// The line under a worker's composer: what you type there reaches the manager too.
    public static func composerHint(role: String) -> String? {
        role == "worker" ? "Messages you send here are also passed to the master." : nil
    }

    public static func chip(_ role: String) -> String? {
        switch role {
        case "manager": return "Master"
        case "worker": return "Builder"
        case "quick": return "Errand"
        default: return nil
        }
    }

    /// How a role value reads as a row of an analytics table. The values themselves stay as the daemon
    /// sends them; any other value (such as "ordinary") is shown as it is.
    public static func analyticsLabel(_ value: String) -> String {
        switch value {
        case "manager", "worker", "quick": return chip(value) ?? value
        case "reviewer": return agentName(value)
        default: return value
        }
    }

    /// A message from an agent or the system begins with a tag such as "[from manager · #17]" (the daemon
    /// adds it so a thread rebuilt from the transcript still says who wrote it). The row shows its own
    /// label, so the tag is dropped from the text. Text without a leading "[from ...]" is left alone.
    public static func stripSourceTag(_ text: String) -> String {
        let t = text.drop { $0 == " " || $0 == "\n" }
        guard t.hasPrefix("[from "), let end = t.firstIndex(of: "]") else { return text }
        return String(t[t.index(after: end)...]).trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// The label of a chat row that did not come from the owner; nil for the owner's own messages.
    /// The status line of a planner, builder or reviewer on the request page. Their session sits at "waiting"
    /// between messages while nobody waits on the owner, so that reads "Idle"; a pending permission prompt
    /// (status "approval") is the one case that really needs the owner.
    public static func agentStatusWords(role: String, status: String) -> String {
        let workAgent = ["manager", "worker", "reviewer"].contains(role)
        if workAgent, status == "waiting" { return "Idle" }
        return StatusGlyph.words(status)
    }

    /// The name of an agent on the request page.
    public static func agentName(_ role: String) -> String {
        switch role {
        case "manager": return "Master"
        case "worker": return "Builder"
        case "reviewer": return "Reviewer"
        default: return "Helper"
        }
    }

    public static func sourceLabel(_ source: String) -> String? {
        switch source {
        case "", "owner": return nil
        case "manager": return "From master"
        case "worker": return "From builder"
        case "reviewer": return "From reviewer"
        case "system": return "System"
        default: return "From " + source
        }
    }
}

// MARK: Cost split

/// How a work item's spend divides between its manager and its worker.
public enum WorkCostSplit {
    public struct Split: Equatable, Sendable {
        public let manager: Double
        public let worker: Double
        public var total: Double { manager + worker }
        /// The worker's part of the two, 0 to 100.
        public var workerShare: Int { total > 0 ? Int((worker / total * 100).rounded()) : 0 }
    }

    /// Adds up the cost of each role's sessions. A session with no cost yet counts as nothing; roles
    /// other than manager and worker are left out. nil when neither role has a cost to show.
    public static func split(_ sessions: [(role: String, cost: Double?)]) -> Split? {
        var manager = 0.0, worker = 0.0, seen = false
        for s in sessions {
            guard let c = s.cost else { continue }
            switch s.role {
            case "manager": manager += c; seen = true
            case "worker": worker += c; seen = true
            default: break
            }
        }
        return seen ? Split(manager: manager, worker: worker) : nil
    }

    /// "Planner $1.20 · Builder $3.40 (74%)"; the builder part is left out until there is a worker.
    public static func text(_ split: Split, hasWorker: Bool) -> String {
        var out = "Master " + Money.usd(split.manager)
        if hasWorker { out += " · Builder " + Money.usd(split.worker) + " (\(split.workerShare)%)" }
        return out
    }
}

/// One skill an approval request says the builders get: `data.skills: [{id, name, read_only}]`.
public struct ApprovalSkill: Identifiable, Equatable, Sendable {
    public let id: String
    public let name: String
    public let readOnly: Bool

    public static func list(_ data: JSON) -> [ApprovalSkill] {
        data.list("skills").compactMap { j in
            let id = j.str("id")
            guard !id.isEmpty else { return nil }
            return ApprovalSkill(id: id, name: j.str("name").isEmpty ? id : j.str("name"), readOnly: j.bool("read_only"))
        }
    }
}
