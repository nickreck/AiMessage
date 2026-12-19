import Foundation

/// Which of the two complete experiences the window shows: the business owner's Factory (jobs and tasks, both can be started)
/// or the Workshop (tasks only, keyboard first). The Workshop was called the Developer view; its stored value is still "developer".
public enum ViewMode: String, CaseIterable, Sendable {
    case factory
    case developer

    /// Where the choice is remembered.
    public static let storageKey = "viewMode"
    /// The earlier on/off setting ("Show developer view"). Read once, when no choice has been stored yet.
    public static let legacyKey = "showDeveloperView"

    public var title: String { self == .factory ? "Factory" : "Workshop" }
    public var symbol: String { self == .factory ? "building.2" : "hammer" }
    public var other: ViewMode { self == .factory ? .developer : .factory }

    /// The stored choice; without one, a user who had the old developer toggle on lands in Developer.
    public static func resolve(stored: String?, legacyDeveloper: Bool?) -> ViewMode {
        if let stored, let mode = ViewMode(rawValue: stored) { return mode }
        return legacyDeveloper == true ? .developer : .factory
    }

    /// The selection to hold after switching to this mode. Both views list the same jobs and tasks, so a selection that is still
    /// listed stays. Otherwise Factory falls back to nothing selected (the start box); the Workshop to the first listed item, or
    /// nothing (the empty state) when there is none.
    public func selection(after current: String?, ids: [String]) -> String? {
        if let current, ids.contains(current) { return current }
        return self == .factory ? nil : ids.first
    }
}
