import Foundation

/// What the app has open in the main area, as far as choosing a commission page goes.
public enum OpenedTarget: Equatable, Sendable {
    case work(String)
    /// A session, a helper or anything else that is not a commission.
    case other
}

public enum WorkPages {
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

/// Which ledger entries belong to one piece.
public enum WorkLedger {
    /// What concerns one piece: the entries that name it in `data.piece`.
    public static func piece(_ entries: [WorkEntry], id: String) -> [WorkEntry] {
        guard !id.isEmpty else { return [] }
        return entries.filter { $0.data.str("piece") == id }
    }
}

/// What a snapshot id such as "fixture:request:pr:review:open" asks for: the fixture commission's page, the state of its
/// pull request, whether every collapsible section is open, and which inspector shows.
public struct FixturePageRequest: Equatable, Sendable {
    public let open: Bool
    /// The state of the pull request the page draws ("fixture:request:pr:<variant>"); empty for the default one.
    public let variant: String
    /// The inspector to open ("fixture:request:inspect:<name>", e.g. plan, piece, agent, deliverables, pr, spend, activity,
    /// questions, bugs, request or review); empty for none.
    public let inspect: String

    /// nil when `id` is not a fixture request. After "request" an optional "pr" with a variant names the pull request's
    /// state, an "inspect" with a name the inspector to open, and a trailing "open" opens every section. Any other
    /// segment draws the same page.
    public init?(_ id: String) {
        var parts = id.split(separator: ":", omittingEmptySubsequences: false).map(String.init)
        guard parts.count >= 2, parts[0] == "fixture", parts[1] == "request" else { return nil }
        parts.removeFirst(2)
        open = parts.last == "open"
        if open { parts.removeLast() }
        variant = parts.first == "pr" && parts.count > 1 ? parts[1] : ""
        if let at = parts.firstIndex(of: "inspect"), at + 1 < parts.count { inspect = parts[at + 1] } else { inspect = "" }
    }
}
