import Foundation

/// The sections of the commission page, top to bottom: what needs the owner, what was delivered, who works on it,
/// how it was made, and the settings.
public enum WorkSectionID: String, CaseIterable, Hashable, Sendable {
    case needsYou, deliverables, summary, agents, request, plan, pieces, wholeReview, spend, activity, questions, bugs, related, involvement, details
}

/// What a commission has, as far as showing its sections goes.
public struct WorkSectionFacts: Equatable, Sendable {
    /// A stall or violation notice, a decision, a waiting builder question or overlapping work.
    public var hasNeeds: Bool
    /// A pull request, a link the ledger recorded, or a pull request that failed to open.
    public var hasDeliverables: Bool
    /// The master's closing report.
    public var hasSummary: Bool
    /// The master has made a board of pieces.
    public var hasPieces: Bool
    /// A review of the whole change.
    public var hasWholeReview: Bool
    public var readOnly: Bool
    /// The orchestrator's counters.
    public var hasHealth: Bool

    public init(hasNeeds: Bool = false, hasDeliverables: Bool = false, hasSummary: Bool = false, hasPieces: Bool = false,
                hasWholeReview: Bool = false, readOnly: Bool = false, hasHealth: Bool = false) {
        self.hasNeeds = hasNeeds
        self.hasDeliverables = hasDeliverables
        self.hasSummary = hasSummary
        self.hasPieces = hasPieces
        self.hasWholeReview = hasWholeReview
        self.readOnly = readOnly
        self.hasHealth = hasHealth
    }
}

public enum WorkSections {
    /// The sections to draw, in page order. A section with nothing to show is left out.
    public static func visible(_ facts: WorkSectionFacts) -> [WorkSectionID] {
        WorkSectionID.allCases.filter { section in
            switch section {
            case .needsYou: return facts.hasNeeds && !facts.readOnly
            case .deliverables: return facts.hasDeliverables
            case .summary: return facts.hasSummary
            case .pieces: return facts.hasPieces
            case .wholeReview: return facts.hasWholeReview
            case .related: return !facts.readOnly
            case .details: return facts.hasHealth
            case .agents, .request, .plan, .spend, .activity, .questions, .bugs, .involvement: return true
            }
        }
    }

    /// The section `delta` steps from `section` in `list`, staying on its ends. From nothing, or from a section that is
    /// no longer listed, a step forward goes to the first listed section after where it would sit (the last one if
    /// none is) and a step back to the first section. Nil for an empty list.
    public static func step(from section: WorkSectionID?, by delta: Int, in list: [WorkSectionID]) -> WorkSectionID? {
        guard let first = list.first, let last = list.last else { return nil }
        if let section, let index = list.firstIndex(of: section) { return list[min(max(index + delta, 0), list.count - 1)] }
        guard delta > 0 else { return first }
        guard let section, let at = WorkSectionID.allCases.firstIndex(of: section) else { return first }
        return list.first { WorkSectionID.allCases.firstIndex(of: $0)! > at } ?? last
    }
}
