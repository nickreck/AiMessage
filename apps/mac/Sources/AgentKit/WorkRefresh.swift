import Foundation

/// One thing the commission page reads from the daemon besides the detail and the ledger.
public enum WorkResource: Hashable, Sendable, CaseIterable {
    /// The plan versions (fetched only when the detail names a new version).
    case plans
    /// What the builders and reviewers asked the master, shown on the master page.
    case questions
    /// The commission's bugs, shown on the bugs page.
    case bugs
    /// The pull request, shown on the pull request page.
    case pullRequest
    /// The conversation with the master, shown in the drawer.
    case chat
}

/// Which resources a refresh of the commission page fetches. The detail and the new ledger entries are always
/// fetched (the header, the overview and notifications read them); the rest only for the page on show.
public enum WorkRefresh {
    public static func resources(page: WorkPage, chatOpen: Bool, hasPullRequest: Bool) -> Set<WorkResource> {
        var out: Set<WorkResource> = [.plans]
        switch page {
        case .master: out.insert(.questions)
        case .bugs: out.insert(.bugs)
        case .pullRequest where hasPullRequest: out.insert(.pullRequest)
        case .overview, .piece, .worker, .pullRequest: break
        }
        if chatOpen { out.insert(.chat) }
        return out
    }
}
