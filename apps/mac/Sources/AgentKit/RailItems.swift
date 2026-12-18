import Foundation

// The Factory view's icon rail: which requests it lists, how far along each one is, and when it shows a badge or a dot.
// Pure logic only; the views are in Sources/AiMessage.

/// One request in the rail: an icon with a progress ring.
public struct RailItem: Identifiable, Equatable, Sendable {
    /// The selection id, the same as the sidebar row's.
    public let id: String
    public let title: String
    /// Where it stands, in words: "Building · 2 of 5 pieces", "Waiting for your approval".
    public let status: String
    /// One capital letter for the middle of the ring.
    public let monogram: String
    /// How far along, 0 to 1; nil when there is nothing to measure (a quick fix).
    public let progress: Double?
    public let needsYou: Int
    public let isFast: Bool

    /// The red dot: something waits on the owner.
    public var showsDot: Bool { needsYou > 0 }
}

public enum RailItems {
    /// The requests the rail lists: what the sidebar's "In progress" section lists, in the same order (what
    /// waits on you first, then the newest change), so the arrow keys walk the rail top to bottom.
    public static func items(groups: [RequestGroup]) -> [RailItem] {
        groups.filter { $0.kind == .waiting || $0.kind == .inProgress }.flatMap { $0.rows.map(item) }
    }

    public static func item(_ row: RequestRow) -> RailItem {
        let status: String
        let progress: Double?
        switch row.source {
        case .work(let w):
            progress = fraction(phase: w.phase, pieces: w.pieces)
            status = [row.stage, w.pieces?.text].compactMap { $0 }.joined(separator: " · ")
        case .fast:
            progress = nil
            status = row.stage
        }
        return RailItem(id: row.id, title: row.title, status: status, monogram: monogram(row.title), progress: progress,
                        needsYou: row.needsYou, isFast: row.isFast)
    }

    /// Pieces merged over pieces in all when the request has pieces; otherwise where its phase sits in the
    /// stepper (planning is one step of six, delivered all six).
    public static func fraction(phase: String, pieces: PieceProgress?) -> Double? {
        if let pieces, pieces.total > 0 { return clamp(Double(pieces.done) / Double(pieces.total)) }
        let steps = WorkPhase.steps
        guard let current = WorkPhase(rawValue: phase), let index = steps.firstIndex(of: current) else { return nil }
        return Double(index + 1) / Double(steps.count)
    }

    /// The first letter or digit of the title, capitalised; "•" for a title with none.
    public static func monogram(_ title: String) -> String {
        guard let c = title.first(where: { $0.isLetter || $0.isNumber }) else { return "•" }
        return String(c).uppercased()
    }

    /// The count in the red badge: nothing for zero, "99+" past 99.
    public static func badge(_ count: Int) -> String? {
        count <= 0 ? nil : (count > 99 ? "99+" : String(count))
    }

    private static func clamp(_ x: Double) -> Double { min(1, max(0, x)) }
}
