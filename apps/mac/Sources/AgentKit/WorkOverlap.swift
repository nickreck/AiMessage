import Foundation

/// Another commission or errand in the same repo that touches the same files as this commission.
public struct WorkOverlap: Sendable, Equatable {
    public let kind: String
    public let id: String
    public let title: String
    public let basis: [String]
    public let paths: [String]
    /// Paths the daemon left out because of its cap.
    public let truncated: Int

    public init?(_ j: JSON) {
        let id = j.str("id")
        guard !id.isEmpty else { return nil }
        self.id = id
        kind = j.str("kind")
        title = j.str("title")
        basis = j.strings("basis")
        paths = j.strings("paths")
        truncated = Int(j.int("truncated") ?? 0)
    }

    public static func list(_ j: JSON) -> [WorkOverlap] { j.list("overlaps").compactMap(WorkOverlap.init) }
}

/// The words of the Overlapping work card on the commission Overview.
public enum OverlapText {
    /// How many shared paths an engineer sees for one overlap before "and N more".
    public static let pathLimit = 5

    public static func name(_ o: WorkOverlap) -> String {
        o.title.isEmpty ? "Other work" : o.title
    }

    public static func kindLabel(_ o: WorkOverlap) -> String { o.kind == "errand" ? "Errand" : "Commission" }

    /// The paths an engineer sees, at most `pathLimit`.
    public static func shownPaths(_ o: WorkOverlap) -> [String] { Array(o.paths.prefix(pathLimit)) }

    /// "and 3 more" when paths are hidden by the limit or by the daemon's cap; nil otherwise.
    public static func moreLine(_ o: WorkOverlap) -> String? {
        let hidden = max(0, o.paths.count - pathLimit) + o.truncated
        return hidden > 0 ? "and \(hidden) more" : nil
    }

    /// The one line under the title: the shared paths for an engineer, a plain sentence for a domain expert.
    public static func detail(_ o: WorkOverlap, audience: UserAudience) -> String {
        guard audience.showsKeys else { return "Changes some of the same files" }
        let shown = shownPaths(o)
        if shown.isEmpty { return "Changes some of the same files" }
        return ([shown.joined(separator: "\n")] + (moreLine(o).map { [$0] } ?? [])).joined(separator: "\n")
    }
}
