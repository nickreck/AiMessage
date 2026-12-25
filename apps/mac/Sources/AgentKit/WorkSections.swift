import Foundation

/// The blocks of the commission page: what needs the owner, what was delivered, the work itself (the request, the plan,
/// the agents and the pieces), and the folded history and spend.
public enum WorkSectionID: String, CaseIterable, Hashable, Sendable {
    case needsYou, summary, deliverables, wholeReview, work, history
}

extension WorkItem {
    /// How far this commission has got, as far as arranging its page goes.
    public var pageStage: WorkPageStage { WorkPageStage(phase: phase) }
}

/// How far a commission has got, as far as arranging its page goes.
public enum WorkPageStage: Sendable, Equatable {
    /// Planning, awaiting approval, ready, and a phase this app does not know.
    case planning
    /// Implementing, verifying and tweaking.
    case building
    /// The master has finished, or the commission was cancelled.
    case delivered

    public init(phase: String) {
        switch WorkPhase(rawValue: phase) {
        case .implementing, .verifying, .tweaking: self = .building
        case .cancelled: self = .delivered
        case let known? where known.masterFinished: self = .delivered
        default: self = .planning
        }
    }

    /// Whether the request's text starts open: only while the plan is still being made.
    public var requestStartsOpen: Bool { self == .planning }
    /// Whether the plan's text starts open: only while the plan is still being made.
    public var planStartsOpen: Bool { self == .planning }
    /// Whether the work block (request, plan and pieces) starts open: not once the commission is delivered.
    public var workStartsOpen: Bool { self != .delivered }
}

/// What a commission has, as far as showing its sections goes.
public struct WorkSectionFacts: Equatable, Sendable {
    /// A stall or violation notice, a decision, a waiting builder question or overlapping work.
    public var hasNeeds: Bool
    /// A pull request, a link the ledger recorded, or a pull request that failed to open.
    public var hasDeliverables: Bool
    /// The master's closing report.
    public var hasSummary: Bool
    /// A review of the whole change.
    public var hasWholeReview: Bool
    public var readOnly: Bool
    /// Where the commission is in its life; it decides the order of the blocks.
    public var stage: WorkPageStage

    public init(hasNeeds: Bool = false, hasDeliverables: Bool = false, hasSummary: Bool = false,
                hasWholeReview: Bool = false, readOnly: Bool = false, stage: WorkPageStage = .planning) {
        self.hasNeeds = hasNeeds
        self.hasDeliverables = hasDeliverables
        self.hasSummary = hasSummary
        self.hasWholeReview = hasWholeReview
        self.readOnly = readOnly
        self.stage = stage
    }
}

public enum WorkSections {
    /// Every section in the page order of `stage`, before any is left out.
    public static func order(_ stage: WorkPageStage) -> [WorkSectionID] {
        visible(WorkSectionFacts(hasNeeds: true, hasDeliverables: true, hasSummary: true, hasWholeReview: true, stage: stage))
    }

    /// The sections to draw, in page order. A section with nothing to show is left out. The outcome (summary,
    /// deliverables, review) comes before the work once the commission is delivered, and after it until then.
    public static func visible(_ facts: WorkSectionFacts) -> [WorkSectionID] {
        let outcome: [WorkSectionID] = [
            facts.hasSummary ? .summary : nil,
            facts.hasDeliverables ? .deliverables : nil,
            facts.hasWholeReview ? .wholeReview : nil,
        ].compactMap { $0 }
        let body: [WorkSectionID] = facts.stage == .delivered ? outcome + [.work] : [.work] + outcome
        return (facts.hasNeeds && !facts.readOnly ? [.needsYou] : []) + body + [.history]
    }

    /// The section `delta` steps from `section` in `list`, staying on its ends. From nothing, or from a section that is
    /// no longer listed, a step forward goes to the first listed section after where it sits in the order of `stage`
    /// (the last one if none is) and a step back to the first section. Nil for an empty list.
    public static func step(from section: WorkSectionID?, by delta: Int, in list: [WorkSectionID], stage: WorkPageStage) -> WorkSectionID? {
        guard let first = list.first, let last = list.last else { return nil }
        if let section, let index = list.firstIndex(of: section) { return list[min(max(index + delta, 0), list.count - 1)] }
        guard delta > 0 else { return first }
        let full = order(stage)
        guard let section, let at = full.firstIndex(of: section) else { return first }
        return list.first { full.firstIndex(of: $0)! > at } ?? last
    }
}
