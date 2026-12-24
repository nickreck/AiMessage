import Foundation

// The commission page as a strip of pages: an overview first, then one page per agent. Pure logic only;
// the views are in Sources/Guild (WorkPager.swift).

/// One page of a commission.
public enum WorkPage: Hashable, Sendable {
    case overview
    /// The master: its plan, thinking, questions and ledger.
    case master
    /// The builder of one piece, by piece id.
    case piece(String)
    /// The only builder of a commission built without pieces.
    case worker
    case pullRequest
    /// The bugs found in the commission after it was delivered.
    case bugs

    /// The page's name on the strip.
    public func title(board: PieceBoard?) -> String {
        switch self {
        case .overview: return "Overview"
        case .master: return "Master"
        case .piece(let id): return board?.piece(id)?.title ?? id
        case .worker: return "Builder"
        case .pullRequest: return "Pull request"
        case .bugs: return "Bugs"
        }
    }

    public var symbol: String {
        switch self {
        case .overview: return "square.grid.2x2"
        case .master: return "brain.head.profile"
        case .piece, .worker: return "hammer"
        case .pullRequest: return "arrow.triangle.pull"
        case .bugs: return "ladybug"
        }
    }
}

/// One tab on the strip: what to draw and say for a page.
public struct WorkPageTab: Hashable, Sendable {
    public let page: WorkPage
    public let symbol: String
    public let title: String
    /// The tooltip and accessibility label: the title.
    public let help: String
}

public enum WorkPages {
    /// The tabs for `pages`, in the same order.
    public static func tabs(_ pages: [WorkPage], board: PieceBoard?) -> [WorkPageTab] {
        pages.map { page in
            let title = page.title(board: board)
            return WorkPageTab(page: page, symbol: page.symbol, title: title, help: title)
        }
    }

    /// The pages of a commission, in strip order: Overview, Master, one per piece (or the single builder
    /// when it has no pieces and one exists), then the pull request once there is one, and Bugs last.
    public static func list(board: PieceBoard?, hasWorker: Bool, hasPullRequest: Bool) -> [WorkPage] {
        var out: [WorkPage] = [.overview, .master]
        if let board { out += board.pieces.map { .piece($0.id) } } else if hasWorker { out.append(.worker) }
        if hasPullRequest { out.append(.pullRequest) }
        out.append(.bugs)
        return out
    }

    /// The page `delta` steps from `page`, staying on the strip's ends. A page that is not on the strip
    /// (a piece that went away) counts as the overview.
    public static func step(from page: WorkPage, by delta: Int, in pages: [WorkPage]) -> WorkPage {
        guard !pages.isEmpty else { return .overview }
        let index = pages.firstIndex(of: page) ?? 0
        return pages[min(max(index + delta, 0), pages.count - 1)]
    }

    /// `page` if it is still on the strip, otherwise the overview.
    public static func resolve(_ page: WorkPage, in pages: [WorkPage]) -> WorkPage {
        pages.contains(page) ? page : .overview
    }
}

/// What the app has open in the main area, as far as choosing a commission page goes.
public enum OpenedTarget: Equatable, Sendable {
    case work(String)
    /// A session, a helper or anything else that is not a commission.
    case other
}

extension WorkPages {
    /// The commission whose page is on screen: nothing while the list page is up; otherwise what is open if it
    /// is a commission (a session open means none), or, with nothing open, the commission selected in the sidebar.
    public static func shownWorkID(showingPage: Bool, open: OpenedTarget?, selection: String?) -> String? {
        if showingPage { return nil }
        switch open {
        case .work(let id): return id
        case .other: return nil
        case nil: return SidebarID.workID(selection)
        }
    }
}

/// Which ledger entries belong on an agent's page.
public enum WorkLedger {
    /// What the master sent or received.
    public static func manager(_ entries: [WorkEntry]) -> [WorkEntry] {
        entries.filter { $0.fromRole == "manager" || $0.toRole == "manager" }
    }

    /// What concerns one piece: the entries that name it in `data.piece`.
    public static func piece(_ entries: [WorkEntry], id: String) -> [WorkEntry] {
        guard !id.isEmpty else { return [] }
        return entries.filter { $0.data.str("piece") == id }
    }

    /// What the only builder of a commission without pieces sent or received.
    public static func worker(_ entries: [WorkEntry]) -> [WorkEntry] {
        entries.filter { $0.fromRole == "worker" || $0.toRole == "worker" }
    }
}

/// What a snapshot id such as "fixture:request:login:open" asks for: a page of the fixture commission, and
/// whether every collapsible section is open.
public struct FixturePageRequest: Equatable, Sendable {
    public let page: WorkPage
    public let open: Bool
    /// The state of the pull request the page draws ("fixture:request:pr:<variant>"); empty for the default one.
    public let variant: String

    /// nil when `id` is not a fixture request. The segment after "request" names the page: master, pr, bugs, or the id
    /// of one of `pieceIDs`; a missing or unknown segment gives the overview. After "pr" a second segment names a variant of
    /// the pull request. A trailing "open" opens every section.
    public init?(_ id: String, pieceIDs: [String]) {
        var parts = id.split(separator: ":", omittingEmptySubsequences: false).map(String.init)
        guard parts.count >= 2, parts[0] == "fixture", parts[1] == "request" else { return nil }
        parts.removeFirst(2)
        open = parts.last == "open"
        if open { parts.removeLast() }
        switch parts.first {
        case "master": page = .master
        case "bugs": page = .bugs
        case "pr":
            page = .pullRequest
            variant = parts.count > 1 ? parts[1] : ""
            return
        case let piece? where pieceIDs.contains(piece): page = .piece(piece)
        default: page = .overview
        }
        variant = ""
    }
}

/// Turns a horizontal trackpad swipe into at most one page step per gesture. A swipe that is mostly vertical
/// is a scroll and never steps.
public struct PageSwipe: Sendable {
    /// How far (in scroll points) a swipe has to travel sideways before it counts.
    public static let threshold = 40.0

    /// Which way a gesture has been decided to go. It is fixed over the first few points of travel and held until the
    /// gesture ends, as Apple's own scroll views do, so a vertical scroll that drifts sideways never turns a page.
    private enum Axis { case undecided, horizontal, vertical }

    /// How far (in scroll points) a gesture travels before its direction is decided.
    static let decide = 4.0

    private var travelled = 0.0
    private var spent = false
    private var axis = Axis.undecided
    private var seenX = 0.0
    private var seenY = 0.0

    public init() {}

    private mutating func reset() {
        travelled = 0; spent = false; axis = .undecided; seenX = 0; seenY = 0
    }

    /// Feeds one scroll event; returns +1 (next page), -1 (previous page) or nil. `dx` is the event's
    /// horizontal delta, positive when the content moves right (a swipe towards the previous page).
    public mutating func feed(dx: Double, dy: Double, began: Bool, ended: Bool) -> Int? {
        if began { reset() }
        defer { if ended { reset() } }
        if axis == .undecided {
            seenX += abs(dx); seenY += abs(dy)
            if max(seenX, seenY) >= Self.decide { axis = seenX > seenY ? .horizontal : .vertical }
        }
        guard !spent, axis == .horizontal else { return nil }
        travelled += dx
        guard abs(travelled) >= Self.threshold else { return nil }
        spent = true
        return travelled > 0 ? -1 : 1
    }
}
