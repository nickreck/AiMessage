import Foundation

/// The cards of the commission page's overview, top to bottom: what needs the owner, what was delivered, the work
/// itself, the spend, and links to the activity, the questions and the bugs. Each card is short; its full detail opens
/// in the inspector (`WorkInspector`).
public enum WorkSectionID: String, CaseIterable, Hashable, Sendable {
    case needsYou, deliverable, work, spend, links
}

/// What the inspector on the right of the commission page shows: the full view behind one overview row or card.
public enum WorkInspector: Hashable, Sendable {
    /// The deliverable card's summary row: the links the ledger recorded and the master's final report.
    case deliverables
    /// One pull request, by its project; opened from its own row on the deliverable card.
    case pullRequest(String)
    /// What the owner asked for, as it was written.
    case request
    case plan
    /// One piece of the board, by its id.
    case piece(String)
    /// Every agent of the commission, as a list that opens each one.
    case agents
    /// One agent, by its session id; opened from the list of agents or from its piece.
    case agent(String)
    case wholeReview
    case spend
    case activity
    case questions
    case bugs

    /// The overview card the target is opened from, so the section keys and the page agree on where it sits.
    public var card: WorkSectionID {
        switch self {
        case .deliverables, .pullRequest: return .deliverable
        case .request, .plan, .piece, .wholeReview: return .work
        case .spend: return .spend
        case .agents, .agent, .activity, .questions, .bugs: return .links
        }
    }

    /// Whether the panel showing this target belongs to the `link` under the cards: an agent opens from Agents.
    public func opens(from link: WorkInspector) -> Bool {
        if case .agent = self { return link == .agents }
        return self == link
    }

    /// The panel's name, for its close button and for VoiceOver.
    public var title: String {
        switch self {
        case .deliverables: return "Deliverable"
        case .pullRequest: return "Pull request"
        case .request: return "What you asked for"
        case .plan: return "Plan"
        case .piece: return "Piece"
        case .agents: return "Agents"
        case .agent: return "Agent"
        case .wholeReview: return "Review of the whole change"
        case .spend: return "Spend"
        case .activity: return "Activity"
        case .questions: return "Questions"
        case .bugs: return "Bugs"
        }
    }
}

/// The one panel on the right of the commission page: the chat with the master or the inspector. Opening one
/// replaces the other.
public enum WorkPanel: Hashable, Sendable {
    case chat
    case inspector(WorkInspector)

    public var inspector: WorkInspector? {
        if case .inspector(let target) = self { return target }
        return nil
    }
}

/// What a commission has, as far as showing its overview goes.
public struct WorkSectionFacts: Equatable, Sendable {
    /// One session of the commission and its raw role ("manager", "worker", "reviewer").
    public struct Agent: Equatable, Sendable {
        public var id: String
        public var role: String

        public init(_ id: String, role: String = "") {
            self.id = id
            self.role = role
        }
    }

    /// One piece of the board and the sessions building and reviewing it; empty when it has none yet.
    public struct Piece: Equatable, Sendable {
        public var id: String
        public var builder: String
        public var reviewer: String

        public init(_ id: String, builder: String = "", reviewer: String = "") {
            self.id = id
            self.builder = builder
            self.reviewer = reviewer
        }
    }

    /// A stall or violation notice, a decision, a waiting builder question or overlapping work.
    public var hasNeeds: Bool
    /// A pull request, a link the ledger recorded, or a pull request that failed to open.
    public var hasDeliverables: Bool
    /// The master's closing report.
    public var hasSummary: Bool
    /// The projects whose pull request the daemon has read, in order, the main project first.
    public var pullRequestProjects: [String]
    /// The board's pieces, in board order; empty before the master has made a board.
    public var pieces: [Piece]
    /// The sessions of the commission, in the detail's order.
    public var agents: [Agent]
    /// A review of the whole change.
    public var hasWholeReview: Bool
    public var readOnly: Bool

    public init(hasNeeds: Bool = false, hasDeliverables: Bool = false, hasSummary: Bool = false, pullRequestProjects: [String] = [], pieces: [Piece] = [],
                agents: [Agent] = [], hasWholeReview: Bool = false, readOnly: Bool = false) {
        self.hasNeeds = hasNeeds
        self.hasDeliverables = hasDeliverables
        self.hasSummary = hasSummary
        self.pullRequestProjects = pullRequestProjects
        self.pieces = pieces
        self.agents = agents
        self.hasWholeReview = hasWholeReview
        self.readOnly = readOnly
    }
}

public enum WorkSections {
    /// The overview cards to draw, in page order. Needs you shows only when something needs the owner and the
    /// commission can still change; the deliverable card only once there is something to show in it.
    public static func visible(_ facts: WorkSectionFacts) -> [WorkSectionID] {
        WorkSectionID.allCases.filter { card in
            switch card {
            case .needsYou: return facts.hasNeeds && !facts.readOnly
            case .deliverable: return facts.hasDeliverables || facts.hasSummary
            case .work, .spend, .links: return true
            }
        }
    }

    /// The rows of "The work" card: what was asked, the plan, one row per piece and the review of the whole change once
    /// there is one. The agents are behind the Agents link, so the card stays short.
    public static func workRows(_ facts: WorkSectionFacts) -> [WorkInspector] {
        var rows: [WorkInspector] = [.request, .plan]
        rows += facts.pieces.map { .piece($0.id) }
        if facts.hasWholeReview { rows.append(.wholeReview) }
        return rows
    }

    /// The rows of the deliverable card: one per pull request the daemon has read, then a row for the links the
    /// ledger recorded (while there are no pull requests) and the master's closing report.
    public static func deliverableRows(_ facts: WorkSectionFacts) -> [WorkInspector] {
        let pullRequests = facts.pullRequestProjects.map(WorkInspector.pullRequest)
        let needsSummaryRow = facts.hasSummary || (pullRequests.isEmpty && facts.hasDeliverables)
        return needsSummaryRow ? pullRequests + [.deliverables] : pullRequests
    }

    /// One line of the Agents panel: a session and the pieces it builds or reviews, in board order.
    public struct AgentLine: Equatable, Sendable {
        public let id: String
        public let pieces: [String]
    }

    /// The Agents panel's lines: the master first, then every other session in the detail's order, each once.
    public static func agentLines(_ facts: WorkSectionFacts) -> [AgentLine] {
        let masters = facts.agents.filter { $0.role == "manager" }.prefix(1)
        var seen = Set<String>()
        return (masters + facts.agents).compactMap { agent in
            guard seen.insert(agent.id).inserted else { return nil }
            let pieces = facts.pieces.filter { $0.builder == agent.id || $0.reviewer == agent.id }.map(\.id)
            return AgentLine(id: agent.id, pieces: pieces)
        }
    }

    /// The plan row's words: its version and where it stands, or that there is none yet.
    public static func planLine(current: WorkPlan?, proposed: WorkPlan?) -> String {
        guard let plan = current ?? proposed else { return "Not written yet" }
        if plan.isProposed { return "Version \(plan.version) · waiting for your approval" }
        if let proposed, proposed.version != plan.version { return "Version \(plan.version) · a change is waiting for your approval" }
        return "Version \(plan.version) · approved"
    }

    /// The links under the cards.
    public static let links: [WorkInspector] = [.agents, .activity, .questions, .bugs]

    /// The panel to keep after the commission changed: an inspector whose subject is gone (a piece the master
    /// dropped, an agent that left, a deliverable card no longer shown) closes; the chat and the rest stay.
    public static func keep(_ panel: WorkPanel?, _ facts: WorkSectionFacts) -> WorkPanel? {
        guard let target = panel?.inspector else { return panel }
        switch target {
        case .deliverables: return deliverableRows(facts).contains(.deliverables) ? panel : nil
        case .pullRequest(let project): return facts.pullRequestProjects.contains(project) ? panel : nil
        case .piece(let id): return facts.pieces.contains { $0.id == id } ? panel : nil
        case .agent(let id): return facts.agents.contains { $0.id == id } ? panel : nil
        case .wholeReview: return facts.hasWholeReview ? panel : nil
        case .request, .plan, .agents, .spend, .activity, .questions, .bugs: return panel
        }
    }

    /// The card `delta` steps from `section` in `list`, staying on its ends. From nothing, or from a card that is
    /// no longer listed, a step forward goes to the first listed card after where it would sit (the last one if
    /// none is) and a step back to the first card. Nil for an empty list.
    public static func step(from section: WorkSectionID?, by delta: Int, in list: [WorkSectionID]) -> WorkSectionID? {
        guard let first = list.first, let last = list.last else { return nil }
        if let section, let index = list.firstIndex(of: section) { return list[min(max(index + delta, 0), list.count - 1)] }
        guard delta > 0 else { return first }
        guard let section, let at = WorkSectionID.allCases.firstIndex(of: section) else { return first }
        return list.first { WorkSectionID.allCases.firstIndex(of: $0)! > at } ?? last
    }
}

/// The deliverable card's line for one pull request: its state, its checks and what the owner can do next.
public struct WorkDeliverableLine: Equatable, Sendable {
    /// "Pull request #42".
    public let title: String
    public let state: String
    /// "Checks: 1 failing · 2 passing", or nil without checks.
    public let checks: String?
    /// What happens next, in plain words; nil when nothing is waiting on anyone.
    public let next: String?

    public init(title: String, state: String, checks: String?, next: String?) {
        self.title = title
        self.state = state
        self.checks = checks
        self.next = next
    }

    public init(_ pr: PullRequestPage) {
        let state = pr.state.uppercased()
        let tally = OverviewFormat.checkTally(states: pr.json.list("checks").map { $0.str("state") })
        let ci: String? = switch pr.ci {
        case "passing": "passing"
        case "failing": "failing"
        case "pending": "still running"
        default: nil
        }
        let next: String?
        if state == "MERGED" || state == "CLOSED" {
            next = nil
        } else if let merge = pr.merge {
            next = merge.line
        } else if let blocked = pr.tweakBlockedText {
            next = blocked
        } else if pr.canMarkReady {
            next = "Next: mark it ready for review when you are happy with it."
        } else if pr.canMerge {
            next = "Next: review it and merge it. Merging finishes this commission."
        } else {
            next = nil
        }
        self.init(title: "Pull request #\(pr.number)",
                  state: state == "MERGED" ? "Merged" : state == "CLOSED" ? "Closed without merging" : pr.draft ? "Draft" : "Open for review",
                  checks: (tally ?? ci).map { "Checks: " + $0 }, next: next)
    }

    public init(_ d: DeliverableInfo) {
        self.init(title: d.label, state: d.stateText, checks: nil, next: nil)
    }
}
