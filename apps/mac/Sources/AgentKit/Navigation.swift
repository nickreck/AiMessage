import Foundation

/// How the window lets you move between open items. The Work page is the home in every style; the style is only the bar that
/// shows while something is open.
public enum NavStyle: String, CaseIterable, Sendable {
    /// One flat row of pills, one per job or task, with a filter button. (Stored as "tabs".)
    case tabs
    /// No bar but a way back to the page. (Stored as "overview".)
    case overview

    public static let storageKey = "ui.navStyle"
    public static let defaultStyle = NavStyle.tabs

    /// The stored choice; anything missing or unknown (the removed sidebar and switcher styles too) is the default.
    public static func resolve(stored: String?) -> NavStyle {
        stored.flatMap(NavStyle.init(rawValue:)) ?? defaultStyle
    }

    public var title: String {
        switch self {
        case .tabs: return "Pills"
        case .overview: return "Page only"
        }
    }

    public var detail: String {
        switch self {
        case .tabs: return "A pill for every commission and errand you have open, and a filter to sort through them."
        case .overview: return "No bar; go back to the page to pick something else."
        }
    }

    public var symbol: String {
        switch self {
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

    /// The menu's words.
    public var title: String {
        switch self {
        case .project: return "Project"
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

/// What an item is: a job (a manager orchestrates building, review and testing) or a task (sent straight to one agent).
public enum NavKind: String, CaseIterable, Sendable {
    case job, task

    /// What the list calls it.
    public var word: String { self == .job ? "Commission" : "Errand" }
}

/// The "Kind" filter of the work bar and the page.
public enum NavKindFilter: String, CaseIterable, Sendable {
    case all, jobs, tasks

    public var title: String {
        switch self {
        case .all: return "All"
        case .jobs: return "Commissions"
        case .tasks: return "Errands"
        }
    }

    public func matches(_ entry: NavEntry) -> Bool {
        switch self {
        case .all: return true
        case .jobs: return entry.kind == .job
        case .tasks: return entry.kind == .task
        }
    }
}

/// The "Whose" filter of the work bar and the page: your own items (this Mac's, and those synced from your other Macs) or other people's.
public enum NavOwnerFilter: String, CaseIterable, Sendable {
    case all, mine, others

    public var title: String {
        switch self {
        case .all: return "All"
        case .mine: return "Mine"
        case .others: return "Others"
        }
    }

    /// `me` is the signed-in login ("" when signed out, so only this Mac's own items are mine).
    public func matches(_ entry: NavEntry, me: String) -> Bool {
        switch self {
        case .all: return true
        case .mine: return entry.isMine(me: me)
        case .others: return !entry.isMine(me: me)
        }
    }
}

extension NavOwnerFilter {
    /// Whether two logins are the same person: GitHub logins ignore letter case.
    public static func sameLogin(_ a: String, _ b: String) -> Bool { a.caseInsensitiveCompare(b) == .orderedSame }
}

/// How the work bar orders its pills.
public enum NavSort: String, CaseIterable, Sendable {
    /// Needs me first, then the most recently active.
    case attention, newest, oldest, name, project

    public static let storageKey = "ui.barSort"
    public static func resolve(stored: String?) -> NavSort { stored.flatMap(NavSort.init(rawValue:)) ?? .attention }

    public var title: String {
        switch self {
        case .attention: return "Needs me first"
        case .newest: return "Newest"
        case .oldest: return "Oldest"
        case .name: return "Name"
        case .project: return "Project"
        }
    }
}

/// Where an item stands, for the "Show" filter.
public enum NavState: Sendable {
    case needsYou, working, finished

    /// An open task: waiting or approval needs you; finished, stopped or exited also needs you (it is ready for review, not done:
    /// a task is done only once it is closed, see `TaskStanding`); anything else is working.
    public static func session(status: String, exited: Bool) -> NavState {
        TaskStanding.of(status: status, exited: exited, closed: false, prState: "").state
    }
}

/// Where a task stands and the words for it. A task is Done only once it is closed: its pull request was merged (or closed), or
/// the owner closed it. Until then a task that has stopped running waits for the owner to review it.
public enum TaskStanding {
    public static func of(status: String, exited: Bool, closed: Bool, prState: String) -> (state: NavState, label: String) {
        if closed { return (.finished, prState.uppercased() == "MERGED" ? "Merged" : "Closed") }
        switch status {
        case "waiting", "approval": return (.needsYou, StatusGlyph.words(status))
        case "finished": return (.needsYou, "Ready for review")
        case "stopped": return (.needsYou, "Stopped")
        default: return exited ? (.needsYou, "Stopped") : (.working, StatusGlyph.words(status))
        }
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

/// One thing you can open: a job or a task.
public struct NavEntry: Identifiable, Equatable, Sendable {
    public let id: String
    public let title: String
    /// The project, and for a task its model.
    public let subtitle: String
    /// Where it stands, in words.
    public let status: String
    public let needsYou: Int
    public let isFinished: Bool
    /// The job behind it, for its progress ring; nil for a session.
    public let request: RequestItem?
    /// The session status ("working", "waiting"...) for its dot; empty for a request.
    public let sessionStatus: String
    public let state: NavState
    /// The project or repo it belongs to (its name, not its display title).
    public let repo: String
    /// The other projects it changes, after `repo`.
    public let extraRepos: [String]
    /// A result (delivered job, finished session) the owner has not opened yet.
    public let unseenResult: Bool
    /// A job or a task.
    public let kind: NavKind
    /// When it last changed, for sorting.
    public let updated: Date?
    /// The login of whoever runs it; empty for an item of this Mac.
    public let owner: String

    public init(id: String, title: String, subtitle: String, status: String, needsYou: Int, isFinished: Bool,
                request: RequestItem? = nil, sessionStatus: String = "", state: NavState? = nil,
                repo: String = "", extraRepos: [String] = [], unseenResult: Bool = false, kind: NavKind = .job, updated: Date? = nil,
                owner: String = "") {
        self.owner = owner
        self.kind = kind
        self.updated = updated
        self.repo = repo
        self.extraRepos = extraRepos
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
                  isFinished: item.isFinished, request: item, repo: item.project, extraRepos: item.extraProjects,
                  unseenResult: item.isDelivered && !seen.contains(item.id), kind: item.isFast ? .task : .job, updated: item.updatedAt)
    }

    /// A task. Whatever needs the owner (a question, an approval, or a result to review) counts once, as a decision; a closed
    /// task is Done. A job's agent (`workAgent`) never needs the owner itself: its job reports for it.
    public init(taskID id: String, title: String, subtitle: String, status: String, exited: Bool, closed: Bool, prState: String,
                repo: String = "", extraRepos: [String] = [], workAgent: Bool = false, updated: Date? = nil) {
        let standing = TaskStanding.of(status: status, exited: exited, closed: closed, prState: prState)
        let state: NavState = workAgent && standing.state == .needsYou ? .working : standing.state
        self.init(id: id, title: title, subtitle: subtitle, status: standing.label, needsYou: state == .needsYou ? 1 : 0,
                  isFinished: closed, sessionStatus: status, state: state, repo: repo, extraRepos: extraRepos, unseenResult: false,
                  kind: .task, updated: updated)
    }

    /// Every project it changes, the main one first; empty when it has none.
    public var repos: [String] { ProjectNames.names(main: repo, extras: extraRepos) }

    /// Whether it is yours: an item of this Mac, or one synced from another Mac signed in as `me` (any letter case).
    public func isMine(me: String) -> Bool { owner.isEmpty || NavOwnerFilter.sameLogin(owner, me) }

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

/// An entry's line under its title: what it is, its project and where it stands, the empty parts left out.
public func navLine(_ entry: NavEntry) -> String {
    [entry.kind.word, entry.subtitle, entry.statusLine].filter { !$0.isEmpty }.joined(separator: " · ")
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
    /// Builds the groups. `active` and `earlier` keep the order given (the caller has already put what needs you first). Entries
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
            var order: [[String]] = []
            for e in rest where !order.contains(e.repos) { order.append(e.repos) }
            for repos in order {
                let title = repos.isEmpty ? "Other" : repos.map(repoTitle).joined(separator: " + ")
                groups.append(NavGroup(id: "repo-" + repos.joined(separator: " + "), title: title, kind: .repo,
                                       entries: rest.filter { $0.repos == repos }))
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

    /// Cuts every group to its first page plus the `extra` rows asked for (by group id); the rest is counted in `hidden`. What j, k
    /// and the arrow keys walk, and what is on screen, is the same.
    public static func page(_ layout: NavLayout, limit: Int = pageSize, extra: [String: Int] = [:]) -> NavLayout {
        NavLayout(groups: layout.groups.map { g in
            let shown = max(0, limit + (extra[g.id] ?? 0))
            guard g.entries.count > shown else { return g }
            return NavGroup(id: g.id, title: g.title, kind: g.kind, entries: Array(g.entries.prefix(shown)), hidden: g.entries.count - shown)
        })
    }

    /// The pills of the work bar: one flat row, no groups and no cap. Finished items you have already seen are left off unless
    /// `includeFinished` (the Done filter); the open item always stays, wherever the filters would put it.
    public static func barEntries(_ entries: [NavEntry], sort: NavSort, includeFinished: Bool, current: String? = nil,
                                  repoTitle: (String) -> String = { $0 }) -> [NavEntry] {
        let kept = entries.filter { includeFinished || $0.state != .finished || $0.needsMe || $0.id == current }
        return sorted(kept, by: sort, repoTitle: repoTitle)
    }

    /// The entries in the order a sort asks for. Ties keep the order given, so the bar does not shuffle.
    public static func sorted(_ entries: [NavEntry], by sort: NavSort, repoTitle: (String) -> String = { $0 }) -> [NavEntry] {
        func newer(_ a: NavEntry, _ b: NavEntry) -> Bool? {
            let (x, y) = (a.updated ?? .distantPast, b.updated ?? .distantPast)
            return x == y ? nil : x > y
        }
        func text(_ a: NavEntry, _ b: NavEntry) -> Bool? {
            let order = a.title.localizedCaseInsensitiveCompare(b.title)
            return order == .orderedSame ? nil : order == .orderedAscending
        }
        func rank(_ e: NavEntry) -> Int { e.needsAttention ? 0 : (e.unseenResult ? 1 : 2) }
        return entries.enumerated().sorted { l, r in
            let (a, b) = (l.element, r.element)
            let decided: Bool?
            switch sort {
            case .attention: decided = rank(a) != rank(b) ? rank(a) < rank(b) : newer(a, b)
            case .newest: decided = newer(a, b)
            case .oldest: decided = newer(b, a)
            case .name: decided = text(a, b)
            case .project:
                func key(_ e: NavEntry) -> String { e.repos.isEmpty ? "\u{10FFFF}" : e.repos.map(repoTitle).joined(separator: " + ") }
                let (x, y) = (key(a), key(b))
                let order = x.localizedCaseInsensitiveCompare(y)
                decided = order == .orderedSame ? text(a, b) : order == .orderedAscending
            }
            return decided ?? (l.offset < r.offset)
        }.map(\.element)
    }

    /// How many entries each "Show" choice would list.
    public static func counts(_ entries: [NavEntry]) -> [NavStateFilter: Int] {
        var out: [NavStateFilter: Int] = [:]
        for f in NavStateFilter.allCases { out[f] = entries.filter(f.matches).count }
        return out
    }

    /// How many entries each kind would list.
    public static func kindCounts(_ entries: [NavEntry]) -> [NavKindFilter: Int] {
        var out: [NavKindFilter: Int] = [:]
        for f in NavKindFilter.allCases { out[f] = entries.filter(f.matches).count }
        return out
    }

    /// How many entries each "Whose" choice would list.
    public static func ownerCounts(_ entries: [NavEntry], me: String) -> [NavOwnerFilter: Int] {
        var out: [NavOwnerFilter: Int] = [:]
        for f in NavOwnerFilter.allCases { out[f] = entries.filter { f.matches($0, me: me) }.count }
        return out
    }

    /// The other people with how many entries each has, sorted by login. Logins that differ only in letter case are one person,
    /// shown as first written.
    public static func people(_ entries: [NavEntry], me: String) -> [(login: String, count: Int)] {
        var shown: [String: String] = [:]
        var counts: [String: Int] = [:]
        for e in entries where !e.isMine(me: me) {
            let key = e.owner.lowercased()
            shown[key] = shown[key] ?? e.owner
            counts[key, default: 0] += 1
        }
        return counts.map { (shown[$0.key] ?? $0.key, $0.value) }
            .sorted { $0.login.localizedCaseInsensitiveCompare($1.login) == .orderedAscending }
    }

    /// Whether an entry passes the "Whose" filter and the chosen person ("" for anyone).
    public static func matchesOwner(_ entry: NavEntry, owner: NavOwnerFilter, person: String, me: String) -> Bool {
        owner.matches(entry, me: me) && (person.isEmpty || NavOwnerFilter.sameLogin(entry.owner, person))
    }

    /// What the "Whose" controls show, from the entries that pass every other filter: how many each choice lists (whatever
    /// whose or person is set) and the people to choose from (those the chosen choice lists, whatever person is set).
    public static func ownerControls(_ entries: [NavEntry], owner: NavOwnerFilter, me: String)
        -> (counts: [NavOwnerFilter: Int], people: [(login: String, count: Int)]) {
        (ownerCounts(entries, me: me), people(entries.filter { owner.matches($0, me: me) }, me: me))
    }

    /// How many entries each project (repo) has, in the order they first appear; an entry with several projects counts under each.
    public static func projects(_ entries: [NavEntry]) -> [(repo: String, count: Int)] {
        var order: [String] = []
        var counts: [String: Int] = [:]
        for e in entries {
            for repo in e.repos {
                if counts[repo] == nil { order.append(repo) }
                counts[repo, default: 0] += 1
            }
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
