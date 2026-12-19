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
    /// A session: waiting, needing approval, or finished. A quick fix in the Factory view is a delivery; in Developer a session finishes.
    public static func session(status: String, developer: Bool) -> (kind: NotifyKind, body: String) {
        switch status {
        case "approval": return (.needsMe, "Needs your approval")
        case "finished": return (.finished, developer ? "Finished" : "Delivered")
        default: return (.needsMe, "Waiting for you")
        }
    }

    /// A job: the words come from the ledger entry when it is known, otherwise from its kind.
    public static func job(entry: WorkEntry?, entryKind: String) -> (kind: NotifyKind, body: String) {
        if let entry {
            return (entry.isCompletion ? .finished : .needsMe, WorkNeeds.notification(entry: entry))
        }
        return (.needsMe, WorkNeeds.notification(entryKind: entryKind))
    }
}
