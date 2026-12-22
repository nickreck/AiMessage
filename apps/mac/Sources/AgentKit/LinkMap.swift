import Foundation

/// What GET /v1/links/graph answers: the items of a project's links and the links.
public struct LinkGraph: Equatable, Sendable {
    public let items: [LinkItem]
    public let links: [ItemLink]

    public init(items: [LinkItem], links: [ItemLink]) {
        self.items = items
        self.links = links
    }

    /// Reads the answer; an item or link that cannot be read is left out.
    public init(_ j: JSON) {
        self.init(items: j.list("items").map(LinkItem.init), links: LinkList.decode(j))
    }
}

/// The Work map: a layered picture of how a project's commissions and errands build on each other.
public enum LinkMap {
    /// One card: an item in a column (what it builds on sits further left) and a row within the column.
    public struct Node: Identifiable, Equatable, Sendable {
        public let item: LinkItem
        public let column: Int
        public let row: Int
        public var id: String { item.id }
    }

    /// One line between two cards. A "builds on" edge runs from the item that builds on to the item built on.
    public struct Edge: Identifiable, Equatable, Sendable {
        public let id: String
        public let from: String
        public let to: String
        public let buildsOn: Bool
        public let suggested: Bool
    }

    /// The cards and lines of a map.
    public struct Layout: Equatable, Sendable {
        public let nodes: [Node]
        public let edges: [Edge]
        public init(nodes: [Node], edges: [Edge]) {
            self.nodes = nodes
            self.edges = edges
        }

        public var columns: Int { (nodes.map(\.column).max() ?? -1) + 1 }
        public var isEmpty: Bool { nodes.isEmpty }
    }

    /// Places the items of `graph`. The column of an item is the length of the longest "builds on" path below it, so
    /// what is built on sits left and what builds on it sits right; "related to" links never move a card. Within a
    /// column the cards go by the time of their oldest link, then by title. A "builds on" loop (the daemon refuses
    /// them) cannot hang the layout: the step that closes it counts as column 0. An item a link names that the graph
    /// does not list is drawn too. O(V + E) for the columns, O(V log V) for the order.
    public static func layout(_ graph: LinkGraph) -> Layout {
        var items: [String: LinkItem] = [:]
        for item in graph.items { items[item.id] = item }
        for link in graph.links {
            items[link.from.id] = items[link.from.id] ?? link.from
            items[link.to.id] = items[link.to.id] ?? link.to
        }

        var builtOn: [String: [String]] = [:]
        var oldest: [String: Date] = [:]
        for link in graph.links {
            if link.kind == "builds_on" { builtOn[link.from.id, default: []].append(link.to.id) }
            guard let made = link.created else { continue }
            for end in [link.from.id, link.to.id] { oldest[end] = min(oldest[end] ?? made, made) }
        }

        var column: [String: Int] = [:]
        var walking: Set<String> = []
        func columnOf(_ id: String) -> Int {
            if let known = column[id] { return known }
            if !walking.insert(id).inserted { return -1 }
            let below = (builtOn[id] ?? []).map(columnOf).max() ?? -1
            walking.remove(id)
            column[id] = below + 1
            return below + 1
        }
        for id in items.keys.sorted() { _ = columnOf(id) }

        var byColumn: [Int: [LinkItem]] = [:]
        for (id, item) in items { byColumn[column[id] ?? 0, default: []].append(item) }
        let nodes = byColumn.keys.sorted().flatMap { col in
            (byColumn[col] ?? []).sorted { a, b in order(a, b, oldest) }.enumerated().map { Node(item: $1, column: col, row: $0) }
        }

        let edges = graph.links.map {
            Edge(id: $0.id, from: $0.from.id, to: $0.to.id, buildsOn: $0.kind == "builds_on", suggested: $0.suggested)
        }
        return Layout(nodes: nodes, edges: edges)
    }

    private static func order(_ a: LinkItem, _ b: LinkItem, _ oldest: [String: Date]) -> Bool {
        let (x, y) = (oldest[a.id] ?? .distantFuture, oldest[b.id] ?? .distantFuture)
        if x != y { return x < y }
        let byTitle = a.title.localizedCaseInsensitiveCompare(b.title)
        return byTitle == .orderedSame ? a.id < b.id : byTitle == .orderedAscending
    }

    /// The projects the picker offers: the known ones in their order, with `opened` first added if the list lacks it.
    public static func projects(known: [String], opened: String) -> [String] {
        opened.isEmpty || known.contains(opened) ? known : [opened] + known
    }
}

/// What the Work map sheet shows: the cards of the project on screen, or one error and no cards.
public struct LinkMapState: Equatable, Sendable {
    public private(set) var layout = LinkMap.Layout(nodes: [], edges: [])
    public private(set) var error = ""
    private var repo = ""

    public init() {}

    /// A load of `repo` starts. When it is another project than the last, the old project's cards and message go; a
    /// reload of the same project keeps them until the result arrives.
    public mutating func loading(_ repo: String) {
        if repo != self.repo { self = LinkMapState() }
        self.repo = repo
    }

    /// The graph of the project arrived.
    public mutating func loaded(_ graph: LinkGraph) {
        layout = LinkMap.layout(graph)
        error = ""
    }

    /// The load failed: no cards stay, so the message is never shown over another map.
    public mutating func loadFailed(_ message: String) {
        layout = LinkMap.Layout(nodes: [], edges: [])
        error = message
    }
}
