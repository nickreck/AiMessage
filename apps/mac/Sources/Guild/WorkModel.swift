import AgentKit
import OSLog
import SwiftUI

// MARK: - Sidebar rows

/// One row of the sidebar: a work item, or a session. A session that belongs to an open work item is
/// listed under it (depth 1) and nowhere else.
struct SidebarEntry: Identifiable {
    enum Row {
        case work(WorkItem)
        case session(Session)
    }

    let id: String
    let row: Row
    let depth: Int

    static func build(sessions: [Session], works: [WorkItem], query: String) -> [SidebarEntry] {
        let q = query.trimmingCharacters(in: .whitespaces).lowercased()
        let open = Set(works.map(\.id))
        var top: [Session] = []
        var kids: [String: [Session]] = [:]
        for s in sessions {
            if !s.workID.isEmpty, open.contains(s.workID) { kids[s.workID, default: []].append(s) } else { top.append(s) }
        }
        // The manager first, then the worker, then sessions started from the plan.
        for (id, list) in kids { kids[id] = WorkOrder.sortedChildren(list, role: \.role) }
        let matches: (Session) -> Bool = { q.isEmpty || $0.searchText.contains(q) }
        let shownWorks = works.filter { w in
            q.isEmpty || w.searchText.contains(q) || (kids[w.id] ?? []).contains(where: matches)
        }
        let shownTop = top.filter(matches)

        var keys = shownTop.map {
            SidebarKey(id: $0.id, pinned: $0.pinned, rank: SessionOrder.rank($0.status), recency: $0.lastPromptAt)
        }
        keys += shownWorks.map {
            SidebarKey(id: SidebarID.work($0.id), pinned: false, rank: WorkOrder.rank($0), recency: SessionOrder.date($0.updatedAt))
        }
        let byID = Dictionary(uniqueKeysWithValues: shownTop.map { ($0.id, $0) })
        let workByID = Dictionary(uniqueKeysWithValues: shownWorks.map { (SidebarID.work($0.id), $0) })

        var out: [SidebarEntry] = []
        for id in WorkOrder.order(keys) {
            if let w = workByID[id] {
                out.append(SidebarEntry(id: id, row: .work(w), depth: 0))
                let all = kids[w.id] ?? []
                let shown = q.isEmpty || w.searchText.contains(q) ? all : all.filter(matches)
                out += shown.map { SidebarEntry(id: $0.id, row: .session($0), depth: 1) }
            } else if let s = byID[id] {
                out.append(SidebarEntry(id: id, row: .session(s), depth: 0))
            }
        }
        return out
    }
}

// MARK: - One work item

/// A work item as the app holds it: its detail, its ledger (merged by cursor), and its plan versions.
/// One per item for the life of the app, so changes keep arriving while the page is off screen.
/// A refresh fetches the detail and the new ledger entries, then only what the page on show reads
/// (`WorkRefresh`), and publishes only what changed.
@MainActor
final class WorkController: ObservableObject {
    @Published private(set) var detail: WorkDetail? { didSet { summarize() } }
    @Published private(set) var feed = WorkFeed() { didSet { summarize() } }
    @Published private(set) var plans: [WorkPlan] = []
    @Published private(set) var loadError: String?
    @Published private(set) var loaded = false
    /// What the builders and reviewers asked the planner (empty until fetched, or from an older daemon).
    @Published private(set) var questions = QuestionList()
    /// The commission's pull request as the daemon last read it; nil until one exists and has been fetched.
    @Published private(set) var pullRequest: PullRequestPage?
    /// Why the owner's own refresh of the pull request failed.
    @Published private(set) var pullRequestError = ""
    @Published private(set) var refreshingPullRequest = false
    /// The bugs filed in the commission.
    @Published private(set) var bugs = BugList()
    /// Why the bugs could not be read; empty when they could.
    @Published private(set) var bugsError = ""
    /// The owner's conversation with the planner.
    @Published private(set) var chat = PlannerChat()
    /// Stalled and violation notices up to this entry id have been dismissed.
    @Published var dismissedNotice: Int64 = 0
    /// The page of the commission page on show. It may name a page that has since gone; use `shownPage`.
    /// Choosing another page fetches what that page reads.
    @Published var page = SnapshotFixture.page {
        didSet { if page != oldValue { receive() } }
    }
    /// Whether the page shows the chat drawer, as WorkView tells it, so a refresh fetches the chat only then.
    var chatOpen = false
    /// The header's and the spend card's summary of the detail and the ledger, made again only when either changes.
    private(set) var summary: RequestSummary?

    private static let log = Logger(subsystem: "com.nickreck.guild", category: "work-pull-request")

    let workID: String
    private let client: DaemonClient
    private var refreshing = false
    private var again = false
    private var plansKey = ""

    init(workID: String, client: DaemonClient) {
        self.workID = workID
        self.client = client
    }

    /// The pages the commission has now, in strip order.
    var pages: [WorkPage] {
        guard let detail else { return [.overview, .master] }
        let hasWorker = !detail.work.workerSession.isEmpty || detail.sessions.contains { $0.role == "worker" }
        return WorkPages.list(board: detail.board, hasWorker: hasWorker, hasPullRequest: hasPullRequest)
    }

    private var hasPullRequest: Bool { !(detail?.deliverables.isEmpty ?? true) }

    /// `page`, or the overview when that page is gone.
    var shownPage: WorkPage { WorkPages.resolve(page, in: pages) }

    func stepPage(_ delta: Int) { page = WorkPages.step(from: shownPage, by: delta, in: pages) }

    /// An `work` event: the item or its ledger changed. Events can be missed, so a fetch never relies on them.
    func receive() { Task { await refresh() } }

    /// A `bugs` event: a bug of this commission changed. Only the bugs page shows them; opening it fetches them.
    func receiveBugs() {
        guard shownPage == .bugs else { return }
        Task { await refreshBugs() }
    }

    /// Fetches the item and the ledger after the cursor. Calls that overlap run once more afterwards
    /// instead of in parallel, so nothing is skipped and nothing is fetched twice at once.
    func refresh() async {
        if refreshing { again = true; return }
        refreshing = true
        defer { refreshing = false }
        repeat {
            again = false
            await fetch()
        } while again
    }

    private func fetch() async {
        do {
            let obj = try await client.json("GET", "/v1/work/\(workID)") as? JSON ?? [:]
            if let d = WorkDetail(obj), d != detail { detail = d }
            setLoadError(detail == nil ? "The daemon sent no work item" : nil)
            try await fetchEntries()
            let wanted = WorkRefresh.resources(page: shownPage, chatOpen: chatOpen, hasPullRequest: hasPullRequest)
            await withTaskGroup(of: Void.self) { group in
                for resource in wanted { group.addTask { await self.fetch(resource) } }
            }
        } catch {
            setLoadError(errorText(error))
        }
        if !loaded { loaded = true }
    }

    /// The ledger comes in pages; follow the cursor until a page comes back short. The feed is assigned once, and only when it changed.
    private func fetchEntries() async throws {
        var next = feed
        var changed = false
        for _ in 0..<20 {
            let before = next.last
            let page = try await client.json("GET", next.path(work: workID)) as? JSON ?? [:]
            if next.merge(page: page) { changed = true }
            if page.list("entries").count < 200 || next.last == before { break }
        }
        if changed { feed = next }
    }

    private func fetch(_ resource: WorkResource) async {
        switch resource {
        case .plans: await refreshPlans()
        case .questions: await refreshQuestions()
        case .bugs: await refreshBugs()
        case .pullRequest: await refreshPullRequest()
        case .chat: await refreshChat()
        }
    }

    private func setLoadError(_ text: String?) {
        if text != loadError { loadError = text }
    }

    private func summarize() {
        summary = detail.map { RequestSummaries.make(work: $0.work, detail: $0, entries: feed.entries) }
    }

    /// Reads the pull request. The daemon answers from its own poll; `force` asks it to read GitHub now. A failed
    /// read keeps what is shown.
    func refreshPullRequest(force: Bool = false) async {
        if force {
            refreshingPullRequest = true
            pullRequestError = ""
        }
        defer { if force { refreshingPullRequest = false } }
        do {
            let obj = try await client.json("GET", "/v1/work/\(workID)/pr" + (force ? "?refresh=1" : "")) as? JSON ?? [:]
            show(pullRequest: obj)
        } catch {
            if force { pullRequestError = errorText(error) } else { Self.log.debug("reading the pull request of \(self.workID, privacy: .public): \(error.localizedDescription, privacy: .public)") }
        }
    }

    /// Shows the pull request an action answered with.
    func show(pullRequest obj: JSON) {
        if let next = PullRequestPage(obj) { pullRequest = next }
    }

    /// Reads the commission's bugs. A failed read keeps what is shown and says why. Called on a refresh while the bugs page
    /// is on show and on a `bugs` event then (triage finishing, a fix merging).
    func refreshBugs() async {
        do {
            let next = BugList(try await client.json("GET", BugRequests.list(work: workID)) as? JSON ?? [:])
            if next != bugs { bugs = next }
            if !bugsError.isEmpty { bugsError = "" }
        } catch {
            bugsError = "Couldn't read the bugs: " + errorText(error)
        }
    }

    /// What the builders and reviewers asked the planner. A failed read keeps what is shown.
    private func refreshQuestions() async {
        guard let obj = try? await client.json("GET", "/v1/work/\(workID)/questions") as? JSON else { return }
        let list = QuestionList(obj)
        if list != questions { questions = list }
    }

    /// The conversation with the planner. A daemon without the chat API leaves it empty.
    func refreshChat() async {
        guard let obj = try? await client.json("GET", "/v1/work/\(workID)/chat") as? JSON else { return }
        let next = PlannerChat(obj)
        if next != chat || next.unread != chat.unread { chat = next }
    }

    /// Marks everything up to the newest line read, here at once (the chat and the header's badge) and then on the
    /// daemon, and reads the detail again so its count agrees.
    func markChatRead() async {
        let newest = chat.newestID
        guard newest > 0, chat.unread > 0 || chat.lastRead < newest else { return }
        chat = chat.markedRead()
        if let read = detail?.chatRead(), read != detail { detail = read }
        if let obj = try? await client.json("POST", "/v1/work/\(workID)/chat/read", ["up_to": newest] as JSON) as? JSON {
            let next = PlannerChat(obj)
            if !next.items.isEmpty { chat = next }
        }
        receive()
    }

    /// Plan versions are refetched when the current, proposed or approved version changes.
    private func refreshPlans() async {
        guard let d = detail else { return }
        let key = "\(d.plan?.version ?? 0)/\(d.proposed?.version ?? 0)/\(d.work.approvedVersion)/\(d.work.planVersion)"
        guard key != plansKey else { return }
        if let obj = try? await client.json("GET", "/v1/work/\(workID)/plans") as? JSON {
            plans = obj.list("plans").compactMap(WorkPlan.init).sorted { $0.version < $1.version }
            plansKey = key
        }
    }

    /// An action answered with the new detail: show it at once, then catch up on the ledger.
    func apply(_ d: WorkDetail) {
        if d != detail { detail = d }
        setLoadError(nil)
        if !loaded { loaded = true }
        receive()
    }

    /// Fills the controller from fixed data, for the preview-only snapshot page (SnapshotFixture).
    func seed(detail d: JSON, entries: [JSON], questions q: JSON, chat c: JSON = [:], pullRequest pr: JSON? = nil, bugs b: JSON = [:]) {
        detail = WorkDetail(d)
        pullRequest = pr.flatMap(PullRequestPage.init)
        chat = PlannerChat(c)
        bugs = BugList(b)
        feed.merge(page: ["entries": entries, "last": Int64(entries.count)])
        questions = QuestionList(q)
        loadError = nil
        loaded = true
    }

    func plan(version: Int) -> WorkPlan? { plans.first { $0.version == version } ?? detail?.plan.flatMap { $0.version == version ? $0 : nil } }
}

// MARK: - Model

enum WorkCreateOutcome {
    case created(String)
    case budgetWarning(String)
    case failed(String)
}

extension AppModel {
    func reloadWorks() async {
        // Every request, delivered and cancelled ones too: the sidebar and Home list what was delivered.
        guard let obj = try? await client.json("GET", "/v1/work?all=1") as? JSON else { return }
        var next = obj.list("work").compactMap(WorkItem.init)
        if let fixed = SnapshotFixture.shellWorks { next = fixed }
        if next != works { works = next }
        if let id = SidebarID.workID(selectedID), !next.contains(where: { $0.id == id }) { selectedID = nil }
        if let id = open?.workID, !next.contains(where: { $0.id == id }) { open = nil }
        updateBadge()
        reclassifyAlerts()
    }

    func loadWorkPolicy() async {
        guard policySet.presets.isEmpty, let obj = try? await client.json("GET", "/v1/work/policy") as? JSON else { return }
        let set = WorkPolicySet(obj)
        if !set.presets.isEmpty { policySet = set }
    }

    func openWork(_ id: String) {
        // A job's page shows in either view: the work bar lists jobs and tasks in both.
        selectedID = SidebarID.work(id)
        open = .work(id)
    }

    func workItem(_ id: String) -> WorkItem? { works.first { $0.id == id } }

    /// The work item a session belongs to, when that item is open.
    func work(of session: Session) -> WorkItem? { session.workID.isEmpty ? nil : workItem(session.workID) }

    // MARK: Create

    /// Creates a work item and opens its page. A budget warning comes back so the sheet can confirm it.
    func createWork(repo: String, objective: String, title: String = "", base: String = "", branch: String = "",
                    autonomy: Int, managerModel: String = "", managerEffort: String = "",
                    attachments: [DraftAttachment] = [], costCapUSD: Double? = nil, confirmBudget: Bool = false,
                    reviewRounds: Int = 0, consultLimit: Int = 0, dials: WorkDials? = nil) async -> WorkCreateOutcome {
        let body = WorkCreateBody.make(
            repo: repo, objective: objective, title: title, base: base, branch: branch, autonomy: autonomy,
            managerModel: managerModel, managerEffort: managerEffort,
            attachments: Self.createAttachments(attachments), costCapUSD: costCapUSD, confirmBudget: confirmBudget,
            reviewRounds: reviewRounds, consultLimit: consultLimit, dials: dials)
        do {
            let obj = try await postJSON("/v1/work", body)
            guard let detail = WorkDetail(obj) else { throw DaemonError.connect("the daemon did not return the work item") }
            let id = detail.work.id
            workController(for: id).apply(detail)
            await reloadWorks()
            await reloadSessions()
            openWork(id)
            return .created(id)
        } catch {
            let payload = (error as? DaemonError)?.payload ?? [:]
            if (error as? DaemonError)?.status == 409, !payload.str("budget_warning").isEmpty, !confirmBudget {
                return .budgetWarning(payload.str("budget_warning"))
            }
            let msg = errorText(error)
            toast = msg
            return .failed(msg)
        }
    }

    // MARK: Actions on one item

    /// Runs one action and shows what it answers. Errors toast; a closed item answers 409.
    @discardableResult
    private func workAction(_ id: String, _ call: () async throws -> JSON) async -> Bool {
        do {
            let obj = try await call()
            if let d = WorkDetail(obj) { workController(for: id).apply(d) } else { workController(for: id).receive() }
            await reloadWorks()
            return true
        } catch {
            showError(error)
            workController(for: id).receive()
            return false
        }
    }

    /// Answers an open question: option or typed answers keyed by question text, or leaves it to the manager.
    @discardableResult
    func answerWork(_ id: String, entry: Int64, answers: [String: String] = [:], text: String = "", youDecide: Bool = false) async -> Bool {
        var body: JSON = ["entry": entry]
        if youDecide { body["you_decide"] = true } else if !answers.isEmpty { body["answers"] = answers } else { body["text"] = text }
        return await workAction(id) { try await self.postJSON("/v1/work/\(id)/answer", body) }
    }

    @discardableResult
    func messageManager(_ id: String, text: String) async -> Bool {
        await workAction(id) { try await self.postJSON("/v1/work/\(id)/message", ["text": text]) }
    }

    @discardableResult
    func setAutonomy(_ id: String, level: Int, dials: WorkDials? = nil) async -> Bool {
        // Without dials the job goes back to the preset; with them, the fine-tuned values apply.
        var body: JSON = ["level": level]
        if let dials { body["dials"] = dials.json }
        return await workAction(id) { try await self.postJSON("/v1/work/\(id)/autonomy", body) }
    }

    @discardableResult
    func approvePlan(_ id: String, version: Int, raiseTo: Double? = nil) async -> Bool {
        var body: JSON = ["version": version]
        if let raiseTo { body["raise_to"] = raiseTo }
        return await workAction(id) { try await self.postJSON("/v1/work/\(id)/approve", body) }
    }

    /// Sets this item's own cost cap in dollars; 0 removes it, so the setting applies again.
    @discardableResult
    func setWorkCap(_ id: String, usd: Double) async -> Bool {
        await workAction(id) { try await self.postJSON("/v1/work/\(id)/cap", ["usd": usd]) }
    }

    @discardableResult
    func rejectPlan(_ id: String, version: Int, reason: String) async -> Bool {
        await workAction(id) { try await self.postJSON("/v1/work/\(id)/reject", ["version": version, "reason": reason]) }
    }

    /// Answers the master's request to start an errand: approving starts it, declining tells the master why.
    @discardableResult
    func decideErrand(_ id: String, entry: Int64, approve: Bool, reason: String = "") async -> Bool {
        var body: JSON = ["approve": approve]
        if !reason.isEmpty { body["reason"] = reason }
        return await workAction(id) { try await self.postJSON("/v1/work/\(id)/errand-requests/\(entry)", body) }
    }

    @discardableResult
    func pauseWork(_ id: String) async -> Bool {
        await workAction(id) { try await self.postJSON("/v1/work/\(id)/pause") }
    }

    @discardableResult
    func resumeWork(_ id: String) async -> Bool {
        await workAction(id) { try await self.postJSON("/v1/work/\(id)/resume") }
    }

    /// Relaunches the manager or the worker on a fresh conversation built from the plan and the ledger.
    @discardableResult
    func restartWork(_ id: String, role: String) async -> Bool {
        let ok = await workAction(id) { try await self.postJSON("/v1/work/\(id)/restart", ["role": role]) }
        await reloadSessions()
        return ok
    }

    @discardableResult
    func cancelWork(_ id: String) async -> Bool {
        await workAction(id) { try await self.postJSON("/v1/work/\(id)/cancel") }
    }

    @discardableResult
    func closeWork(_ id: String) async -> Bool {
        let ok = await workAction(id) { try await self.postJSON("/v1/work/\(id)/close") }
        await reloadSessions()
        return ok
    }

    // MARK: Pieces

    /// Chooses the model and effort of a piece. The daemon records it as the owner's choice.
    @discardableResult
    func routePiece(_ id: String, piece: String, model: String, effort: String) async -> Bool {
        var body: JSON = ["model": model]
        if !effort.isEmpty { body["effort"] = effort }
        return await workAction(id) { try await self.postJSON("/v1/work/\(id)/pieces/\(piece)/route", body) }
    }

    /// Runs a failed or blocked piece again.
    @discardableResult
    func retryPiece(_ id: String, piece: String) async -> Bool {
        await workAction(id) { try await self.postJSON("/v1/work/\(id)/pieces/\(piece)/retry") }
    }

    /// Drops a piece; the pieces that depend on it go ahead without it. The caller has confirmed with the owner.
    @discardableResult
    func skipPiece(_ id: String, piece: String) async -> Bool {
        await workAction(id) { try await self.postJSON("/v1/work/\(id)/pieces/\(piece)/skip", ["confirm": true]) }
    }

    /// Tries again to push the work and open its pull request.
    @discardableResult
    func retryPullRequest(_ id: String) async -> Bool {
        await workAction(id) { try await self.postJSON("/v1/work/\(id)/pr/retry") }
    }

    // MARK: Pull request

    /// Runs one pull request action. The daemon answers with the pull request as it is now, so show it at once.
    private func pullRequestAction(_ id: String, _ call: () async throws -> JSON) async -> Bool {
        let controller = workController(for: id)
        do {
            controller.show(pullRequest: try await call())
            controller.receive()
            await reloadWorks()
            return true
        } catch {
            showError(error)
            controller.receive()
            return false
        }
    }

    /// Marks the draft pull request ready for review on GitHub.
    @discardableResult
    func markPullRequestReady(_ id: String) async -> Bool {
        await pullRequestAction(id) { try await self.postJSON("/v1/work/\(id)/pr/ready") }
    }

    /// Asks for the pull request to be merged; the daemon merges it once GitHub allows.
    @discardableResult
    func mergePullRequest(_ id: String) async -> Bool {
        await pullRequestAction(id) { try await self.postJSON("/v1/work/\(id)/pr/merge") }
    }

    /// Withdraws a merge that was waiting.
    @discardableResult
    func cancelPullRequestMerge(_ id: String) async -> Bool {
        await pullRequestAction(id) { try await self.postJSON("/v1/work/\(id)/pr/merge/cancel") }
    }

    /// Menu commands for a work row. Close and cancel act on the item as a whole, so the app asks first.
    func pauseOrResume(_ w: WorkItem) {
        Task { if w.paused { await resumeWork(w.id) } else { await pauseWork(w.id) } }
    }
}
