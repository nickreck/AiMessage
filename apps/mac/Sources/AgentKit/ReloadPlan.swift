import Foundation

/// The lists a daemon event makes the app read again. The budget is not among them: the app polls it on its own.
public struct ReloadPlan: OptionSet, Sendable {
    public let rawValue: Int
    public init(rawValue: Int) { self.rawValue = rawValue }

    /// The open sessions (GET /v1/sessions).
    public static let sessions = ReloadPlan(rawValue: 1 << 0)
    /// Every commission (GET /v1/work?all=1).
    public static let works = ReloadPlan(rawValue: 1 << 1)

    /// What an event of `type` changes. A session's status shows on its commission's row (the planner's status), so session
    /// events read the commissions too. Git state and task progress show only on sessions. A reconnect may have missed anything; a notice or a
    /// toast can be about either list.
    public static func after(event type: String) -> ReloadPlan {
        switch type {
        case "hello", "work", "session", "notify", "toast": return [.sessions, .works]
        case "git", "progress": return .sessions
        default: return []
        }
    }
}
