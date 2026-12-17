import Foundation

// Structured work: what the app reads from /v1/work and how it is ordered, filtered and drawn.
// Pure logic only (see docs/work.md for the API); the views live in Sources/AiMessage.

// MARK: Phases

/// Where a work item is in its life. `paused` is a separate flag on the item, not a phase.
public enum WorkPhase: String, Sendable, CaseIterable {
    case planning
    case awaitingApproval = "awaiting_approval"
    case ready
    case implementing
    case verifying
    case done
    case cancelled

    /// The phases the stepper shows, in order. Cancelled is not a step: it replaces the stepper.
    public static let steps: [WorkPhase] = [.planning, .awaitingApproval, .ready, .implementing, .verifying, .done]

    public var label: String {
        switch self {
        case .planning: return "Planning"
        case .awaitingApproval: return "Needs approval"
        case .ready: return "Ready"
        case .implementing: return "Implementing"
        case .verifying: return "Verifying"
        case .done: return "Done"
        case .cancelled: return "Cancelled"
        }
    }

    /// Words for a phase the app does not know yet (a newer daemon): "some_phase" reads "Some phase".
    public static func label(_ raw: String) -> String {
        if let p = WorkPhase(rawValue: raw) { return p.label }
        let words = raw.replacingOccurrences(of: "_", with: " ")
        return words.prefix(1).uppercased() + words.dropFirst()
    }
}

/// One step of the phase stepper.
public struct WorkStep: Equatable, Sendable {
    public enum State: String, Sendable { case done, current, upcoming }
    public let phase: WorkPhase
    public let label: String
    public let state: State
}

/// The stepper for a work item: every step marked done, current or upcoming. A cancelled item has no
/// current step; a paused one keeps its step and says so.
public struct WorkStepper: Equatable, Sendable {
    public let steps: [WorkStep]
    public let cancelled: Bool
    public let paused: Bool
    /// "Planning", or "Planning · paused", or "Cancelled".
    public let caption: String

    public init(phase: String, paused: Bool = false) {
        let current = WorkPhase(rawValue: phase)
        let isCancelled = current == .cancelled
        let isPaused = paused && !isCancelled
        let index = current.flatMap { WorkPhase.steps.firstIndex(of: $0) }
        cancelled = isCancelled
        self.paused = isPaused
        steps = WorkPhase.steps.enumerated().map { i, p in
            let state: WorkStep.State
            if let index, !isCancelled { state = i < index ? .done : (i == index ? .current : .upcoming) } else { state = .upcoming }
            return WorkStep(phase: p, label: p.label, state: state)
        }
        caption = WorkPhase.label(phase) + (isPaused ? " · paused" : "")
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

    public init?(_ j: JSON) {
        let id = j.str("id")
        guard !id.isEmpty else { return nil }
        self.id = id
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
    }

    public var phaseLabel: String { WorkPhase.label(phase) }
    public var isCancelled: Bool { phase == WorkPhase.cancelled.rawValue }
    /// Closed and cancelled items accept no changes.
    public var isReadOnly: Bool { closed || isCancelled }
    public var phaseWithPause: String { paused && !isCancelled ? phaseLabel + " · paused" : phaseLabel }

    /// Whether anything is running for it: the manager mid-turn, or the work in its building phases.
    public var isWorking: Bool {
        guard !isReadOnly, !paused else { return false }
        return managerStatus == "working" || phase == WorkPhase.implementing.rawValue || phase == WorkPhase.verifying.rawValue
    }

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
    /// `handoff` or `plan_revision` for an approval request.
    public var approvalKind: String { data.str("kind") }
}

// MARK: Detail

/// GET /v1/work/{id}.
public struct WorkDetail: Sendable {
    public let work: WorkItem
    public let level: Int
    public let policyName: String
    public let plan: WorkPlan?
    public let proposed: WorkPlan?
    public let openItems: [WorkEntry]
    public let needsYou: Int
    /// The work's sessions, as session rows (the app maps them with its own Session type).
    public let sessions: [SessionRow]
    public let costText: String
    public let costMicros: Int64?
    public let costLowerBound: Bool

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
        plan = j["plan"] is JSON ? WorkPlan(j.obj("plan")) : nil
        proposed = j["proposed_plan"] is JSON ? WorkPlan(j.obj("proposed_plan")) : nil
        openItems = j.list("open_items").compactMap(WorkEntry.init)
        needsYou = needs
        sessions = j.list("sessions").map(SessionRow.init)
        let cost = j.obj("cost")
        costText = spendText(cost.str("cost"))
        costMicros = cost.int("cost_micros")
        costLowerBound = cost.bool("lower_bound")
    }

    /// "$1.20", "at least $1.20" when some sessions were not priced, "unavailable" when none were.
    public var costLabel: String {
        costLowerBound && costText != "unavailable" ? "at least " + costText : costText
    }
}

// MARK: Ledger cursor

/// The ledger as the app holds it: oldest first, merged by entry id so that a page fetched twice, or an
/// event and a fetch that overlap, never duplicate a row. `last` is the cursor to pass as `after`.
public struct WorkFeed: Sendable {
    public private(set) var entries: [WorkEntry] = []
    public private(set) var last: Int64 = 0

    public init() {}

    /// Adds a page from GET .../entries: `{entries, last}`. Returns how many entries were new.
    @discardableResult
    public mutating func merge(page: JSON) -> Int {
        merge(page.list("entries").compactMap(WorkEntry.init), last: page.int("last"))
    }

    @discardableResult
    public mutating func merge(_ more: [WorkEntry], last newLast: Int64? = nil) -> Int {
        var known = Set(entries.map(\.id))
        var added = 0
        for e in more where !known.contains(e.id) {
            known.insert(e.id)
            entries.append(e)
            added += 1
        }
        if added > 0 { entries.sort { $0.id < $1.id } }
        last = max(last, newLast ?? 0, entries.last?.id ?? 0)
        return added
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

    /// The text of a system notification for a `notify` event about work, from its `entry` kind.
    public static func notification(entryKind: String) -> String {
        switch entryKind {
        case "owner_question": return "Needs your answer"
        case "approval_request": return "Plan needs approval"
        case "stalled": return "Stalled"
        case "violation": return "Read-only violation"
        default: return "Needs you"
        }
    }
}

// MARK: Autonomy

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
    }

    /// The three display groups in order, each with its heading. Empty groups are kept so the three always show.
    public var groups: [(title: String, items: [String])] {
        [("Decides alone", decidesAlone), ("Decides and tells you", decidesAndTells), ("Asks you first", asksFirst)]
    }
}

/// The presets of the autonomy slider.
public struct WorkPolicySet: Equatable, Sendable {
    public static let minLevel = 1
    public static let maxLevel = 5

    public let presets: [WorkPreset]
    public let defaultLevel: Int

    public init(_ j: JSON) {
        presets = j.list("presets").compactMap(WorkPreset.init).sorted { $0.level < $1.level }
        defaultLevel = Self.clamp(Int(j.int("default") ?? 3))
    }

    public init(presets: [WorkPreset] = [], defaultLevel: Int = 3) {
        self.presets = presets
        self.defaultLevel = Self.clamp(defaultLevel)
    }

    public static func clamp(_ level: Int) -> Int { min(max(level, minLevel), maxLevel) }

    /// The level after moving `delta` detents; stops at the ends.
    public static func step(_ level: Int, by delta: Int) -> Int { clamp(level + delta) }

    /// A level out of range (0 means unset) falls back to the default.
    public func resolve(_ level: Int) -> Int { (Self.minLevel...Self.maxLevel).contains(level) ? level : defaultLevel }

    public func preset(_ level: Int) -> WorkPreset? { presets.first { $0.level == level } }

    public func name(_ level: Int) -> String {
        preset(level)?.name ?? ["Free rein", "Light touch", "Balanced", "Close", "Strict"][Self.clamp(level) - 1]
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
        case .checkpoints: return "Checkpoints"
        case .decisions: return "Decisions"
        case .plans: return "Plan revisions"
        case .phase: return "Phase"
        case .autonomy: return "Autonomy"
        }
    }

    /// The filter an entry kind belongs to; nil for kinds that always show (stalled, violation, unknown).
    public static func of(_ kind: String) -> WorkFeedFilter? {
        switch kind {
        case "directive", "owner_answer", "owner_question": return .messages
        case "checkpoint": return .checkpoints
        case "decision": return .decisions
        case "plan_revised", "approval_request", "approval": return .plans
        case "phase", "progress": return .phase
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
    }

    public static func row(_ e: WorkEntry) -> Row {
        let d = e.data
        switch e.kind {
        case "checkpoint":
            let kind = d.str("checkpoint_kind")
            let word = kind.isEmpty ? "Checkpoint" : kind.prefix(1).uppercased() + kind.dropFirst()
            return Row(symbol: "flag", headline: e.title.isEmpty ? word : "\(word): \(e.title)", detail: e.body)
        case "decision":
            let how: String
            switch d.str("disposition") {
            case "ask": how = "Asked you"
            case "inform": how = "Decided and told you"
            default: how = "Decided"
            }
            return Row(symbol: "arrow.triangle.branch", headline: e.title.isEmpty ? how : "\(how): \(e.title)", detail: e.body)
        case "owner_question":
            let first = e.questions.first?.question ?? e.title
            return Row(symbol: "questionmark.bubble", headline: "Asked you: " + first, detail: e.context)
        case "owner_answer":
            if d.bool("you_decide") { return Row(symbol: "person.fill.checkmark", headline: "You left the decision to the manager", detail: "") }
            return Row(symbol: "arrowshape.turn.up.left", headline: "You answered", detail: e.body)
        case "plan_revised":
            let v = e.version
            let proposed = d.str("state") == "proposed"
            return Row(symbol: "doc.text", headline: "Plan v\(v)" + (proposed ? " proposed" : " revised"), detail: e.body)
        case "approval_request":
            let what = e.approvalKind == "plan_revision" ? "a plan revision" : "the plan"
            return Row(symbol: "hand.raised", headline: "Asked you to approve \(what) (v\(e.version))", detail: "")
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
        case "directive":
            let from = e.fromRole == "owner" ? "You to the manager" : (e.title.isEmpty ? "Message to the manager" : e.title)
            return Row(symbol: "text.bubble", headline: from, detail: e.body)
        case "stalled":
            return Row(symbol: "exclamationmark.triangle", headline: e.title.isEmpty ? "Stalled" : e.title, detail: e.body)
        case "violation":
            return Row(symbol: "lock.trianglebadge.exclamationmark", headline: e.title.isEmpty ? "Read-only violation" : e.title, detail: e.body)
        case "progress":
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
    public static func chip(_ role: String) -> String? {
        switch role {
        case "manager": return "Manager"
        case "worker": return "Worker"
        case "quick": return "Quick"
        default: return nil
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
    public static func sourceLabel(_ source: String) -> String? {
        switch source {
        case "", "owner": return nil
        case "manager": return "From manager"
        case "worker": return "From worker"
        case "system": return "System"
        default: return "From " + source
        }
    }
}
