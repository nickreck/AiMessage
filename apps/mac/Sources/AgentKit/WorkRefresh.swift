import Foundation

/// One thing the commission page reads from the daemon besides the detail and the ledger.
public enum WorkResource: Hashable, Sendable, CaseIterable {
    /// The plan versions (fetched only when the detail names a new version).
    case plans
    /// What the builders and reviewers asked the master, counted on the page's overview and listed in its inspector.
    case questions
    /// The commission's bugs, counted on the page's overview and listed in its inspector.
    case bugs
    /// The pull request, shown in the deliverable card once there is one.
    case pullRequest
    /// The conversation with the master, shown in the chat panel.
    case chat
}

/// Which resources a refresh of the commission page fetches. The detail and the new ledger entries are always
/// fetched (the header, the progress band and notifications read them); the rest only for what is on show.
public enum WorkRefresh {
    public static func resources(chatOpen: Bool, questionsOpen: Bool, bugsOpen: Bool, hasPullRequest: Bool) -> Set<WorkResource> {
        var out: Set<WorkResource> = [.plans]
        if hasPullRequest { out.insert(.pullRequest) }
        if questionsOpen { out.insert(.questions) }
        if bugsOpen { out.insert(.bugs) }
        if chatOpen { out.insert(.chat) }
        return out
    }
}
