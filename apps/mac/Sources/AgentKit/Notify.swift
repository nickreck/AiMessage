import Foundation

/// What to do with a `notify` event from the daemon: tell the owner inside the app while they are looking at it, with a system
/// notification when they are not, and nothing when they are looking at the item itself or have turned notifications off.
public enum NotifyRoute: Equatable, Sendable {
    case none, inApp, system

    public static func route(enabled: Bool, windowShowing: Bool, viewingTarget: Bool) -> NotifyRoute {
        guard enabled, !viewingTarget else { return .none }
        return windowShowing ? .inApp : .system
    }
}

/// Whether a notice is something to do or something done.
public enum NotifyKind: Equatable, Sendable { case needsMe, finished }

/// The plain words of a notice, one place for the in-app alert and the system notification.
public enum NotifyText {
    /// The title of a notice whose item has no name: a work item is a job, anything else a task.
    public static func fallbackTitle(isWork: Bool) -> String { isWork ? "Commission" : "Errand" }

    /// A task: waiting, needing approval, finished (ready for the owner to review) or stopped.
    public static func session(status: String) -> (kind: NotifyKind, body: String) {
        switch status {
        case "approval": return (.needsMe, "Needs your approval")
        case "finished": return (.finished, "Ready for review")
        case "stopped": return (.finished, "Stopped")
        default: return (.needsMe, "Waiting for you")
        }
    }

    /// A notice for either kind of item. A job's words come from its ledger entry (a delivered job says "Delivered"),
    /// a task's from its status.
    public static func text(isWork: Bool, status: String, entry: WorkEntry?, entryKind: String) -> (kind: NotifyKind, body: String) {
        isWork ? job(entry: entry, entryKind: entryKind) : session(status: status)
    }

    /// A job: the words come from the ledger entry when it is known, otherwise from its kind.
    public static func job(entry: WorkEntry?, entryKind: String) -> (kind: NotifyKind, body: String) {
        if let entry {
            return (entry.isCompletion ? .finished : .needsMe, WorkNeeds.notification(entry: entry))
        }
        return (.needsMe, WorkNeeds.notification(entryKind: entryKind))
    }
}
