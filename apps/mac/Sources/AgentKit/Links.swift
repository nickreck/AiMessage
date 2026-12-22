import Foundation

/// One end of a link: a commission or an errand, as GET /v1/links describes it.
public struct LinkItem: Equatable, Sendable {
    /// "commission" or "errand".
    public let kind: String
    public let id: String
    public let title: String
    public let repo: String
    public let status: String
    public let closed: Bool
    public let prNumber: Int?
    public let prURL: String

    public init(_ j: JSON) {
        kind = j.str("kind")
        id = j.str("id")
        title = j.str("title")
        repo = j.str("repo")
        status = j.str("status")
        closed = j.bool("closed")
        prNumber = j.int("pr_number").map(Int.init).flatMap { $0 > 0 ? $0 : nil }
        prURL = j.str("pr_url")
    }

    public var isCommission: Bool { kind == "commission" }

    /// "Commission" or "Errand".
    public var kindText: String { isCommission ? "Commission" : "Errand" }
}

/// One link between two items, as the daemon sends it.
public struct ItemLink: Identifiable, Equatable, Sendable {
    public let id: String
    /// "builds_on" (from builds on to) or "related_to".
    public let kind: String
    public let from: LinkItem
    public let to: LinkItem
    /// True until the owner keeps it.
    public let suggested: Bool
    /// Why the assistant suggested it; empty for a link the owner made.
    public let reason: String
    /// When the link was made; nil when the daemon sent no readable time.
    public let created: Date?

    public init?(_ j: JSON) {
        guard !j.str("id").isEmpty, ["builds_on", "related_to"].contains(j.str("kind")) else { return nil }
        id = j.str("id")
        kind = j.str("kind")
        from = LinkItem(j.obj("from"))
        to = LinkItem(j.obj("to"))
        suggested = j.str("state") == "suggested"
        reason = j.str("reason")
        created = SessionOrder.date(j.str("created_at"))
    }

    /// The other end of the link as seen from `itemID`; nil when `itemID` is neither end.
    public func other(than itemID: String) -> LinkItem? {
        if from.id == itemID { return to }
        return to.id == itemID ? from : nil
    }
}

/// What GET /v1/links answers.
public enum LinkList {
    /// The links of the answer; one that cannot be read is left out.
    public static func decode(_ j: JSON) -> [ItemLink] { j.list("links").compactMap(ItemLink.init) }
}

/// One row of the Related work section: the other item and how it is linked.
public struct RelatedRow: Identifiable, Equatable, Sendable {
    public let link: ItemLink
    public let item: LinkItem
    public var id: String { link.id }
    public var suggested: Bool { link.suggested }
    public var reason: String { link.reason }
}

/// A titled group of rows: "Builds on", "Built on by" or "Related to".
public struct RelatedGroup: Identifiable, Equatable, Sendable {
    public let title: String
    public let rows: [RelatedRow]
    public var id: String { title }
}

/// The Related work section of one item.
public enum RelatedWork {
    /// The groups of `links` as seen from `itemID`, in the order Builds on, Built on by, Related to; an empty group is
    /// left out. Within a group the suggested rows come first, then by title. O(n log n) for n links.
    public static func groups(links: [ItemLink], selfID itemID: String) -> [RelatedGroup] {
        var buildsOn: [RelatedRow] = [], builtOnBy: [RelatedRow] = [], related: [RelatedRow] = []
        for link in links {
            guard let item = link.other(than: itemID) else { continue }
            let row = RelatedRow(link: link, item: item)
            if link.kind == "related_to" { related.append(row) }
            else if link.from.id == itemID { buildsOn.append(row) }
            else { builtOnBy.append(row) }
        }
        return [("Builds on", buildsOn), ("Built on by", builtOnBy), ("Related to", related)]
            .filter { !$0.1.isEmpty }
            .map { RelatedGroup(title: $0.0, rows: $0.1.sorted(by: order)) }
    }

    private static func order(_ a: RelatedRow, _ b: RelatedRow) -> Bool {
        if a.suggested != b.suggested { return a.suggested }
        let byTitle = a.item.title.localizedCaseInsensitiveCompare(b.item.title)
        return byTitle == .orderedSame ? a.id < b.id : byTitle == .orderedAscending
    }
}

/// The requests of the Related work section.
public enum LinkRequests {
    /// The links of one commission or errand.
    public static func list(item: String) -> String {
        "/v1/links?item=" + (item.addingPercentEncoding(withAllowedCharacters: queryValueAllowed) ?? item)
    }

    /// Every link with an end in one project, and the items at their ends.
    public static func graph(repo: String) -> String {
        "/v1/links/graph?repo=" + (repo.addingPercentEncoding(withAllowedCharacters: queryValueAllowed) ?? repo)
    }

    /// Makes a confirmed link: POST this path with `create`.
    public static let create = "/v1/links"
    public static func confirm(_ link: String) -> String { path(link) + "/confirm" }
    /// Declines a suggestion or removes a link: DELETE this path.
    public static func remove(_ link: String) -> String { path(link) }

    /// The body of a new link: `from` builds on `to`, or the two are related. `related` ignores the order.
    public static func body(from: String, to: String, buildsOn: Bool) -> JSON {
        ["from": from, "to": to, "kind": buildsOn ? "builds_on" : "related_to"]
    }

    private static func path(_ link: String) -> String {
        "/v1/links/" + (link.addingPercentEncoding(withAllowedCharacters: segmentAllowed) ?? link)
    }

    private static let segmentAllowed = CharacterSet.urlPathAllowed.subtracting(CharacterSet(charactersIn: "/"))
    private static let queryValueAllowed = CharacterSet.urlQueryAllowed.subtracting(CharacterSet(charactersIn: "&=+#/?"))
}

/// What the Related work section shows: the links, and one message about a refused action or a failed load.
public struct RelatedState: Equatable, Sendable {
    public private(set) var links: [ItemLink] = []
    private var actionError = ""
    private var loadError = ""

    public init() {}

    /// The message to show: a refused action's, else a failed load's; empty when there is none.
    public var error: String { actionError.isEmpty ? loadError : actionError }

    /// The owner starts an action: the message of the last one goes.
    public mutating func begin() { actionError = "" }

    /// An action was refused; its message stays through the reload that follows.
    public mutating func refused(_ message: String) { actionError = message }

    /// A reload brought the links: a failed load's message goes, a refused action's stays.
    public mutating func loaded(_ links: [ItemLink]) {
        self.links = links
        loadError = ""
    }

    /// A reload failed.
    public mutating func loadFailed(_ message: String) { loadError = message }
}

/// A commission the Link to… sheet may offer.
public struct CommissionPick: Equatable, Sendable {
    public let id: String, title: String, repo: String
    public init(id: String, title: String, repo: String) { self.id = id; self.title = title; self.repo = repo }
}

/// A session the Link to… sheet may offer when it is an errand.
public struct SessionPick: Equatable, Sendable {
    public let id: String, name: String, repo: String, role: String, workID: String
    public init(id: String, name: String, repo: String, role: String, workID: String) {
        self.id = id; self.name = name; self.repo = repo; self.role = role; self.workID = workID
    }
}

/// One item of the Link to… sheet.
public struct LinkChoice: Identifiable, Equatable, Sendable {
    public let id: String
    public let title: String
}

public extension RelatedWork {
    /// Whether a session is an errand that can be linked: not a commission's manager, worker or reviewer, and not started
    /// from a commission.
    static func isLinkable(role: String, workID: String) -> Bool {
        workID.isEmpty && !["manager", "worker", "reviewer"].contains(role)
    }

    /// What the Link to… sheet offers for `itemID` of project `repo`: the project's commissions, then its errands, each in
    /// the order given; never the item itself and never a commission's own agents.
    static func choices(itemID: String, repo: String, commissions: [CommissionPick], sessions: [SessionPick]) -> [LinkChoice] {
        let work = commissions.filter { $0.repo == repo && $0.id != itemID }
            .map { LinkChoice(id: $0.id, title: "Commission: \($0.title)") }
        let errands = sessions.filter { $0.repo == repo && $0.id != itemID && isLinkable(role: $0.role, workID: $0.workID) }
            .map { LinkChoice(id: $0.id, title: "Errand: \($0.name)") }
        return work + errands
    }
}
