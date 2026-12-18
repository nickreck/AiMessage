import Foundation

/// Which of the two complete experiences the window shows: the business owner's Factory shell (requests,
/// pages, New request) or the Developer view (the session list, New session, quick task, compare).
public enum ViewMode: String, CaseIterable, Sendable {
    case factory
    case developer

    /// Where the choice is remembered.
    public static let storageKey = "viewMode"
    /// The earlier on/off setting ("Show developer view"). Read once, when no choice has been stored yet.
    public static let legacyKey = "showDeveloperView"

    public var title: String { self == .factory ? "Factory" : "Developer" }
    public var symbol: String { self == .factory ? "building.2" : "terminal" }
    public var other: ViewMode { self == .factory ? .developer : .factory }

    /// The stored choice; without one, a user who had the old developer toggle on lands in Developer.
    public static func resolve(stored: String?, legacyDeveloper: Bool?) -> ViewMode {
        if let stored, let mode = ViewMode(rawValue: stored) { return mode }
        return legacyDeveloper == true ? .developer : .factory
    }

    /// The selection to hold after switching to this mode. Factory has requests, no sessions:
    /// a session falls back to nothing selected (the start box). Developer has only sessions: anything else falls back to the first
    /// listed session, or nothing (the empty state) when there is none.
    public func selection(after current: String?, sessions: [String]) -> String? {
        switch self {
        case .factory:
            guard let current, !SidebarID.isSession(current) else { return nil }
            return current
        case .developer:
            if let current, sessions.contains(current) { return current }
            return sessions.first
        }
    }

    /// The rows j, k, next, previous and Command-number walk in this mode: the request list's rows in Factory, the sessions in Developer.
    public func navOrder(requests: [String], sessions: [String]) -> [String] {
        switch self {
        case .factory: return requests
        case .developer: return sessions
        }
    }
}
