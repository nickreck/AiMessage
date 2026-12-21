import AgentKit
import Foundation
import Observation

/// A commission's page: its status, its plan, its ledger in plain words, and what waits on the
/// person, which they can answer, approve or send back from here.
@MainActor
@Observable
public final class CommissionModel: MacEventReceiver {
    public let id: String
    public private(set) var detail: WorkDetail?
    public private(set) var feed = WorkFeed()
    public private(set) var error: String?
    /// True while an answer, approval or rejection is on its way.
    public private(set) var acting = false

    @ObservationIgnored private let connection: MacConnection
    /// The reload under way, if any; tests wait on it.
    @ObservationIgnored private(set) var refreshing: Task<Void, Never>?

    public init(id: String, connection: MacConnection) {
        self.id = id
        self.connection = connection
        connection.register(self)
    }

    /// The questions and approvals waiting on the person, oldest first.
    public var waiting: [WorkEntry] {
        guard let detail, !detail.work.isReadOnly else { return [] }
        return WorkNeeds.items(detail.openItems)
    }

    /// The plan to read: the one waiting for approval, else the one in force.
    public var plan: WorkPlan? { detail?.proposed ?? detail?.plan }

    /// The ledger in plain words, newest first.
    public var activity: [WorkFeedView.Row] {
        WorkFeedView.visible(feed.entries).map { ActivityText.row($0, entries: feed.entries) }
    }

    /// What the phone can do with an open item. Budget raises need the Mac's budget screen.
    public enum Decision: Equatable {
        case approvePlan
        case answer
        case onMac
    }

    public static func decision(for entry: WorkEntry) -> Decision {
        if entry.kind == "approval_request" { return entry.isBudgetRequest ? .onMac : .approvePlan }
        return .answer
    }

    // MARK: Loading

    /// Fetches the page and the ledger entries after the last one held.
    public func load() async {
        do {
            let page = try await connection.json("GET", "/v1/work/\(id)")
            let entries = try await connection.json("GET", feed.path(work: id))
            detail = WorkDetail(page)
            feed.merge(page: entries)
            error = nil
        } catch {
            self.error = connection.explain(error)
        }
    }

    func receive(_ event: MacEvent) {
        let ours = event.type == "work" && event.data.str("id") == id
        guard event.type == "hello" || ours, refreshing == nil else { return }
        refreshing = Task {
            await load()
            refreshing = nil
        }
    }

    // MARK: Acting

    /// Answers a question with what was picked and typed for its options, keyed by question text.
    @discardableResult
    public func answer(_ entry: WorkEntry, choices: ChatAnswers) async -> Bool {
        await act("answer", ["entry": entry.id, "answers": choices.reply(for: entry.questions)])
    }

    /// Answers a question in the person's own words.
    @discardableResult
    public func answer(_ entry: WorkEntry, text: String) async -> Bool {
        let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty else { return false }
        return await act("answer", ["entry": entry.id, "text": words])
    }

    /// Leaves the choice to the master.
    @discardableResult
    public func leaveToMaster(_ entry: WorkEntry) async -> Bool {
        await act("answer", ["entry": entry.id, "you_decide": true])
    }

    @discardableResult
    public func approve(_ entry: WorkEntry) async -> Bool {
        await act("approve", ["version": entry.version])
    }

    /// Sends the plan back with what should change, which the master reads.
    @discardableResult
    public func reject(_ entry: WorkEntry, reason: String) async -> Bool {
        await act("reject", ["version": entry.version, "reason": reason.trimmingCharacters(in: .whitespacesAndNewlines)])
    }

    /// Posts one action. The daemon answers with the page as it now is.
    private func act(_ action: String, _ body: JSON) async -> Bool {
        acting = true
        defer { acting = false }
        do {
            let page = try await connection.json("POST", "/v1/work/\(id)/\(action)", body)
            if let next = WorkDetail(page) { detail = next } else { await load() }
            error = nil
            return true
        } catch {
            self.error = connection.explain(error)
            return false
        }
    }
}
