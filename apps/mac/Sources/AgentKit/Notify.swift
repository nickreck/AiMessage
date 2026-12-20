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

/// What a notice tells the owner. Done: finished, ready to look at. Needs me: blocked on the owner, or stopped. Update: good
/// to know, nothing to do. Closed: the item is closed, so there is nothing to open.
public enum NotifyKind: Equatable, Sendable, CaseIterable {
    case done, needsMe, update, closed

    /// The SF Symbol of the notice, a different one for each kind.
    public var symbol: String {
        switch self {
        case .done: return "checkmark.circle.fill"
        case .needsMe: return "exclamationmark.circle.fill"
        case .update: return "info.circle.fill"
        case .closed: return "archivebox.fill"
        }
    }

    /// Whether a click on the notice opens its item. A closed item has nothing to open.
    public var opensOnClick: Bool { self != .closed }
}

/// The plain words of a notice, one place for the in-app alert and the system notification.
public enum NotifyText {
    /// The title of a notice whose item has no name: a work item is a job, anything else a task.
    public static func fallbackTitle(isWork: Bool) -> String { isWork ? "Commission" : "Errand" }

    /// A commission that was closed or cancelled without being delivered. A delivered one stays done and still opens.
    public static func isClosedUndelivered(closed: Bool, phase: String) -> Bool {
        phase == "cancelled" || (closed && phase != "done")
    }

    /// A task. Idle after its turn or exited cleanly: done. Blocked on a question or permission, or stopped by an error or
    /// a kill: needs the owner. Closed: closed.
    public static func session(status: String, closed: Bool = false) -> (kind: NotifyKind, body: String) {
        if closed { return (.closed, "Closed") }
        switch status {
        case "approval": return (.needsMe, "Needs your approval")
        case "finished": return (.done, "Ready for review")
        case "waiting": return (.done, "Finished, ready for review")
        case "stopped": return (.needsMe, "Stopped")
        default: return (.needsMe, "Waiting for you")
        }
    }

    /// A notice for either kind of item. A job's words come from its ledger entry (a delivered job says "Delivered"),
    /// a task's from its status.
    public static func text(isWork: Bool, status: String, entry: WorkEntry?, entryKind: String, closed: Bool = false) -> (kind: NotifyKind, body: String) {
        isWork ? job(entry: entry, entryKind: entryKind, closedUndelivered: closed) : session(status: status, closed: closed)
    }

    /// A job: the words come from the ledger entry when it is known, otherwise from its kind.
    public static func job(entry: WorkEntry?, entryKind: String, closedUndelivered: Bool = false) -> (kind: NotifyKind, body: String) {
        if closedUndelivered { return (.closed, "Closed") }
        if let entry {
            let kind: NotifyKind = entry.isCompletion ? .done
                : (entry.kind == "checkpoint" && !entry.isCostCapWarning) ? .update : .needsMe
            return (kind, WorkNeeds.notification(entry: entry))
        }
        return (entryKind == "checkpoint" ? .update : .needsMe, WorkNeeds.notification(entryKind: entryKind))
    }
}
