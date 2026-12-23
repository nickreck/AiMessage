import AgentKit
import Foundation
import Observation

/// Analytics, as the Mac's window shows it, for one of the person's own Macs: the tab, the period and how far back, and
/// the answers that Mac sent. Each answer is asked for with an analytics.report command and comes back as a reply in the
/// person's own cloud space, which nobody else can read. Answers are kept per question, so coming back to a tab or a
/// period draws at once, and the last figures still show when the Mac is offline.
@MainActor
@Observable
public final class AnalyticsModel {
    /// What one question shows: its last answer and when the Mac sent it, whether it is being asked, and why the last
    /// ask failed.
    public struct Figure {
        /// The last answer, nil before the first.
        public let json: JSON?
        /// When the Mac sent the last answer.
        public let fetchedAt: Date?
        /// True while the Mac is asked.
        public let loading: Bool
        /// Why the last ask failed, in plain words; nil when it worked.
        public let problem: String?
    }

    /// The Mac asked; the one seen most recently to start with. Another Mac's Explore filters are its own.
    public var machineID: String {
        didSet { if oldValue != machineID { facets = [:] } }
    }
    /// The tab on screen.
    public var tab: AnalyticsTab = .overview
    /// The period every tab but Questions follows; choosing another goes back to the current one.
    public var period: AnalyticsPeriod = .standard {
        didSet { if oldValue != period { page = 0 } }
    }
    /// How many periods back: 0 is the current one.
    public var page = 0
    /// The Explore tab's question.
    public var explore = ExploreDraft()
    /// The values each dimension takes in the chosen dataset, for Explore's filters; from its first answer.
    public private(set) var facets: [String: [JSON]] = [:]
    private var entries: [Key: Entry] = [:]
    /// How many asks of each answer are on their way.
    private var asking: [Key: Int] = [:]
    private var problems: [Key: Problem] = [:]

    /// The most answers kept; the least recently used goes first.
    static let capacity = 64
    /// How long an answer that can still change (the current period, the questions list) is used before it is asked again.
    static let freshFor: TimeInterval = 60
    /// The most questions asked of the Mac at once.
    static let inFlight = 4

    @ObservationIgnored private let home: HomeModel
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let wait: @Sendable (Duration) async throws -> Void
    @ObservationIgnored private let pollEvery: Duration
    @ObservationIgnored private let pollLimit: Int
    /// When each answer was last used, by a count that only grows; the smallest goes first when the store is full.
    @ObservationIgnored private var lastUse: [Key: UInt64] = [:]
    @ObservationIgnored private var uses: UInt64 = 0

    /// wait is the pause between looks for the Mac's reply, pollEvery long, at most pollLimit times before the Mac counts
    /// as not answering; now is the clock answers are aged by.
    public init(home: HomeModel, now: @escaping @Sendable () -> Date = { Date() },
                wait: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
                pollEvery: Duration = .seconds(2), pollLimit: Int = 30) {
        self.home = home
        self.now = now
        self.wait = wait
        self.pollEvery = pollEvery
        self.pollLimit = pollLimit
        machineID = home.machines.max { ($0.lastSeenAt ?? .distantPast) < ($1.lastSeenAt ?? .distantPast) }?.machineID ?? ""
    }

    /// How many answers are kept.
    var keptCount: Int { entries.count }

    /// How many failed asks are remembered.
    var problemCount: Int { problems.count }

    /// The person's own Macs, the only ones Analytics is asked of.
    public var machines: [CloudMachine] { home.machines }

    /// The chosen Mac.
    public var machine: CloudMachine? { home.machines.first { $0.machineID == machineID } }

    // MARK: What the tab shows

    /// What ask shows for the chosen Mac, period and page.
    public func figure(_ ask: AnalyticsAsk) -> Figure {
        let key = key(ask)
        return Figure(json: entries[key]?.json, fetchedAt: entries[key]?.fetchedAt, loading: asking[key] != nil,
                      problem: problems[key]?.text)
    }

    /// The hours report (GET /v1/analytics): your time, spend by agent, sessions, pull requests and branches.
    public var hours: JSON { json(.report(.overview)) ?? [:] }
    /// The business report: what was delivered, what it cost and how much of your time it took.
    public var business: BusinessReport? { json(.report(.business)).map(BusinessReport.init) }
    /// The delivery report: commissions in flight, what waits on you and how work flows.
    public var delivery: DeliveryReport? { json(.report(.delivery)).map(DeliveryReport.init) }
    /// The quality report: bugs, how fast they are fixed and what fixing costs.
    public var quality: QualityReport? { json(.report(.quality)).map(QualityReport.init) }
    /// The latest questions builders and reviewers asked the master, whatever the period.
    public var questions: QuestionList? { json(.report(.questions)).map(QuestionList.init) }
    /// What Explore can ask about; empty until the Mac sends it.
    public var schema: ExploreSchema { ExploreSchema(json(.report(.schema)) ?? [:]) }

    /// The answer to an explore question of the chosen period, or (previous) of the one before.
    public func answer(_ q: ExploreQuery, previous: Bool = false) -> ExploreAnswer? {
        json(.question(q, previous: previous)).map(ExploreAnswer.init(raw:))
    }

    /// The Explore tab's question as it is asked.
    public var exploreAsk: AnalyticsAsk? {
        let schema = schema
        return explore.canAsk(schema) ? .question(explore.effective(schema)) : nil
    }

    /// The hours of each day as CSV, as the Mac's "Copy hours CSV" copies them.
    public var hoursCSV: String { hours.str("hours_csv") }

    /// "Dec 1 to Dec 31, 2026": the period's dates, from the business report or else the hours report; empty for Questions.
    public var rangeText: String {
        guard tab.followsPeriod else { return "" }
        if let b = business, !b.rangeText.isEmpty { return b.rangeText }
        return BusinessFormat.range(from: hours.str("from"), to: hours.str("to"))
    }

    /// How old the tab's figures are, and, when the Mac didn't answer, that they are the last ones fetched; nil before any.
    public var ageText: String? {
        let keys = asks.map(key)
        guard let oldest = keys.compactMap({ entries[$0]?.fetchedAt }).min() else { return nil }
        let age = Self.ago(now().timeIntervalSince(oldest))
        if keys.contains(where: { problems[$0] == .noAnswer }) {
            return "Your Mac didn't answer, so these are the last figures fetched, \(age)."
        }
        return "Fetched \(age)."
    }

    /// The notes of the tab's explore answers, once each, as the Mac shows them under the tab.
    public var notes: [String] {
        Array(Set(asks.filter { $0.explore != nil }.compactMap(json).flatMap { ExploreAnswer(raw: $0).notes })).sorted()
    }

    /// What an errand is called, when it is in a repo followed; else the start of its id, as the Mac shows a session it
    /// doesn't know.
    public func sessionName(_ id: String) -> String {
        home.items.first { $0.kind == .errand && $0.recordID == id }?.title ?? String(id.prefix(8))
    }

    /// The open commission with work id among the repos followed, to open from a Delivery or Quality row.
    public func destination(ofWork id: String) -> Destination? {
        home.items.first { $0.kind == .commission && $0.recordID == id }.map(Destination.init)
    }

    // MARK: Asking

    /// Asks the chosen Mac for whatever the tab needs that isn't kept fresh or already on its way, at most inFlight at
    /// once, Explore's question too.
    public func load() async {
        await fetch(tab.asks.map(key), force: false)
        if tab == .explore { await loadExplore() }
    }

    /// Asks the chosen Mac for everything the tab shows again, Explore's question too.
    public func refresh() async {
        await fetch(tab.asks.map(key), force: true)
        if tab == .explore { await loadExplore(force: true) }
    }

    /// Asks Explore's question as it stands, once the schema is known.
    public func loadExplore(force: Bool = false) async {
        guard let ask = exploreAsk else { return }
        let key = key(ask)
        await fetch([key], force: force)
        if facets.isEmpty, let answer = entries[key]?.json { facets = ExploreAnswer(raw: answer).facets }
    }

    /// Explore starts over on another dataset, whose filters are its own.
    public func chooseDataset(_ dataset: String) {
        guard dataset != explore.query.dataset else { return }
        explore.setDataset(dataset, in: schema)
        facets = [:]
    }

    /// The tab's asks, Explore's question included once the schema is known.
    private var asks: [AnalyticsAsk] { tab.asks + (tab == .explore ? [exploreAsk].compactMap { $0 } : []) }

    private func json(_ ask: AnalyticsAsk) -> JSON? { entries[key(ask)]?.json }

    private func fetch(_ keys: [Key], force: Bool) async {
        keys.filter { entries[$0] != nil }.forEach(use)
        let due = keys.filter { force || (!isFresh($0) && asking[$0] == nil) }
        await withTaskGroup(of: Void.self) { group in
            var next = due.makeIterator()
            for _ in 0..<Self.inFlight {
                guard let key = next.next() else { break }
                group.addTask { await self.refresh(key) }
            }
            while await group.next() != nil {
                if let key = next.next() { group.addTask { await self.refresh(key) } }
            }
        }
    }

    /// Asks the Mac for one answer and keeps it, or says why it didn't come.
    private func refresh(_ key: Key) async {
        guard let machine = home.machines.first(where: { $0.machineID == key.machineID }) else { return }
        guard let repo = machine.repos.first else {
            keep(.failed("This Mac syncs no repos, so it can't be asked."), for: key)
            return
        }
        asking[key, default: 0] += 1
        defer { asking[key] = asking[key].flatMap { $0 > 1 ? $0 - 1 : nil } }
        do {
            let reply = try await ask(key.ask.action(key.period, page: key.page), of: machine.machineID, in: repo)
            store(try Self.figures(reply), at: reply.updatedAt ?? now(), for: key)
            problems[key] = nil
        } catch is CancellationError {
            return
        } catch let problem as Problem {
            keep(problem, for: key)
        } catch {
            keep(.failed(CloudLink.text(error)), for: key)
        }
    }

    /// Notes why key's ask failed, keeping problems only for the tab on screen and for answers still kept, so they
    /// can't pile up.
    private func keep(_ problem: Problem, for key: Key) {
        let shown = Set(asks.map(self.key))
        problems = problems.filter { shown.contains($0.key) || entries[$0.key] != nil }
        problems[key] = problem
    }

    /// Sends action to the Mac and looks for its reply until it comes, the command ends without one, or the Mac takes too
    /// long.
    private func ask(_ action: CloudAction, of machineID: String, in repo: CloudRepo) async throws -> CloudReply {
        let link = home.link
        var command = try await link.call { try await $0.send(action, to: machineID, in: repo, idemKey: UUID().uuidString) }
        for look in 0...pollLimit {
            // Seen before the look, since the Mac writes its reply before it ends the command.
            let ended = command.status != .pending
            if let reply = try await link.call({ try await $0.reply(command.id) }) { return reply }
            if ended { throw Problem.ended(command) }
            guard look < pollLimit else { break }
            try await wait(pollEvery)
            let id = command.id
            command = try await link.call { try await $0.command(id, in: repo) }
        }
        throw Problem.noAnswer
    }

    private static func figures(_ reply: CloudReply) throws -> JSON {
        guard reply.status == .ok else {
            throw Problem.failed(reply.error.isEmpty ? "The Mac couldn't work these figures out." : "The Mac couldn't work these figures out: \(reply.error)")
        }
        guard let json = reply.body.any as? JSON else { throw Problem.failed("The Mac sent figures this app can't read.") }
        return json
    }

    // MARK: The answers kept

    /// One answer: which Mac, what, and for which period and page (none for the schema and the questions list). An ask of
    /// the period before is the same answer as that period's own.
    struct Key: Hashable, Sendable {
        let machineID: String
        let ask: AnalyticsAsk
        let period: AnalyticsPeriod
        let page: Int

        /// Whether the answer can still change: the current period and the questions list. Past periods and the schema
        /// can't.
        var isLive: Bool { ask.view == .questions || (ask.view.followsPeriod && page == 0) }
    }

    private struct Entry {
        let json: JSON
        let fetchedAt: Date
    }

    private func key(_ ask: AnalyticsAsk) -> Key {
        guard ask.view.followsPeriod else { return Key(machineID: machineID, ask: ask, period: .standard, page: 0) }
        let own = ask.explore.map { AnalyticsAsk.question($0) } ?? .report(ask.view)
        return Key(machineID: machineID, ask: own, period: period, page: page + (ask.previous ? 1 : 0))
    }

    private func isFresh(_ key: Key) -> Bool {
        guard let entry = entries[key] else { return false }
        return !key.isLive || now().timeIntervalSince(entry.fetchedAt) < Self.freshFor
    }

    private func store(_ json: JSON, at date: Date, for key: Key) {
        entries[key] = Entry(json: json, fetchedAt: date)
        use(key)
        guard entries.count > Self.capacity, let oldest = lastUse.min(by: { $0.value < $1.value })?.key else { return }
        entries[oldest] = nil
        problems[oldest] = nil
        lastUse[oldest] = nil
    }

    private func use(_ key: Key) {
        uses += 1
        lastUse[key] = uses
    }

    /// "just now", "3 min ago", "2.5 hrs ago".
    static func ago(_ seconds: TimeInterval) -> String {
        seconds < 60 ? "just now" : "\(BusinessFormat.duration(seconds)) ago"
    }

    /// Why an ask failed.
    enum Problem: Error, Equatable {
        /// The Mac didn't answer in time: it may be asleep or offline.
        case noAnswer
        case failed(String)

        static func ended(_ command: CloudCommand) -> Problem {
            switch command.status {
            case .rejected: return .failed(command.message.isEmpty ? "Turned down" : "Turned down: \(command.message)")
            case .failed: return .failed(command.message.isEmpty ? "Didn't work" : "Didn't work: \(command.message)")
            case .done, .pending: return .failed("The Mac sent no figures. Try again.")
            }
        }

        var text: String {
            switch self {
            case .noAnswer: return "Your Mac didn't answer. Pull down to try again when it is online."
            case .failed(let text): return text
            }
        }
    }
}
