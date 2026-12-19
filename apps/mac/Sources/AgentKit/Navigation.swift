import Foundation

/// How the window lets you move between open items. The Jobs page (Factory) or Sessions page (Developer) is the home in every
/// style; the style is only the bar that shows while something is open. The same in both views.
public enum NavStyle: String, CaseIterable, Sendable {
    /// A bar names what is open; clicking it opens a searchable list.
    case switcher
    /// A strip of tabs, one per item that is going.
    case tabs
    /// No bar but a way back to the page. (Stored as "overview".)
    case overview

    public static let storageKey = "ui.navStyle"
    public static let defaultStyle = NavStyle.switcher

    /// The stored choice; anything missing or unknown (the removed sidebar style too) is the default.
    public static func resolve(stored: String?) -> NavStyle {
        stored.flatMap(NavStyle.init(rawValue:)) ?? defaultStyle
    }

    public var title: String {
        switch self {
        case .switcher: return "Switcher"
        case .tabs: return "Tabs"
        case .overview: return "Page only"
        }
    }

    public var detail: String {
        switch self {
        case .switcher: return "A bar names what is open; click it to search and switch."
        case .tabs: return "A tab for everything that is going."
        case .overview: return "No bar; go back to the page to pick something else."
        }
    }

    public var symbol: String {
        switch self {
        case .switcher: return "chevron.up.chevron.down"
        case .tabs: return "rectangle.topthird.inset.filled"
        case .overview: return "square.grid.2x2"
        }
    }
}

/// How the page and the lists are grouped. Needs me is always the first group; this is what follows.
public enum NavGrouping: String, CaseIterable, Sendable {
    case project, status, none

    public static let storageKey = "ui.grouping"
    /// The earlier on/off setting (group by repo). Read once, when no grouping has been stored.
    public static let legacyKey = "ui.groupByRepo"

    public static func resolve(stored: String?, legacyByRepo: Bool?) -> NavGrouping {
        if let stored, let g = NavGrouping(rawValue: stored) { return g }
        return legacyByRepo == false ? .none : .project
    }

    /// The menu's words; Developer calls a project a repo.
    public func title(developer: Bool) -> String {
        switch self {
        case .project: return developer ? "Repo" : "Project"
        case .status: return "Status"
        case .none: return "None"
        }
    }
}

/// Cards or rows on the page.
public enum NavPageLayout: String, CaseIterable, Sendable {
    case cards, list
    public static let storageKey = "ui.pageLayout"
    public static func resolve(stored: String?) -> NavPageLayout { stored.flatMap(NavPageLayout.init(rawValue:)) ?? .cards }
}

/// Where an item stands, for the "Show" filter. The same three states in both views.
public enum NavState: Sendable {
    case needsYou, working, finished

    /// A session: waiting or approval needs you; finished, stopped or exited is finished; anything else is working.
    public static func session(status: String, exited: Bool) -> NavState {
        if status == "finished" || status == "stopped" || exited { return .finished }
        if status == "waiting" || status == "approval" { return .needsYou }
        return .working
    }
}

/// The "Show" filter of the page and the lists.
public enum NavStateFilter: String, CaseIterable, Sendable {
    case all, needsYou, working, finished

    public var title: String {
        switch self {
        case .all: return "All"
        case .needsYou: return "Needs me"
        case .working: return "Working"
        case .finished: return "Done"
        }
    }

    /// Needs me is a decision or a result not yet opened (the Needs me group); Working and Done go by where the item stands.
    public func matches(_ entry: NavEntry) -> Bool {
        switch self {
        case .all: return true
        case .needsYou: return entry.needsMe
        case .working: return entry.state == .working
        case .finished: return entry.state == .finished
        }
    }
}

/// One thing you can open, the same shape in both views: a request in Factory, a session in Developer.
public struct NavEntry: Identifiable, Equatable, Sendable {
    public let id: String
    public let title: String
    /// The project (Factory) or repo and model (Developer).
    public let subtitle: String
    /// Where it stands, in words.
    public let status: String
    public let needsYou: Int
    public let isFinished: Bool
    /// The Factory request behind it, for its progress ring; nil for a session.
    public let request: RequestItem?
    /// The session status ("working", "waiting"...) for its dot; empty for a request.
    public let sessionStatus: String
    public let state: NavState
    /// The project or repo it belongs to (its name, not its display title).
    public let repo: String
    /// A result (delivered job, finished session) the owner has not opened yet.
    public let unseenResult: Bool

    public init(id: String, title: String, subtitle: String, status: String, needsYou: Int, isFinished: Bool,
                request: RequestItem? = nil, sessionStatus: String = "", state: NavState? = nil,
                repo: String = "", unseenResult: Bool = false) {
        self.repo = repo
        self.unseenResult = unseenResult
        self.state = state ?? (needsYou > 0 && !isFinished ? .needsYou : (isFinished ? .finished : .working))
        self.id = id
        self.title = title
        self.subtitle = subtitle
        self.status = status
        self.needsYou = needsYou
        self.isFinished = isFinished
        self.request = request
        self.sessionStatus = sessionStatus
    }

    public init(request item: RequestItem, projectTitle: String, seen: Set<String> = []) {
        self.init(id: item.id, title: item.title, subtitle: projectTitle, status: item.status, needsYou: item.needsYou,
                  isFinished: item.isFinished, request: item, repo: item.project,
                  unseenResult: item.isDelivered && !seen.contains(item.id))
    }

    /// Something waits on the owner.
    public var needsAttention: Bool { needsYou > 0 }

    /// It belongs in the "Needs me" area: a decision to make, or a result to look at.
    public var needsMe: Bool { needsAttention || unseenResult }

    /// The status line: for a result not yet opened, what to do about it.
    public var statusLine: String {
        guard unseenResult, !needsAttention else { return status }
        return (request != nil ? "Delivered" : "Finished") + " · take a look"
    }
}

/// A run of entries under one heading.
public struct NavGroup: Identifiable, Equatable, Sendable {
    public enum Kind: Sendable { case needsMe, repo, all, earlier }
    public let id: String
    public let title: String
    public let kind: Kind
    public let entries: [NavEntry]
    /// How many more there are than `entries` shows (the rest of a long group, one page at a time).
    public let hidden: Int

    public init(id: String, title: String, kind: Kind, entries: [NavEntry], hidden: Int = 0) {
        self.id = id
        self.title = title
        self.kind = kind
        self.entries = entries
        self.hidden = hidden
    }
}

/// What every style lists, as groups in the order they show: Needs me, then one group per repo (or one for all), then
/// Earlier. An entry is in exactly one group, and `ids` walks them top to bottom, so j and k agree with the screen.
public struct NavLayout: Equatable, Sendable {
    public let groups: [NavGroup]

    public init(groups: [NavGroup]) { self.groups = groups }

    /// Everything but Earlier.
    public var active: [NavEntry] { groups.filter { $0.kind != .earlier }.flatMap(\.entries) }
    public var earlier: [NavEntry] { groups.filter { $0.kind == .earlier }.flatMap(\.entries) }
    /// Every row top to bottom: what j and k walk.
    public var ids: [String] { groups.flatMap { $0.entries.map(\.id) } }
    public var isEmpty: Bool { groups.allSatisfy { $0.entries.isEmpty } }
    /// How many are not shown yet, over all groups.
    public var hidden: Int { groups.reduce(0) { $0 + $1.hidden } }
}

public enum NavList {
    /// Builds the groups. `active` and `earlier` keep the order given (Factory has already put what needs you first). Entries
    /// that need a decision, or are a result not yet opened, go to "Needs me" (decisions first), wherever they came from. The
    /// rest follows `grouping`: one group per project in the order they first appear, or Working and Done, or one list.
    public static func layout(active: [NavEntry], earlier: [NavEntry] = [], grouping: NavGrouping = .project,
                              repoTitle: (String) -> String = { $0 }) -> NavLayout {
        let all = active + earlier
        let mine = all.filter(\.needsAttention) + all.filter { $0.unseenResult && !$0.needsAttention }
        let taken = Set(mine.map(\.id))
        var groups: [NavGroup] = []
        if !mine.isEmpty { groups.append(NavGroup(id: "needs-me", title: "Needs me", kind: .needsMe, entries: mine)) }
        let rest = active.filter { !taken.contains($0.id) }
        let later = earlier.filter { !taken.contains($0.id) }
        switch grouping {
        case .project:
            var order: [String] = []
            for e in rest where !order.contains(e.repo) { order.append(e.repo) }
            for repo in order {
                let title = repo.isEmpty ? "Other" : repoTitle(repo)
                groups.append(NavGroup(id: "repo-" + repo, title: title, kind: .repo, entries: rest.filter { $0.repo == repo }))
            }
            if !later.isEmpty { groups.append(NavGroup(id: "earlier", title: "Earlier", kind: .earlier, entries: later)) }
        case .status:
            let working = rest.filter { $0.state != .finished }
            let done = rest.filter { $0.state == .finished } + later
            if !working.isEmpty { groups.append(NavGroup(id: "status-working", title: "Working", kind: .all, entries: working)) }
            if !done.isEmpty { groups.append(NavGroup(id: "earlier", title: "Done", kind: .earlier, entries: done)) }
        case .none:
            if !rest.isEmpty { groups.append(NavGroup(id: "all", title: mine.isEmpty ? "" : "Everything else", kind: .all, entries: rest)) }
            if !later.isEmpty { groups.append(NavGroup(id: "earlier", title: "Earlier", kind: .earlier, entries: later)) }
        }
        return NavLayout(groups: groups)
    }

    /// How many rows a group shows before "Show more", and how many each press adds.
    public static let pageSize = 30
    /// How many tabs the strip shows; the rest are behind its "…".
    public static let tabLimit = 12

    /// Cuts every group to its first page plus the `extra` rows asked for (by group id); the rest is counted in `hidden`. What j, k
    /// and the arrow keys walk, and what is on screen, is the same.
    public static func page(_ layout: NavLayout, limit: Int = pageSize, extra: [String: Int] = [:]) -> NavLayout {
        NavLayout(groups: layout.groups.map { g in
            let shown = max(0, limit + (extra[g.id] ?? 0))
            guard g.entries.count > shown else { return g }
            return NavGroup(id: g.id, title: g.title, kind: g.kind, entries: Array(g.entries.prefix(shown)), hidden: g.entries.count - shown)
        })
    }

    /// The tabs to draw: the first `limit` of what is going (Needs me first), always including the open item; and how many are left out.
    public static func tabIDs(_ layout: NavLayout, current: String?, limit: Int = tabLimit) -> (ids: [String], more: Int) {
        let all = layout.active.map(\.id)
        guard all.count > limit, limit > 0 else { return (all, 0) }
        var shown = Array(all.prefix(limit))
        if let current, all.contains(current), !shown.contains(current) { shown[limit - 1] = current }
        return (shown, all.count - limit)
    }

    /// How many entries each "Show" choice would list.
    public static func counts(_ entries: [NavEntry]) -> [NavStateFilter: Int] {
        var out: [NavStateFilter: Int] = [:]
        for f in NavStateFilter.allCases { out[f] = entries.filter(f.matches).count }
        return out
    }

    /// How many entries each project (repo) has, in the order they first appear.
    public static func projects(_ entries: [NavEntry]) -> [(repo: String, count: Int)] {
        var order: [String] = []
        var counts: [String: Int] = [:]
        for e in entries where !e.repo.isEmpty {
            if counts[e.repo] == nil { order.append(e.repo) }
            counts[e.repo, default: 0] += 1
        }
        return order.map { ($0, counts[$0] ?? 0) }
    }

    /// A tab's title: long names are cut with an ellipsis so tabs stay a similar width.
    public static func tabTitle(_ title: String, limit: Int = 22) -> String {
        let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.count > limit, limit > 1 else { return t }
        return t.prefix(limit - 1).trimmingCharacters(in: .whitespaces) + "…"
    }
}
