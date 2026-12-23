import AgentKit
import Foundation
import Observation

/// An open question of a commission: one ledger entry, which may ask several things.
public struct OpenQuestion: Identifiable, Equatable, Sendable {
    /// The ledger entry a work.answer names.
    public let entry: Int64
    public let parts: [CloudQuestion]

    public var id: Int64 { entry }
    public var context: String { parts.first?.context ?? "" }
    /// One question with no options to pick: it takes an answer in the person's own words.
    public var isFreeText: Bool { parts.count == 1 && parts[0].options.isEmpty }
}

extension CloudBug {
    private var status: BugStatus? { BugStatus(rawValue: state) }

    /// The words for where it stands.
    public var stateWords: String { status?.label ?? state.replacingOccurrences(of: "_", with: " ").capitalized }
    /// A fix can start only while it is open.
    public var canStart: Bool { status == .open }
    /// A fixed, set-aside or deploy-waiting bug can be opened again.
    public var canReopen: Bool { [.fixed, .wontFix, .duplicate, .awaitingDeploy].contains(status) }
    /// The owner's word that the fix is out, for a bug waiting for its deploy.
    public var canMarkDeployed: Bool { status == .awaitingDeploy }
    /// The kind of fix triage suggests, else an errand.
    public var suggestedFix: CloudWorkKind { fixKindSuggested ?? .errand }
}

extension CloudWork {
    /// Closed and cancelled commissions accept no changes.
    public var isClosed: Bool { status == "closed" || phase == WorkPhase.cancelled.rawValue }

    /// The open questions, one per ledger entry, in the order they were asked.
    public var openQuestions: [OpenQuestion] {
        var order: [Int64] = [], parts: [Int64: [CloudQuestion]] = [:]
        for question in questions {
            if parts[question.entry] == nil { order.append(question.entry) }
            parts[question.entry, default: []].append(question)
        }
        return order.map { OpenQuestion(entry: $0, parts: parts[$0] ?? []) }
    }

    /// The plan waiting for approval; nil when none is. A budget held for approval is not a plan.
    public var planWaiting: CloudPlan? {
        if planWaitingVersion > 0 { return plan }
        return phase == WorkPhase.awaitingApproval.rawValue && budgetWaiting == nil ? plan : nil
    }
}

/// The parts of a commission's page, in the order the Mac's overview shows them.
public enum CommissionSection: CaseIterable, Sendable {
    case sent, decisions, overlaps, builderWaiting, asked, progress, pieces, pullRequest, agents, spend, summary, bugs, involvement,
         message, activity, details
}

/// One row of the activity feed: the Mac's plain sentence for a ledger entry.
public struct ActivityLine: Identifiable, Equatable, Sendable {
    public let id: Int64
    public let row: WorkFeedView.Row
    public let at: Date?
}

/// A commission's page, as the Mac that runs it last sent it: its status, its plan, its ledger,
/// and what waits on the person, which they answer, approve or send back from here. Every
/// action is a command to that Mac; the page shows whether it has taken it.
@MainActor
@Observable
public final class CommissionModel {
    public let repo: CloudRepo
    public let id: String
    public private(set) var error: String?
    /// True while a command is on its way to the cloud.
    public private(set) var acting = false
    /// How much technical detail the page shows: models, file names and Details are for engineers.
    public var audience: UserAudience
    /// The activity kinds shown.
    public var filters = WorkFeedFilter.all { didSet { activityLimit = Self.activityPage } }
    /// Whether decisions the master made alone show in the activity.
    public var showQuiet = false { didSet { activityLimit = Self.activityPage } }
    /// The level asked for and the commission's level when it was asked.
    private var request: (level: Int, baseline: Int)?
    /// How many activity rows are shown.
    private var activityLimit = CommissionModel.activityPage
    /// The dial changes made from here, oldest first, each with the commission's dials when it was asked and the command
    /// that carries it (empty while it is on its way).
    @ObservationIgnored private var dialRequests: [DialRequest] = []

    /// A change of dials: what was asked for, the commission's dials when it was asked, and its command (empty while it is
    /// on its way).
    private struct DialRequest {
        let id = UUID()
        let dials: WorkDials
        let baseline: WorkDials
        var command = ""
    }

    private static let activityPage = 40

    /// The Mac's own choices, for the model that mends; asked of the Mac that runs this commission, when it is one of
    /// the person's own.
    public let options: MachineOptionsModel
    /// Another of the person's own Macs, asked for its policy when the commission's Mac can't be: a teammate's Mac is not
    /// theirs to ask.
    @ObservationIgnored private let policyFallback: MachineOptionsModel

    @ObservationIgnored private let home: HomeModel

    public init(repo: CloudRepo, id: String, home: HomeModel, audience: UserAudience = .engineer) {
        self.repo = repo
        self.id = id
        self.home = home
        self.audience = audience
        options = MachineOptionsModel(home: home)
        policyFallback = MachineOptionsModel(home: home)
    }

    /// Asks the Mac that runs this commission for its models; with none to ask, or none that answers, the Mac's default
    /// model is the only choice.
    public func loadOptions() async {
        let mac = item.flatMap { item in home.machines.first { $0.machineID == item.record.machineID } }
        await options.load(mac: mac, repo: repo)
        if options.options?.policy == nil {
            await policyFallback.load(mac: home.machines.first { $0.repos.contains(repo) }, repo: repo)
        }
    }

    public var item: RepoMirror.Item<CloudWork>? { home.mirrors[repo]?.work(id) }
    public var work: CloudWork? { item?.body }
    /// Closed and cancelled commissions accept no changes.
    public var isReadOnly: Bool { work?.isClosed ?? true }

    /// The questions waiting on the person, oldest first.
    public var questions: [OpenQuestion] {
        guard let work, !isReadOnly else { return [] }
        return work.openQuestions
    }

    /// The plan waiting for approval; nil when none is.
    public var planWaiting: CloudPlan? {
        guard let work, !isReadOnly else { return nil }
        return work.planWaiting
    }

    /// The ledger, newest first.
    public var activity: [CloudWorkEntry] { (work?.entries ?? []).reversed() }

    /// The budget approval waiting; nil when none is.
    public var budgetWaiting: CloudBudgetWaiting? {
        isReadOnly ? nil : work?.budgetWaiting
    }

    /// What the held budget means, in plain words.
    public var budgetWords: String? {
        switch budgetWaiting?.kind {
        case .start: return "Starting would go over the budget"
        case .cap: return "The budget is used up"
        case nil: return nil
        }
    }

    // MARK: What the page shows

    public var isEngineer: Bool { audience != .domainExpert }

    /// The sections with something to show, in the Mac's order.
    public var sections: [CommissionSection] {
        CommissionSection.allCases.filter(shows)
    }

    private func shows(_ section: CommissionSection) -> Bool {
        guard let work else { return false }
        switch section {
        case .sent: return lastCommand != nil
        case .decisions: return planWaiting != nil || !questions.isEmpty || budgetWaiting != nil
        case .overlaps: return !work.overlaps.isEmpty
        case .builderWaiting: return !work.consults.isEmpty
        case .asked: return !work.objective.isEmpty
        case .progress: return true
        case .pieces: return !work.pieces.isEmpty
        case .pullRequest: return work.pullRequest != nil || canRetryPullRequest
        case .agents: return !work.agents.isEmpty
        case .spend: return true
        case .summary: return work.finalReport != nil
        case .involvement, .message: return !isReadOnly
        case .activity: return true
        case .details: return !detailLines.isEmpty
        case .bugs: return !work.bugs.isEmpty || !isReadOnly
        }
    }

    // MARK: Bugs and the pull request

    private var phase: String { work?.phase ?? "" }
    private var pullRequestOpen: Bool { work?.pullRequest.map { $0.state.lowercased() == "open" || $0.state.isEmpty } ?? false }

    /// The draft can be marked ready while the commission waits on the owner; a Mac too old to say whether it is a
    /// draft leaves it to the phase.
    public var canMarkReady: Bool {
        pullRequestOpen && !isReadOnly && work?.pullRequest?.draft != false
            && [WorkPhase.prOpen, .draftReady].map(\.rawValue).contains(phase)
    }

    /// What to ask before marking it ready when its checks are not green; nil when there is nothing to warn about.
    public var readyWarning: String? {
        switch work?.pullRequest?.checks {
        case "failing": return "Its checks are failing. Mark it ready for review anyway?"
        case "pending": return "Its checks are still running. Mark it ready for review anyway?"
        default: return nil
        }
    }

    /// A merge waits on GitHub, as the Mac says, whichever device asked for it. From a Mac too old to say, a merge
    /// asked for from this phone as its latest command, not rejected and not cancelled from here.
    public var mergeWaiting: Bool {
        if let waiting = work?.pullRequest?.mergeWaiting { return waiting }
        guard pullRequestOpen, phase == WorkPhase.inReview.rawValue, let last = lastCommand else { return false }
        return last.action == .workPRMerge && last.status != .rejected
    }

    /// Merge is offered once the pull request is in review and no merge is waiting.
    public var canMerge: Bool { pullRequestOpen && !isReadOnly && phase == WorkPhase.inReview.rawValue && !mergeWaiting }

    /// The pull request failed to open: the work is done and has none.
    public var canRetryPullRequest: Bool { !isReadOnly && phase == WorkPhase.done.rawValue && work?.pullRequest == nil }

    /// Why the pull request cannot be mended now, in the Mac's words and order; nil when it can, or when there is no
    /// pull request or the commission is closed.
    public var mendBlockedText: String? {
        guard let pr = work?.pullRequest, !isReadOnly else { return nil }
        if !pullRequestOpen { return "The pull request is no longer open." }
        if phase == WorkPhase.tweaking.rawValue { return "Changes are being made to this pull request." }
        if pr.mendRunning == true { return "A Mend run is already working on it." }
        return nil
    }

    /// Mend works on an open pull request that no tweak round and no other Mend run is working on.
    public var canMend: Bool { work?.pullRequest != nil && !isReadOnly && mendBlockedText == nil }

    /// A bug's state, then its severity for engineers or who it hits for domain experts.
    public func bugLine(_ bug: CloudBug) -> String {
        let detail = isEngineer ? bug.severity.capitalized : (bug.impact.isEmpty ? "" : "Hits \(bug.impact)")
        return [bug.stateWords, detail].filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// The steps of the commission's progress.
    public var stepper: WorkStepper? { work.map { WorkStepper(cloud: $0) } }
    public var isPaused: Bool { stepper?.paused ?? false }

    /// "2 of 4 pieces"; nil before there are pieces.
    public var piecesWords: String? {
        guard let work, work.piecesTotal > 0 else { return nil }
        return "\(work.piecesDone) of \(work.piecesTotal) \(work.piecesTotal == 1 ? "piece" : "pieces")"
    }

    /// Done pieces as a share of all, for the bar.
    public var progress: Double {
        guard let work, work.piecesTotal > 0 else { return 0 }
        return Double(work.piecesDone) / Double(work.piecesTotal)
    }

    /// "$1.20 of $5.00", or just the spend when there is no cap.
    public var spendWords: String {
        let spent = (work?.spendUSD ?? 0).formatted(.currency(code: "USD"))
        guard let cap = work?.capUSD, cap > 0 else { return spent }
        return "\(spent) of \(cap.formatted(.currency(code: "USD")))"
    }

    /// Spent as a share of the cap; nil when there is none.
    public var spendShare: Double? {
        guard let work, work.capUSD > 0 else { return nil }
        return min(1, work.spendUSD / work.capUSD)
    }

    /// The files two pieces of work both change; engineers only.
    public func overlapFiles(_ overlap: CloudOverlap) -> [String] { isEngineer ? overlap.files : [] }

    /// An agent's role and name, and its model for engineers.
    public func agentWords(_ agent: CloudAgent) -> String {
        let who = agent.name.isEmpty ? agent.role.capitalized : "\(agent.role.capitalized) \(agent.name)"
        return isEngineer && !agent.model.isEmpty ? "\(who), \(agent.model)" : who
    }

    /// A piece's model, for engineers; nil for everyone else.
    public func pieceModel(_ piece: CloudPiece) -> String? { isEngineer && !piece.model.isEmpty ? piece.model : nil }

    /// How the orchestrator has been treating the commission; engineers only.
    public var detailLines: [(label: String, value: String)] {
        guard isEngineer, let health = work?.health else { return [] }
        return health.lines()
    }

    /// A level asked for and not yet seen in the commission; nil once the commission's own level moved.
    public var requestedLevel: Int? {
        guard let request, work?.autonomy == request.baseline else { return nil }
        return request.level
    }

    /// The level to show for how involved the person wants to be.
    public var involvement: Int { requestedLevel ?? work?.autonomy ?? 0 }

    /// The newest activity rows, as many as asked for; the Mac's sentences and filters.
    public var activityLines: [ActivityLine] {
        let (ledger, shown) = feed
        return shown.prefix(activityLimit).map {
            ActivityLine(id: $0.id, row: WorkFeedView.row($0, entries: ledger), at: SessionOrder.date($0.at))
        }
    }

    /// The whole ledger, and the entries the filters leave, newest first.
    private var feed: (ledger: [WorkEntry], shown: [WorkEntry]) {
        let ledger = (work?.entries ?? []).compactMap(WorkEntry.init(cloud:))
        return (ledger, WorkFeedView.visible(ledger, filters: filters, showQuiet: showQuiet))
    }

    /// How many more rows "Show more" adds; 0 when all show.
    public var moreActivity: Int {
        let hidden = feed.shown.count - activityLimit
        return max(0, min(Self.activityPage, hidden))
    }

    public func showMoreActivity() { activityLimit += Self.activityPage }

    /// Who else is looking at the commission; this phone itself is left out.
    public var viewers: [CloudViewer] {
        CloudPresence.viewers(home.viewers[repo] ?? [], workID: id).filter { $0.machineID != home.deviceID }
    }

    /// The signed-in login, for the faces' words.
    public var me: String { home.me }

    /// The person typed here, so presence reads them as active.
    public func noteTyping() { home.noteTyping() }

    /// The newest command sent from here about this commission.
    public var lastCommand: SentCommand? { home.latest(for: id, in: repo) }

    private var name: String {
        guard let title = work?.title, !title.isEmpty else { return "the commission" }
        return title
    }

    // MARK: Acting

    /// Answers a question with what was picked or typed for each of its parts, keyed by the
    /// part's text. Every part needs an answer.
    @discardableResult
    public func answer(_ question: OpenQuestion, choices: [String: String]) async -> Bool {
        let answers = choices.mapValues { $0.trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.value.isEmpty }
        guard question.parts.allSatisfy({ answers[$0.text] != nil }) else { return false }
        return await act(.workAnswer(entry: question.entry, answers: answers), "Answer a question on \(name)")
    }

    /// Answers a question in the person's own words.
    @discardableResult
    public func answer(_ question: OpenQuestion, text: String) async -> Bool {
        let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty else { return false }
        return await act(.workAnswer(entry: question.entry, text: words), "Answer a question on \(name)")
    }

    /// Leaves the choice to the master.
    @discardableResult
    public func leaveToMaster(_ question: OpenQuestion) async -> Bool {
        await act(.workAnswer(entry: question.entry, youDecide: true), "Leave a question on \(name) to the master")
    }

    @discardableResult
    public func approve(_ plan: CloudPlan) async -> Bool {
        await act(.workApprove(version: plan.version), "Approve the plan of \(name)")
    }

    /// Sends the plan back with what should change, which the master reads. It needs a reason.
    @discardableResult
    public func reject(_ plan: CloudPlan, reason: String) async -> Bool {
        let words = reason.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty else { return false }
        return await act(.workReject(version: plan.version, reason: words), "Send back the plan of \(name)")
    }

    /// Sends the master a message.
    @discardableResult
    public func message(_ text: String) async -> Bool {
        let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty else { return false }
        return await act(.workMessage(text: words), "Message the master of \(name)")
    }

    @discardableResult
    public func approve(_ budget: CloudBudgetWaiting) async -> Bool {
        await act(.workApprove(version: budget.version), "Approve the budget of \(name)")
    }

    /// Sends the budget request back with what should change. It needs a reason.
    @discardableResult
    public func reject(_ budget: CloudBudgetWaiting, reason: String) async -> Bool {
        let words = reason.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty else { return false }
        return await act(.workReject(version: budget.version, reason: words), "Send back the budget of \(name)")
    }

    @discardableResult
    public func pause() async -> Bool { await controlling(.workPause, "Pause \(name)") }

    @discardableResult
    public func resume() async -> Bool { await controlling(.workResume, "Resume \(name)") }

    @discardableResult
    public func cancel() async -> Bool { await controlling(.workCancel, "Cancel \(name)") }

    @discardableResult
    public func close() async -> Bool { await controlling(.workClose, "Close \(name)") }

    /// Sets the budget from what was typed, read in `locale`; it must be an amount above zero.
    @discardableResult
    public func changeBudget(text: String, locale: Locale = .current) async -> Bool {
        let reader = NumberFormatter()
        reader.locale = locale
        reader.numberStyle = .decimal
        let amount = reader.number(from: text.trimmingCharacters(in: .whitespacesAndNewlines))?.doubleValue
        guard let usd = amount, usd > 0 else {
            error = "Enter an amount above zero."
            return false
        }
        return await controlling(.workCap(usd: usd), "Change the budget of \(name)")
    }

    /// Asks for a level of involvement from 1 to 9. The page shows it at once and goes back to the
    /// commission's own if the Mac's cloud refuses.
    @discardableResult
    public func setInvolvement(_ level: Int) async -> Bool {
        let level = WorkPolicySet.clamp(level)
        guard !isReadOnly else { return false }
        request = (level, work?.autonomy ?? 0)
        let sent = await act(.workAutonomy(level: level), "Change how involved you are in \(name)")
        if !sent { request = nil }
        return sent
    }

    @discardableResult
    public func markReady() async -> Bool { await controlling(.workPRReady, "Mark the pull request of \(name) ready") }

    @discardableResult
    public func mergePullRequest() async -> Bool { await controlling(.workPRMerge, "Merge the pull request of \(name)") }

    @discardableResult
    public func cancelMerge() async -> Bool { await controlling(.workPRMergeCancel, "Cancel the merge of \(name)") }

    @discardableResult
    public func retryPullRequest() async -> Bool { await controlling(.workPRRetry, "Open the pull request of \(name) again") }

    /// Asks the Mac to fix what the pull request fails on, or what reviewers said, with model; empty takes the Mac's
    /// default.
    @discardableResult
    public func mend(fix: MendFix, note: String, model: String = "") async -> Bool {
        let note = note.trimmingCharacters(in: .whitespacesAndNewlines)
        return await controlling(.workMend(fix: fix, note: note, model: model), "Mend the pull request of \(name)")
    }

    /// Reports a bug in the person's words; the Mac names and rates it.
    @discardableResult
    public func fileBug(_ text: String) async -> Bool {
        let words = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !words.isEmpty else { return false }
        return await controlling(.bugFile(description: words), "Report a bug in \(name)")
    }

    /// Starts a fix as an errand or a commission; a bug that is not open takes none.
    @discardableResult
    public func startFix(_ bug: CloudBug, as kind: CloudWorkKind) async -> Bool {
        guard bug.canStart else { return false }
        return await controlling(.bugStart(bugID: bug.id, as: kind), "Fix the bug \(bug.title)")
    }

    @discardableResult
    public func reopen(_ bug: CloudBug) async -> Bool {
        guard bug.canReopen else { return false }
        return await controlling(.bugReopen(bugID: bug.id), "Reopen the bug \(bug.title)")
    }

    @discardableResult
    public func markDeployed(_ bug: CloudBug) async -> Bool {
        guard bug.canMarkDeployed else { return false }
        return await controlling(.bugDeployed(bugID: bug.id), "Mark the bug \(bug.title) deployed")
    }

    // MARK: Pieces

    /// What a piece offers, as the Mac's pieces list shows it.
    public struct PieceControls: Equatable, Sendable {
        /// Another builder can be picked: the piece has not started, or is stuck, and the Mac listed models.
        public let canReroute: Bool
        /// A failed or blocked piece can be built again.
        public let canRetry: Bool
        /// A failed or blocked piece can be skipped, by the commission's owner only.
        public let canSkip: Bool
        /// A builder is working on the piece, and can be started again on a fresh conversation.
        public let canRestartBuilder: Bool
    }

    /// Whether the signed-in person owns the commission: the Mac that runs it is theirs.
    public var isOwner: Bool {
        guard let login = item?.record.login else { return false }
        return login.isEmpty || NavOwnerFilter.sameLogin(login, home.me)
    }

    /// What the piece offers now; nothing on a closed commission.
    public func controls(for piece: CloudPiece) -> PieceControls {
        let none = PieceControls(canReroute: false, canRetry: false, canSkip: false, canRestartBuilder: false)
        guard !isReadOnly, let row = pieceRow(piece) else { return none }
        return PieceControls(canReroute: row.canReroute, canRetry: row.canRetry, canSkip: row.canSkip && isOwner,
                             canRestartBuilder: piece.state == "building")
    }

    /// The piece as the Mac's rules read it, with the Mac's models as the builders it may be moved to.
    private func pieceRow(_ piece: CloudPiece) -> PieceRow? {
        let considered = options.models.map { ["model": $0.id, "effort": ""] }
        return PieceRow(["id": piece.id, "status": piece.state, "assignment": ["considered": considered]])
    }

    /// Moves a piece to another model, and to an effort that model takes unless it is empty.
    @discardableResult
    public func route(_ piece: CloudPiece, model: String, effort: String = "") async -> Bool {
        guard controls(for: piece).canReroute, options.model(model) != nil else { return false }
        let effort = options.efforts(of: model).contains(effort) ? effort : ""
        return await act(.workPieceRoute(piece: piece.id, model: model, effort: effort), "Change the builder of \(piece.title)")
    }

    /// Builds a failed or blocked piece again.
    @discardableResult
    public func retry(_ piece: CloudPiece) async -> Bool {
        guard controls(for: piece).canRetry else { return false }
        return await act(.workPieceRetry(piece: piece.id), "Try \(piece.title) again")
    }

    /// Skips a failed or blocked piece, for the commission's owner; the cloud refuses anyone else, and the reason shows.
    @discardableResult
    public func skip(_ piece: CloudPiece) async -> Bool {
        guard controls(for: piece).canSkip else { return false }
        return await act(.workPieceSkip(piece: piece.id), "Skip \(piece.title)")
    }

    /// What the person is told before a piece is skipped, as the Mac's confirmation says: what it has done is left behind,
    /// and the unfinished pieces that need it go ahead without it.
    public func skipWarning(_ piece: CloudPiece) -> String {
        let rows = (work?.pieces ?? []).map { ["id": $0.id, "title": $0.title, "status": $0.state, "depends_on": $0.dependsOn] as JSON }
        let others = PieceBoard(detail: ["graph": ["pieces": rows] as JSON])?.dependents(of: piece.id) ?? []
        let left = "What it has done so far is left behind"
        return others.isEmpty ? left + "." : left + ", and \(PieceText.list(others)) will go ahead without it."
    }

    // MARK: Restart

    /// What restarting an agent tells the person, as the Mac's confirmation does.
    public static let restartWarning = "It starts again on a fresh conversation built from the plan and the activity. What it was doing is not carried over."

    /// "Restart Master" or "Restart Builder", as the Mac names them.
    public static func restartTitle(_ restart: CloudRestart) -> String { WorkMenuText.restartTitle(restart.role) }

    /// The question asked before restarting.
    public func restartQuestion(_ restart: CloudRestart) -> String { "\(Self.restartTitle(restart)) for \u{201C}\(work?.title ?? "")\u{201D}?" }

    /// Starts the master, or a builder, again on a fresh conversation.
    @discardableResult
    public func restart(_ restart: CloudRestart) async -> Bool {
        await controlling(.workRestart(restart), "\(Self.restartTitle(restart)) of \(name)")
    }

    // MARK: Dials

    /// The Mac's presets and dial wording, from the commission's Mac or another of the person's Macs; nil until one answers.
    public var policy: WorkPolicySet? { options.options?.policy ?? policyFallback.options?.policy }

    /// The commission's level, resolved as the Mac does.
    public var level: Int { (policy ?? WorkPolicySet()).resolve(involvement) }

    /// The editor can show and change the dials only when the Mac published them and some Mac of the person's sent the
    /// presets and wording; otherwise the page shows where it stands and sends nothing.
    public var dialsEditable: Bool {
        guard !isReadOnly, work?.dials != nil, let policy else { return false }
        return !policy.presets.isEmpty && !policy.dialDefinitions.isEmpty
    }

    /// How the "How involved" control is laid out for this audience, by the Mac's rules.
    public var involvementLayout: JobFormInvolvement.Layout { JobFormInvolvement.layout(for: audience) }

    /// The dials the person can fine-tune, with the Mac's words, in the Mac's order; code review and testing stay at the
    /// strictest.
    public var dialDefinitions: [WorkDial] {
        let offered = Set(WorkDials.tunableIDs)
        return (policy?.dialDefinitions ?? []).filter { offered.contains($0.id) }
    }

    /// The dials in force: the newest change from here that the Mac has not turned down and has not yet published, else
    /// the dials the Mac published. Nil when it published none.
    public var dials: WorkDials? {
        guard let published = work?.dials else { return nil }
        dialRequests.removeAll { $0.baseline != published || turnedDown($0.command) }
        return dialRequests.last?.dials ?? published
    }

    /// How many dial changes from here are still waiting to be published; the Mac's refusal and its own dials end them.
    var dialChangesWaiting: Int {
        _ = dials
        return dialRequests.count
    }

    private func turnedDown(_ command: String) -> Bool {
        home.sent.first { $0.id == command }.map { [.rejected, .failed].contains($0.status) } ?? false
    }

    /// The dials differ from the preset of the commission's level.
    public var dialsAreFineTuned: Bool { policy.map { $0.isCustom(level, dials) } ?? false }

    /// "Custom (from Balanced)" once the dials differ from the preset, else "Starting from Balanced".
    public var dialsCaption: String {
        guard let policy else { return "" }
        return dialsAreFineTuned ? policy.title(level, dials) : "Starting from \(policy.name(level))"
    }

    /// The choice a domain expert's control opens on, by the Mac's rule.
    public var involvementChoice: JobFormInvolvement.Choice {
        policy.map { JobFormInvolvement.initialChoice($0, level: level, dials: dials) } ?? .preset
    }

    /// Moves one dial to a position and sends the level with the fine-tuned dials, or without them when they match the
    /// preset. The page shows it at once; the Mac's refusal brings back the dials it published.
    @discardableResult
    public func setDial(_ id: String, to value: Int) async -> Bool {
        guard dialsEditable, let policy, let published = work?.dials, let current = dials,
              dialDefinitions.contains(where: { $0.id == id }) else { return false }
        var changed = current
        changed[id] = value
        guard changed != current else { return false }
        return await sendDials(changed, action: .workAutonomy(level: level, dials: policy.customDials(level, changed)),
                               title: "Fine-tune how involved you are in \(name)", baseline: published)
    }

    /// Goes back to the preset, dropping the fine-tuning; a refusal brings the dials back.
    @discardableResult
    public func resetDials() async -> Bool {
        guard dialsEditable, dialsAreFineTuned, let policy, let published = work?.dials,
              let preset = policy.presetDials(level) else { return false }
        let reset = JobFormInvolvement.reset(policy, .init(level: level, dials: dials))
        return await sendDials(preset, action: .workAutonomy(level: reset.level), title: "Go back to the preset of \(name)",
                               baseline: published)
    }

    /// Shows the dials at once and sends the action; a failed send or a refusal ends the request.
    private func sendDials(_ shown: WorkDials, action: CloudAction, title: String, baseline: WorkDials) async -> Bool {
        let request = DialRequest(dials: shown, baseline: baseline)
        dialRequests.append(request)
        guard let sent = await sendCommand(action, title) else {
            dialRequests.removeAll { $0.id == request.id }
            return false
        }
        if let index = dialRequests.firstIndex(where: { $0.id == request.id }) { dialRequests[index].command = sent.id }
        return true
    }

    /// A control of an open commission; a closed one takes none.
    private func controlling(_ action: CloudAction, _ title: String) async -> Bool {
        guard !isReadOnly else { return false }
        return await act(action, title)
    }

    private func act(_ action: CloudAction, _ title: String) async -> Bool { await sendCommand(action, title) != nil }

    /// Sends the action to the Mac that runs the commission; the command, or nil with the reason in `error`.
    private func sendCommand(_ action: CloudAction, _ title: String) async -> SentCommand? {
        acting = true
        defer { acting = false }
        do {
            let command = try await home.send(action, to: id, in: repo, about: title)
            error = nil
            return command
        } catch {
            self.error = CloudLink.text(error)
            return nil
        }
    }
}
