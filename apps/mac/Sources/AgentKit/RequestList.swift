import Foundation

// The Factory view's request list (the left column, like Messages' conversation list): which requests it lists and in what
// order, how far along each one is, what its status line says, and when it shows a dot, a Dock badge or a time.
// Pure logic only; the views are in Sources/Guild.

/// How far a request has got, as the ring in the list shows it.
public enum RingStage: Sendable, Equatable {
    /// Planning to reviewing: a partly filled blue ring and the letter.
    case building
    /// The pull request is opening or open and its checks run: a full blue ring and the letter.
    case prOpen
    /// The draft passes its checks: a full blue ring and the pull request icon.
    case draftReady
    /// Marked ready for review, so it can be merged: a full green ring and the pull request icon.
    case readyToMerge
}

/// One request in the list.
public struct RequestItem: Identifiable, Equatable, Sendable {
    /// The selection id: "w:<id>" for a planned request, the session id for a quick fix.
    public let id: String
    public let title: String
    /// The project's name (its identifier); the view shows its display title.
    public let project: String
    /// Where it stands, in words: "Building · 2 of 5 tasks", "Waiting for you", "Delivered".
    public let status: String
    /// One capital letter for the middle of the ring.
    public let monogram: String
    /// How far along, 0 to 1; nil when there is nothing to measure (a quick fix).
    public let progress: Double?
    public let needsYou: Int
    public let isFast: Bool
    /// Delivered or closed: it stays in the list, under "Earlier".
    public let isFinished: Bool
    public let updatedAt: Date?
    /// Delivered (not cancelled or closed): a result the owner can look at.
    public var isDelivered = false
    /// Which look the ring has: it changes when the pull request opens, is ready as a draft, and is ready to merge.
    public var ringStage: RingStage = .building

    /// The red dot: something waits on the owner.
    public var showsDot: Bool { needsYou > 0 }
}

/// What the list shows: the requests that are going, then the finished ones (the newest few), and how many more there are.
public struct RequestListLayout: Equatable, Sendable {
    public let active: [RequestItem]
    public let earlier: [RequestItem]
    /// Finished requests the list is not showing yet ("Show more").
    public let hiddenEarlier: Int

    /// Every row top to bottom: what the arrow keys walk.
    public var ids: [String] { (active + earlier).map(\.id) }
    public var isEmpty: Bool { active.isEmpty && earlier.isEmpty }
}

public enum RequestList {
    /// How many finished requests show under "Earlier" at first, and how many each "Show more" adds.
    public static let earlierPage = 10

    // MARK: Building

    /// Every request as an item, in no particular order.
    public static func items(works: [WorkItem], fast: [FastLaneItem]) -> [RequestItem] {
        works.map(item(work:)) + fast.map(item(fast:))
    }

    public static func item(work w: WorkItem) -> RequestItem {
        let kind = RequestGrouping.kind(of: w)
        let finished = kind == .delivered || kind == .cancelled
        let needs = finished ? 0 : w.needsYou
        return RequestItem(id: SidebarID.work(w.id), title: w.title, project: w.repo, status: status(work: w, kind: kind, needs: needs),
                           monogram: monogram(w.title), progress: fraction(phase: w.phase, pieces: w.pieces), needsYou: needs,
                           isFast: false, isFinished: finished, updatedAt: SessionOrder.date(w.updatedAt),
                           isDelivered: kind == .delivered, ringStage: ringStage(phase: w.phase))
    }

    public static func item(fast f: FastLaneItem) -> RequestItem {
        let needs = f.status == "approval" && !f.exited ? 1 : 0
        return RequestItem(id: f.id, title: f.name, project: f.project, status: needs > 0 ? "Waiting for you" : f.stage,
                           monogram: monogram(f.name), progress: nil, needsYou: needs, isFast: true,
                           isFinished: f.group == .delivered, updatedAt: SessionOrder.date(f.updatedAt),
                           isDelivered: f.group == .delivered)
    }

    /// The one-line status. What waits on the owner says so plainly; otherwise the phase and, when there is a plan, the tasks done.
    static func status(work w: WorkItem, kind: RequestGroupKind, needs: Int) -> String {
        switch kind {
        case .delivered: return "Delivered"
        case .cancelled: return "Closed"
        default: break
        }
        if needs > 0 { return "Waiting for you" }
        return [w.phaseWithPause, w.pieces?.text].compactMap { $0 }.joined(separator: " · ")
    }

    /// The ring's stage for a phase; anything before the pull request, or a phase this app does not know, is still building.
    public static func ringStage(phase: String) -> RingStage {
        switch WorkPhase(rawValue: phase) {
        case .done, .prOpen: return .prOpen
        case .draftReady: return .draftReady
        case .inReview: return .readyToMerge
        default: return .building
        }
    }

    /// How full the ring is. With pieces, merged over all until the pull request opens; without, where the phase sits among
    /// the five building steps. From the pull request opening on it is full.
    public static func fraction(phase: String, pieces: PieceProgress?, closed: Bool = false) -> Double? {
        if WorkPhase.isLegacyDelivery(phase, closed: closed) { return 1 }
        switch WorkPhase(rawValue: phase) {
        case .done, .prOpen, .draftReady, .inReview, .merged: return 1
        case .notMerged, .cancelled, nil: return nil
        default: break
        }
        if let pieces, pieces.total > 0 { return clamp(Double(pieces.done) / Double(pieces.total)) }
        guard let index = WorkPhase.steps.firstIndex(where: { $0.rawValue == phase }) else { return nil }
        return Double(index + 1) / 5
    }

    /// The first letter or digit of the title, capitalised; "•" for a title with none.
    public static func monogram(_ title: String) -> String {
        guard let c = title.first(where: { $0.isLetter || $0.isNumber }) else { return "•" }
        return String(c).uppercased()
    }

    // MARK: Ordering, filter, search

    /// Whether the item belongs to the project filter ("" is every project) and the search words (title and project, any case).
    /// `projectTitle` is the display title of the item's project, so searching the name the owner sees finds it.
    public static func matches(_ item: RequestItem, project: String, query: String, projectTitle: String = "") -> Bool {
        if !project.isEmpty && item.project != project { return false }
        let words = query.lowercased().split(whereSeparator: { $0.isWhitespace })
        if words.isEmpty { return true }
        let hay = [item.title, item.project, projectTitle].joined(separator: " ").lowercased()
        return words.allSatisfy { hay.contains($0) }
    }

    /// The list: what needs the owner first, then the rest by latest activity; finished requests after them, newest first, cut to
    /// `earlierShown` (everything while searching). Items of equal rank keep the order given.
    public static func layout(_ all: [RequestItem], project: String = "", query: String = "", earlierShown: Int = earlierPage,
                              titles: [String: String] = [:]) -> RequestListLayout {
        let searching = !query.trimmingCharacters(in: .whitespaces).isEmpty
        let kept = all.filter { matches($0, project: project, query: query, projectTitle: titles[$0.project] ?? "") }
        func newest(_ a: (offset: Int, element: RequestItem), _ b: (offset: Int, element: RequestItem)) -> Bool {
            let (x, y) = (a.element.updatedAt ?? .distantPast, b.element.updatedAt ?? .distantPast)
            return x != y ? x > y : a.offset < b.offset
        }
        let active = kept.filter { !$0.isFinished }.enumerated().sorted { a, b in
            let (x, y) = (a.element.needsYou > 0, b.element.needsYou > 0)
            return x != y ? x : newest(a, b)
        }.map(\.element)
        let finished = kept.filter(\.isFinished).enumerated().sorted(by: newest).map(\.element)
        let shown = searching ? finished.count : max(0, min(earlierShown, finished.count))
        return RequestListLayout(active: active, earlier: Array(finished.prefix(shown)), hiddenEarlier: finished.count - shown)
    }

    // MARK: Badges and times

    /// The count in a red badge: nothing for zero, "99+" past 99.
    public static func badge(_ count: Int) -> String? {
        count <= 0 ? nil : (count > 99 ? "99+" : String(count))
    }

    /// The Dock icon's label: how many requests wait on the owner; nil clears it at zero.
    public static func dockBadge(waiting count: Int) -> String? { badge(count) }

    /// How many requests wait on the owner (a request with three open questions counts once).
    public static func waitingCount(_ items: [RequestItem]) -> Int { items.filter(\.showsDot).count }

    /// The time on the right of a row, as Messages shows it: the time today, "Yesterday", the weekday this week, then the date.
    public static func relativeTime(_ date: Date?, now: Date = Date(), calendar: Calendar = .current, locale: Locale = .current) -> String {
        guard let date else { return "" }
        if now.timeIntervalSince(date) < 60 && date <= now.addingTimeInterval(60) { return "Now" }
        let f = DateFormatter()
        f.calendar = calendar
        f.timeZone = calendar.timeZone
        f.locale = locale
        if calendar.isDate(date, inSameDayAs: now) {
            f.setLocalizedDateFormatFromTemplate("jmm")
        } else if let yesterday = calendar.date(byAdding: .day, value: -1, to: now), calendar.isDate(date, inSameDayAs: yesterday) {
            return "Yesterday"
        } else if let week = calendar.date(byAdding: .day, value: -6, to: calendar.startOfDay(for: now)), date >= week, date < now {
            f.setLocalizedDateFormatFromTemplate("EEE")
        } else if calendar.isDate(date, equalTo: now, toGranularity: .year) {
            f.setLocalizedDateFormatFromTemplate("MMMd")
        } else {
            f.setLocalizedDateFormatFromTemplate("yMd")
        }
        return f.string(from: date)
    }

    private static func clamp(_ x: Double) -> Double { min(1, max(0, x)) }
}
