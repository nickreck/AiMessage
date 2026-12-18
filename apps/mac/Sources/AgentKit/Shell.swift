import Foundation

// The business shell's navigation and the data behind Home, Projects and the request cards.
// Pure logic only; the views are in Sources/AiMessage.

// MARK: Pages

/// The pages of the left navigation that are not a request or a session.
public enum ShellPage: String, CaseIterable, Sendable {
    case home, needs, projects, history

    public var title: String {
        switch self {
        case .home: return "Home"
        case .needs: return "Needs you"
        case .projects: return "Projects"
        case .history: return "History"
        }
    }

    public var symbol: String {
        switch self {
        case .home: return "house"
        case .needs: return "bell.badge"
        case .projects: return "folder"
        case .history: return "clock.arrow.circlepath"
        }
    }
}

extension SidebarID {
    /// A page is selected by "p:<name>", as a request is by "w:<id>".
    public static func page(_ p: ShellPage) -> String { "p:" + p.rawValue }

    public static func pageOf(_ selection: String?) -> ShellPage? {
        guard let s = selection, s.hasPrefix("p:") else { return nil }
        return ShellPage(rawValue: String(s.dropFirst(2)))
    }

    /// True for any selection that is not a session: a page or a request.
    public static func isSession(_ selection: String?) -> Bool {
        guard let s = selection else { return false }
        return !s.hasPrefix("p:") && !s.hasPrefix("w:")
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

/// One row of the Requests list: a planned request, or a fast lane one.
public struct RequestRow: Identifiable, Equatable, Sendable {
    public enum Source: Equatable, Sendable {
        case work(WorkItem)
        case fast(FastLaneItem)
    }

    /// The selection id: "w:<id>" for a planned request, the session id for a fast lane one.
    public let id: String
    public let source: Source
    public let title: String
    public let project: String
    public let stage: String
    public let needsYou: Int

    public var isFast: Bool { if case .fast = source { return true } else { return false } }
}

public struct RequestGroup: Equatable, Sendable {
    public let kind: RequestGroupKind
    public let rows: [RequestRow]
    public var title: String { kind.title }
}

public enum RequestGrouping {
    public static let deliveredLimit = 5
    public static let cancelledLimit = 5

    public static func kind(of w: WorkItem) -> RequestGroupKind {
        if w.phase == WorkPhase.done.rawValue { return .delivered }
        if w.isReadOnly { return .cancelled }
        if w.needsYou > 0 { return .waiting }
        return .inProgress
    }

    /// Every delivered or closed request, newest change first, with no cut-off: what the History page lists.
    public static func past(works: [WorkItem], fast: [FastLaneItem] = [], query: String = "") -> [RequestRow] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        var rows: [(date: Date, row: RequestRow)] = []
        for w in works where [.delivered, .cancelled].contains(kind(of: w)) && (q.isEmpty || w.searchText.contains(q)) {
            rows.append((SessionOrder.date(w.updatedAt) ?? .distantPast,
                         RequestRow(id: SidebarID.work(w.id), source: .work(w), title: w.title, project: w.repo, stage: w.phaseWithPause, needsYou: 0)))
        }
        for f in fast where f.group == .delivered && (q.isEmpty || [f.name, f.project].joined(separator: " ").lowercased().contains(q)) {
            rows.append((SessionOrder.date(f.updatedAt) ?? .distantPast,
                         RequestRow(id: f.id, source: .fast(f), title: f.name, project: f.project, stage: f.stage, needsYou: 0)))
        }
        return rows.enumerated().sorted { a, b in
            a.element.date != b.element.date ? a.element.date > b.element.date : a.offset < b.offset
        }.map(\.element.row)
    }

    /// Requests in their groups, each newest change first, empty groups left out. The search narrows
    /// titles and projects. Delivered and cancelled lists are cut to the newest few; the full list is `past`.
    public static func groups(works: [WorkItem], fast: [FastLaneItem] = [], query: String = "", showClosed: Bool = true, separateWaiting: Bool = true) -> [RequestGroup] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        var buckets: [RequestGroupKind: [(date: Date, row: RequestRow)]] = [:]
        for w in works where q.isEmpty || w.searchText.contains(q) {
            let row = RequestRow(id: SidebarID.work(w.id), source: .work(w), title: w.title, project: w.repo,
                                 stage: w.phaseWithPause, needsYou: w.isReadOnly ? 0 : w.needsYou)
            var k = kind(of: w)
            if !separateWaiting && k == .waiting { k = .inProgress }
            buckets[k, default: []].append((SessionOrder.date(w.updatedAt) ?? .distantPast, row))
        }
        for f in fast where q.isEmpty || [f.name, f.project].joined(separator: " ").lowercased().contains(q) {
            let row = RequestRow(id: f.id, source: .fast(f), title: f.name, project: f.project, stage: f.stage, needsYou: f.status == "approval" && !f.exited ? 1 : 0)
            var k = f.group
            if !separateWaiting && k == .waiting { k = .inProgress }
            buckets[k, default: []].append((SessionOrder.date(f.updatedAt) ?? .distantPast, row))
        }
        // What is waiting on you comes first. Closed requests only show when asked for (the sidebar leaves them to History).
        let order: [RequestGroupKind] = showClosed ? [.waiting, .inProgress, .delivered, .cancelled] : [.waiting, .inProgress, .delivered]
        return order.compactMap { kind in
            var list = (buckets[kind] ?? []).enumerated().sorted { a, b in
                // With waiting merged into In progress, what needs you leads, then newest first.
                let (x, y) = (a.element.row.needsYou > 0, b.element.row.needsYou > 0)
                if !separateWaiting && x != y { return x }
                return a.element.date != b.element.date ? a.element.date > b.element.date : a.offset < b.offset
            }.map(\.element.row)
            if kind == .delivered { list = Array(list.prefix(deliveredLimit)) }
            if kind == .cancelled { list = Array(list.prefix(cancelledLimit)) }
            return list.isEmpty ? nil : RequestGroup(kind: kind, rows: list)
        }
    }

}

// MARK: Navigation order

public enum ShellNav {
    /// Every row j, k, next, previous and Command-number walk, top to bottom: Home, Needs you, Projects,
    /// History, then the requests as the groups list them, then the sessions of the developer view when it is shown.
    public static func order(groups: [RequestGroup], sessions: [String], developer: Bool) -> [String] {
        var ids = [SidebarID.page(.home), SidebarID.page(.needs)]
        ids += [SidebarID.page(.projects), SidebarID.page(.history)]
        ids += groups.flatMap { $0.rows.map(\.id) }
        if developer { ids += sessions }
        return ids
    }

    /// The selection after moving `delta` rows from `current`; stops at the ends, and starts at an end
    /// when nothing (or something no longer listed) is selected.
    public static func move(_ ids: [String], from current: String?, by delta: Int) -> String? {
        guard !ids.isEmpty else { return nil }
        let index = current.flatMap { c in ids.firstIndex(of: c) }.map { $0 + delta } ?? (delta > 0 ? 0 : ids.count - 1)
        return ids[max(0, min(ids.count - 1, index))]
    }

    /// The nth row (1-based) for Command-number.
    public static func jump(_ ids: [String], to n: Int) -> String? { n >= 1 && n <= ids.count ? ids[n - 1] : nil }

    /// A selection that no longer exists falls back to Home: pages always exist, a request or session must be listed.
    public static func valid(_ selection: String?, among ids: [String]) -> String? {
        guard let s = selection else { return nil }
        return ids.contains(s) || SidebarID.pageOf(s) != nil ? s : nil
    }
}

// MARK: Request summaries (Home cards and the request page header)

public struct RequestSummary: Equatable, Sendable {
    public let id: String
    public let title: String
    public let project: String
    public let stage: String
    /// 0 to 5 over WorkPhase.steps; nil for a cancelled request.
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
        let stepper = WorkStepper(phase: item.phase, paused: item.paused)
        let index = stepper.steps.firstIndex { $0.state == .current } ?? (item.phase == WorkPhase.done.rawValue ? stepper.steps.count - 1 : nil)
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

// MARK: Home lanes

public enum HomeLanes {
    public static let deliveredLimit = 6

    /// Requests that are still going (waiting for you or in progress), those waiting on you first.
    public static func inProgress(_ works: [WorkItem]) -> [WorkItem] {
        let live = works.filter { [.inProgress, .waiting].contains(RequestGrouping.kind(of: $0)) }
        return WorkOrder.sorted(live)
    }

    /// Delivered requests, newest first, at most `limit`.
    public static func delivered(_ works: [WorkItem], limit: Int = deliveredLimit) -> [WorkItem] {
        let done = works.filter { RequestGrouping.kind(of: $0) == .delivered }
        let sorted = done.enumerated().sorted { a, b in
            let (x, y) = (SessionOrder.date(a.element.updatedAt) ?? .distantPast, SessionOrder.date(b.element.updatedAt) ?? .distantPast)
            return x != y ? x > y : a.offset < b.offset
        }.map(\.element)
        return Array(sorted.prefix(limit))
    }

    /// True when nothing is being built or waiting on the owner, so Home leads with the start box.
    /// Delivered and closed requests do not count: a finished request is no reason to hide the way to start the next.
    public static func needsStart(works: [WorkItem], fast: [FastLaneItem]) -> Bool {
        inProgress(works).isEmpty && !fast.contains { $0.group == .inProgress || $0.group == .waiting }
    }
}

// MARK: Projects

public struct ProjectSummary: Identifiable, Equatable, Sendable {
    public let name: String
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
    /// Repos as projects, in the order given, then any project a request names that is no longer in the list.
    /// `spend` is dollars by work id.
    public static func summarize(repos: [(name: String, path: String)], works: [WorkItem], spend: [String: Double]) -> [ProjectSummary] {
        var names = repos.map(\.name)
        for w in works where !w.repo.isEmpty && !names.contains(w.repo) { names.append(w.repo) }
        return names.map { name in
            let mine = works.filter { $0.repo == name }
            let kinds = mine.map(RequestGrouping.kind(of:))
            return ProjectSummary(
                name: name, path: repos.first { $0.name == name }?.path ?? "",
                active: kinds.filter { $0 == .inProgress || $0 == .waiting }.count,
                delivered: kinds.filter { $0 == .delivered }.count,
                spendUSD: mine.reduce(0) { $0 + (spend[$1.id] ?? 0) },
                requestIDs: WorkOrder.sorted(mine).map(\.id))
        }
    }
}

// MARK: Empty Home

/// How the Home composer starts work: a planner writes a plan you approve, or one builder starts right away.
public enum StartMode: String, CaseIterable, Sendable {
    case plan, quick

    public var title: String { self == .plan ? "Plan first" : "Quick fix" }
    public var symbol: String { self == .plan ? "list.bullet.clipboard" : "bolt" }
    public var detail: String {
        self == .plan ? "A planner writes a plan you approve first." : "One builder starts right away, for small changes."
    }
    public var placeholder: String { self == .plan ? "Describe what you want built" : "Describe the small fix" }
    public var sendHelp: String { self == .plan ? "Start the request" : "Start the quick fix" }
}

/// The three steps the empty Home shows under its start box, in the owner's words.
public enum HomeSteps {
    public struct Step: Equatable, Sendable {
        public let symbol: String
        public let title: String
        public let detail: String
    }

    public static let all: [Step] = [
        Step(symbol: "text.cursor", title: "Describe it", detail: "Type it in the box above, in plain words."),
        Step(symbol: "checkmark.seal", title: "Approve the plan", detail: "You see the plan and its cost before any work starts."),
        Step(symbol: "shippingbox", title: "Review the result", detail: "You hear back only when a decision is yours.")
    ]
}
