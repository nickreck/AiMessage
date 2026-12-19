import Foundation

/// How the window lets you move between requests (Factory) or sessions (Developer). One setting, the same in both views;
/// only the rows differ. Four ways are being compared, so the owner can pick one.
public enum NavStyle: String, CaseIterable, Sendable {
    /// A list down the left side, shown and hidden with the toolbar's sidebar button.
    case sidebar
    /// No list: a bar under the toolbar names what is open; clicking it opens a searchable list.
    case switcher
    /// No list: a strip of tabs, one per item that is going.
    case tabs
    /// No list: with nothing open, the page is a grid of cards.
    case overview

    public static let storageKey = "ui.navStyle"
    public static let defaultStyle = NavStyle.switcher

    /// The stored choice; anything missing or unknown is the default.
    public static func resolve(stored: String?) -> NavStyle {
        stored.flatMap(NavStyle.init(rawValue:)) ?? defaultStyle
    }

    public var title: String {
        switch self {
        case .sidebar: return "Sidebar"
        case .switcher: return "Switcher"
        case .tabs: return "Tabs"
        case .overview: return "Overview"
        }
    }

    public var detail: String {
        switch self {
        case .sidebar: return "A list down the left side."
        case .switcher: return "A bar names what is open; click it to search and switch."
        case .tabs: return "A tab for everything that is going."
        case .overview: return "A grid of cards when nothing is open."
        }
    }

    public var symbol: String {
        switch self {
        case .sidebar: return "sidebar.left"
        case .switcher: return "chevron.up.chevron.down"
        case .tabs: return "rectangle.topthird.inset.filled"
        case .overview: return "square.grid.2x2"
        }
    }

    /// Only the sidebar style has a column on the left.
    public var hasSidebar: Bool { self == .sidebar }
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

/// The "Show" filter of the list.
public enum NavStateFilter: String, CaseIterable, Sendable {
    case all, needsYou, working, finished

    public var title: String {
        switch self {
        case .all: return "All"
        case .needsYou: return "Needs you"
        case .working: return "Working"
        case .finished: return "Finished"
        }
    }

    public func matches(_ state: NavState) -> Bool {
        switch self {
        case .all: return true
        case .needsYou: return state == .needsYou
        case .working: return state == .working
        case .finished: return state == .finished
        }
    }

    /// The list's title when a filter is set: "Needs you · Storefront", or just one of them; the unfiltered title otherwise.
    public static func title(state: NavStateFilter, project: String, unfiltered: String) -> String {
        let parts = [state == .all ? "" : state.title, project].filter { !$0.isEmpty }
        return parts.isEmpty ? unfiltered : parts.joined(separator: " · ")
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

    public init(id: String, title: String, kind: Kind, entries: [NavEntry]) {
        self.id = id
        self.title = title
        self.kind = kind
        self.entries = entries
    }
}

/// What every style lists, as groups in the order they show: Needs me, then one group per repo (or one for all), then
/// Earlier. An entry is in exactly one group, and `ids` walks them top to bottom, so j and k agree with the screen.
public struct NavLayout: Equatable, Sendable {
    public let groups: [NavGroup]
    /// Finished entries not shown yet ("Show more").
    public let hiddenEarlier: Int

    public init(groups: [NavGroup], hiddenEarlier: Int = 0) {
        self.groups = groups
        self.hiddenEarlier = hiddenEarlier
    }

    /// Everything but Earlier.
    public var active: [NavEntry] { groups.filter { $0.kind != .earlier }.flatMap(\.entries) }
    public var earlier: [NavEntry] { groups.filter { $0.kind == .earlier }.flatMap(\.entries) }
    /// Every row top to bottom: what j and k walk.
    public var ids: [String] { groups.flatMap { $0.entries.map(\.id) } }
    public var isEmpty: Bool { groups.allSatisfy { $0.entries.isEmpty } }
}

public enum NavList {
    /// Builds the groups. `active` and `earlier` keep the order given (Factory has already put what needs you first). Entries
    /// that need a decision, or are a result not yet opened, go to "Needs me" (decisions first), wherever they came from.
    /// The rest of `active` goes under its repo, in the order repos first appear, or in one group when `byRepo` is off.
    public static func layout(active: [NavEntry], earlier: [NavEntry] = [], hiddenEarlier: Int = 0, byRepo: Bool = true,
                              repoTitle: (String) -> String = { $0 }) -> NavLayout {
        let all = active + earlier
        let mine = all.filter(\.needsAttention) + all.filter { $0.unseenResult && !$0.needsAttention }
        let taken = Set(mine.map(\.id))
        var groups: [NavGroup] = []
        if !mine.isEmpty { groups.append(NavGroup(id: "needs-me", title: "Needs me", kind: .needsMe, entries: mine)) }
        let rest = active.filter { !taken.contains($0.id) }
        if byRepo {
            var order: [String] = []
            for e in rest where !order.contains(e.repo) { order.append(e.repo) }
            for repo in order {
                let title = repo.isEmpty ? "Other" : repoTitle(repo)
                groups.append(NavGroup(id: "repo-" + repo, title: title, kind: .repo, entries: rest.filter { $0.repo == repo }))
            }
        } else if !rest.isEmpty {
            groups.append(NavGroup(id: "all", title: "", kind: .all, entries: rest))
        }
        let later = earlier.filter { !taken.contains($0.id) }
        if !later.isEmpty { groups.append(NavGroup(id: "earlier", title: "Earlier", kind: .earlier, entries: later)) }
        return NavLayout(groups: groups, hiddenEarlier: hiddenEarlier)
    }

    /// A tab's title: long names are cut with an ellipsis so tabs stay a similar width.
    public static func tabTitle(_ title: String, limit: Int = 22) -> String {
        let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.count > limit, limit > 1 else { return t }
        return t.prefix(limit - 1).trimmingCharacters(in: .whitespaces) + "…"
    }
}
