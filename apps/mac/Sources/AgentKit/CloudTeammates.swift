import Combine
import Foundation

// Teammates' work in the one list: the commissions and errands other Macs sync into a repo this Mac syncs, as the
// daemon mirrors them (GET /v1/cloud/records). They are read-only here: only the Mac running an item changes it, so
// acting on one sends a command through the cloud to that Mac (POST /v1/cloud/commands), and the first answer wins.

/// A record as the daemon mirrors it: the cloud's record, its repo, and whether this Mac wrote it.
public struct CloudMirroredRecord: Decodable, Equatable, Sendable {
    public let repo: CloudRepo
    public let mine: Bool
    public let record: CloudRecord

    enum CodingKeys: String, CodingKey { case repo, mine }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        repo = try c.decode(CloudRepo.self, forKey: .repo)
        mine = try c.lenient(.mine, false)
        record = try CloudRecord(from: decoder)
    }
}

private struct CloudMirroredRecords: Decodable {
    var records: [CloudMirroredRecord]

    enum CodingKeys: String, CodingKey { case records }

    init(from decoder: Decoder) throws {
        records = try decoder.container(keyedBy: CodingKeys.self).lenient(.records, [])
    }
}

/// A commission or errand synced through the cloud, as the list shows it: a teammate's on the Mac, anyone's on the phone.
public struct CloudTeammateItem: Identifiable, Equatable, Sendable {
    public enum Kind: Sendable { case commission, errand }

    public let repo: CloudRepo
    /// The project the repo is on this Mac; the repo's slug on the phone.
    public let project: String
    /// The work or session record's id: what a command names.
    public let recordID: String
    public let kind: Kind
    /// Whose it is (the GitHub login of the Mac that runs it).
    public let login: String
    public let title: String
    /// The work's phase, for its ring; empty for an errand.
    public let phase: String
    /// The session's status, for its dot; empty for a commission.
    public let sessionStatus: String
    public let updatedAt: Date?
    /// How many things wait on its owner: open questions, a plan or budget to approve, tool calls to allow.
    public let waiting: Int
    /// How many of them are questions.
    public let questions: Int
    /// Its owner closed it: it stays in the list, under Earlier.
    public let closed: Bool
    /// The commission is paused.
    public let paused: Bool
    /// The commission's pieces done of all; nil before its plan has pieces.
    public let pieces: PieceProgress?
    /// The errand's pull request state, empty before it opens one.
    public let prState: String

    /// The list id: never a local work ("w:") or session id.
    public var id: String { CloudTeammates.listID(repo: repo, kind: recordKind, id: recordID) }
    /// The record kind: work for a commission, session for an errand.
    public var recordKind: String { kind == .commission ? CloudKind.work : CloudKind.session }
    /// The name to call its owner by.
    public var owner: String { login.isEmpty ? "A teammate" : login }
    /// Where it stands, in words, as everyone but its owner reads it. For the words the signed-in viewer reads (their own
    /// item says "Waiting for you"), use `CloudTeammates.entry(_:projectTitle:me:).status`.
    public var status: String { CloudTeammates.status(self, mine: false) }
}

public enum CloudTeammates {
    /// What every teammate list id starts with.
    public static let prefix = "cloud:"

    public static func listID(repo: CloudRepo, kind: String, id: String) -> String { prefix + [repo.slug, kind, id].joined(separator: "|") }

    /// Whether a list id is a teammate's item.
    public static func isTeammate(_ id: String) -> Bool { id.hasPrefix(prefix) }

    /// The mirrored records, of one repo and kind when given.
    public static func records(_ daemon: DaemonTransport, repo: CloudRepo? = nil, kind: String? = nil) async throws -> [CloudMirroredRecord] {
        try await JSONDecoder().decode(CloudMirroredRecords.self, from: daemon.get(CloudSyncPaths.records(repo: repo, kind: kind))).records
    }

    /// The login this Mac is signed in as: empty when signed out or sync is not running, nil when the daemon could not be read
    /// (so the caller keeps what it knew).
    public static func signedInLogin(daemon: DaemonTransport) async -> String? {
        do {
            let status = try JSONDecoder().decode(CloudSyncStatus.self, from: try await daemon.get(CloudSyncPaths.status))
            return status.signedIn ? status.login : ""
        } catch let error as DaemonError where error.status == 503 {
            return ""
        } catch {
            return nil
        }
    }

    /// The list after reading the daemon again: the teammates' items when sync runs, none when it is off (not running, no
    /// cloud address, signed out, or no project syncs), and `current` unchanged when the daemon could not be read, so
    /// one failed read never empties the list.
    public static func refresh(_ current: [CloudTeammateItem], daemon: DaemonTransport) async -> [CloudTeammateItem] {
        let status: CloudSyncStatus
        do {
            status = try JSONDecoder().decode(CloudSyncStatus.self, from: try await daemon.get(CloudSyncPaths.status))
        } catch let error as DaemonError where error.status == 503 {
            return [] // cloud sync is not running
        } catch {
            return current
        }
        guard !status.url.isEmpty, status.signedIn, !status.synced.isEmpty else { return [] }
        do {
            let records = try await self.records(daemon, kind: CloudKind.work) + self.records(daemon, kind: CloudKind.session)
            return items(records, status: status)
        } catch {
            return current
        }
    }

    /// The teammates' items of the synced projects: every commission another Mac runs, and every errand (a session of
    /// no commission; a commission's sessions are its agents). A record of a repo no project here syncs is left out.
    public static func items(_ records: [CloudMirroredRecord], status: CloudSyncStatus) -> [CloudTeammateItem] {
        records.compactMap { m in
            guard !m.mine, let project = status.localName(of: m.repo) else { return nil }
            return item(m.record, repo: m.repo, project: project)
        }
    }

    /// The list item of a synced commission or errand of repo, in project; nil for a deleted record, a commission's
    /// session (it is one of its agents) or any other kind.
    public static func item(_ record: CloudRecord, repo: CloudRepo, project: String) -> CloudTeammateItem? {
        guard !record.deleted else { return nil }
        switch record.body {
        case .work(let w):
            let pieces = w.piecesTotal > 0 ? PieceProgress(done: min(max(w.piecesDone, 0), w.piecesTotal), total: w.piecesTotal) : nil
            return CloudTeammateItem(repo: repo, project: project, recordID: record.id, kind: .commission, login: record.login,
                                     title: w.title.isEmpty ? w.objective : w.title, phase: w.phase, sessionStatus: "",
                                     updatedAt: w.updatedAt ?? record.updatedAt, waiting: w.waiting,
                                     questions: w.questionEntries, closed: w.isClosed,
                                     paused: w.isPaused, pieces: pieces, prState: "")
        case .session(let s) where s.workID.isEmpty:
            return CloudTeammateItem(repo: repo, project: project, recordID: record.id, kind: .errand, login: record.login,
                                     title: s.name, phase: "", sessionStatus: s.status, updatedAt: s.updatedAt ?? record.updatedAt,
                                     waiting: s.pendingPermissions.count, questions: 0, closed: s.closed, paused: false, pieces: nil,
                                     prState: s.prState)
        default:
            return nil
        }
    }

    /// An item as a row of the list, in its project's group. Only an item of `me` (the signed-in login; "" for none) goes
    /// under Needs me: anyone else's is its owner's to act on, so it shows their login in front of the project however
    /// the list is grouped. A closed item is finished, under Earlier.
    public static func entry(_ item: CloudTeammateItem, projectTitle: String, me: String = "") -> NavEntry {
        let mine = isMine(item, me: me)
        let subtitle = (mine ? [projectTitle] : [item.owner, projectTitle]).filter { !$0.isEmpty }.joined(separator: " · ")
        switch item.kind {
        case .commission:
            let request = self.request(item, mine: mine)
            return NavEntry(id: item.id, title: item.title, subtitle: subtitle, status: words(item, request, mine: mine),
                            needsYou: request.needsYou, isFinished: request.isFinished, request: request, repo: item.project,
                            kind: .job, updated: item.updatedAt, owner: item.login)
        case .errand:
            let state = errandState(item, mine: mine)
            return NavEntry(id: item.id, title: item.title, subtitle: subtitle, status: errandWords(item, mine: mine),
                            needsYou: state == .needsYou ? 1 : 0, isFinished: item.closed, sessionStatus: item.sessionStatus,
                            state: state, repo: item.project, kind: .task, updated: item.updatedAt, owner: item.login)
        }
    }

    /// Where an item stands, in words. Its owner reads the Mac's words for their own commissions and errands; anyone else
    /// reads what waits on the owner, else the phase or session status; a finished item reads as finished to everyone.
    static func status(_ item: CloudTeammateItem, mine: Bool) -> String {
        switch item.kind {
        case .commission: return words(item, request(item, mine: mine), mine: mine)
        case .errand: return errandWords(item, mine: mine)
        }
    }

    private static func words(_ item: CloudTeammateItem, _ request: RequestItem, mine: Bool) -> String {
        if mine || request.isFinished { return request.status }
        return item.questions > 0 ? "Waiting for an answer" : WorkPhase.label(item.phase)
    }

    private static func errandWords(_ item: CloudTeammateItem, mine: Bool) -> String {
        let standing = TaskStanding.of(status: item.sessionStatus, exited: false, closed: item.closed, prState: item.prState)
        if item.closed { return standing.label }
        if item.waiting > 0 { return mine ? "Waiting for you" : "Waiting for permission" }
        return mine ? standing.label : StatusGlyph.words(item.sessionStatus)
    }

    private static func isMine(_ item: CloudTeammateItem, me: String) -> Bool { !me.isEmpty && NavOwnerFilter.sameLogin(item.login, me) }

    /// A commission's ring, status and place in the list, as the Mac's own commissions get theirs; what waits counts only
    /// for its owner.
    private static func request(_ item: CloudTeammateItem, mine: Bool) -> RequestItem {
        var json: JSON = ["id": item.id, "title": item.title, "repo": item.project, "phase": item.phase, "paused": item.paused,
                          "closed": item.closed, "needs_you": mine ? item.waiting : 0]
        if let pieces = item.pieces { json.merge(["pieces_total": pieces.total, "pieces_done": pieces.done]) { $1 } }
        guard let work = WorkItem(json) else {
            // WorkItem refuses only an empty id, and a list id never is one.
            return RequestItem(id: item.id, title: item.title, project: item.project, status: WorkPhase.label(item.phase),
                               progress: nil, needsYou: 0, isFast: false, isFinished: item.closed, updatedAt: item.updatedAt)
        }
        let local = RequestList.item(work: work)
        return RequestItem(id: item.id, title: item.title, project: item.project, status: local.status, progress: local.progress,
                           needsYou: local.needsYou, isFast: false, isFinished: local.isFinished, updatedAt: item.updatedAt,
                           isDelivered: local.isDelivered, mark: local.mark)
    }

    /// An errand's standing: as the Mac's own errands for its owner (a tool call to allow needs them too); never Needs me
    /// for anyone else.
    private static func errandState(_ item: CloudTeammateItem, mine: Bool) -> NavState {
        let standing = TaskStanding.of(status: item.sessionStatus, exited: false, closed: item.closed, prState: item.prState).state
        if standing == .finished { return .finished }
        if mine && (standing == .needsYou || item.waiting > 0) { return .needsYou }
        return .working
    }

    /// Whether an item matches the search words (title, owner and project, any case).
    public static func matches(_ item: CloudTeammateItem, query: String, projectTitle: String) -> Bool {
        let words = query.lowercased().split(whereSeparator: { $0.isWhitespace })
        let hay = [item.title, item.login, item.project, projectTitle, item.status].joined(separator: " ").lowercased()
        return words.allSatisfy { hay.contains($0) }
    }
}

// MARK: Commands

/// A command sent to a teammate's item, and where it stands.
public struct CloudSentCommand: Identifiable, Equatable, Sendable {
    public let id: String
    public let action: CloudAction
    public let status: CloudCommandStatus
    /// The owning Mac's answer, such as why it refused.
    public let message: String
    /// Still pending when the page stopped waiting for it (CloudTeammatePage.followLimit): the Mac may be offline.
    public var unanswered = false

    /// Where it stands, in words.
    public func words(owner: String) -> String {
        switch status {
        case .pending where unanswered: return "No answer yet from the Mac that runs it. It may be offline; try again later."
        case .pending: return "Sent. Waiting for \(owner)'s Mac to act on it."
        case .done: return "Done."
        case .rejected: return message.isEmpty ? "Not done: someone answered first." : "Not done: \(message)."
        case .failed: return message.isEmpty ? "\(owner)'s Mac could not do it." : "\(owner)'s Mac could not do it: \(message)."
        }
    }
}

extension CloudAction {
    /// What a command answers: two commands with the same key are the same answer, so the second is not sent while the
    /// first is on its way. A plan is approved or rejected once per version; each question and permission request is
    /// answered once; a message is one send of its text, a new todo one add of its title, a bug report one filing of its
    /// description; each bug, each piece and each pull request to mend is acted on once; a restart is one per role and
    /// piece; an Analytics answer is asked once per question and a Mac's options once per repo; every other action is
    /// one of its kind.
    var answerKey: String {
        switch self {
        case let .workAnswer(entry, _, _, _): return "answer:\(entry)"
        case let .workApprove(version, _), let .workReject(version, _): return "plan:\(version)"
        case let .workMessage(text): return "message:" + text
        case let .chatSend(text): return "send:" + text
        case let .chatPermission(id, _): return "permission:" + id
        case .todoUpdate: return "todo"
        case .workCreate: return "create"
        case let .todoCreate(title, _): return "todo.create:" + title
        case let .bugFile(description): return "bug.file:" + description
        case let .bugStart(id, _), let .bugReopen(id), let .bugDeployed(id): return name + ":" + id
        case let .mendStart(pr, _, _, _): return "mend.start:\(pr)"
        case let .workPieceRoute(piece, _, _), let .workPieceRetry(piece), let .workPieceSkip(piece): return name + ":" + piece
        case .workRestart(.manager): return name + ":manager"
        case let .workRestart(.worker(piece)): return name + ":worker:" + piece
        case let .machineOptions(repo): return name + ":" + (repo?.slug ?? "")
        case let .analyticsReport(view, period, page, explore):
            return [name, view.rawValue, period?.rawValue ?? "", String(page), explore?.answerKey ?? ""].joined(separator: ":")
        case .workPause, .workResume, .workCancel, .workClose, .workCap, .workAutonomy, .chatInterrupt, .sessionClose, .todoRun,
             .sessionShip, .sessionShipText, .sessionMerge, .sessionReopen, .workPRReady, .workPRMerge, .workPRMergeCancel,
             .workPRRetry, .workMend, .workCompare, .sessionForget:
            return name
        }
    }
}

private extension ExploreQuery {
    /// The question in one line, every word quoted, so two different questions never read the same.
    var answerKey: String {
        let clauses = wheres.map { $0.dim.debugDescription + ($0.not ? "!=" : "=") + $0.values.debugDescription }
        return [dataset.debugDescription, by.debugDescription, measures.debugDescription, clauses.debugDescription,
                sort.debugDescription, String(limit), facets.debugDescription].joined(separator: " ")
    }
}

/// A `cloud` event of the daemon: a record of a synced repo was written (repo, kind, id), a command got its result
/// (repo, command, status), who is looking at a repo's items changed (repo, presence), or the state of sync changed
/// (status alone).
public struct CloudEvent: Equatable, Sendable {
    public let repo: String
    public let kind: String
    public let id: String
    public let command: String
    /// Whether who is looking at the repo's items changed.
    public let presence: Bool

    public init(_ data: JSON) {
        repo = data.str("repo")
        kind = data.str("kind")
        id = data.str("id")
        command = data.str("command")
        presence = data.str("presence") == "changed"
    }
}

/// A teammate's commission or errand page: what its Mac last synced, and the commands sent to it. It reads and sends
/// through the daemon's /v1/cloud routes only; nothing here calls the local work or session routes.
@MainActor
public final class CloudTeammatePage: ObservableObject {
    public let item: CloudTeammateItem
    @Published public private(set) var work: CloudWork?
    @Published public private(set) var session: CloudSession?
    /// The errand's chat, oldest first.
    @Published public private(set) var messages: [CloudChatMessage] = []
    /// The commands sent from this page, the newest last.
    @Published public private(set) var sent: [CloudSentCommand] = []
    @Published public private(set) var loaded = false
    /// The item is no longer synced: it finished, or its owner stopped sharing it.
    @Published public private(set) var gone = false
    @Published public var error = ""

    /// How long a pending command is followed, and how many polls in a row may fail, before the page stops waiting and
    /// lets the answer be sent again.
    public static let followLimit = (time: TimeInterval(120), failures: 5)
    /// How long a burst of events for the item settles before the page reads it again.
    static let reloadDelay = Duration.milliseconds(300)

    private let daemon: DaemonTransport
    private let wait: @Sendable (Duration) async throws -> Void
    private let now: @Sendable () -> Date
    /// Answers on their way: posted, or pending on the owning Mac.
    private var inFlight: Set<String> = []
    private var follows: [String: Task<Void, Never>] = [:]
    private var reload: Task<Void, Never>?

    /// Takes the daemon, the wait between polls (with RemoteBackoff) and the clock the follow limit is measured on.
    public init(item: CloudTeammateItem, daemon: DaemonTransport,
                wait: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
                now: @escaping @Sendable () -> Date = Date.init) {
        self.item = item
        self.daemon = daemon
        self.wait = wait
        self.now = now
    }

    /// Reads the item (and an errand's chat) from the mirror.
    public func load() async {
        do {
            let own = try await CloudTeammates.records(daemon, repo: item.repo, kind: item.recordKind).first { $0.record.id == item.recordID }
            gone = own == nil || own?.record.deleted == true
            switch own?.record.body {
            case .work(let w): work = w
            case .session(let s):
                session = s
                messages = try await CloudTeammates.records(daemon, repo: item.repo, kind: CloudKind.chat).compactMap {
                    guard case .chat(let m) = $0.record.body, m.sessionID == item.recordID else { return nil }
                    return m
                }.sorted { $0.index < $1.index }
            default: break
            }
            error = ""
        } catch {
            self.error = CloudSyncModel.words(error)
        }
        loaded = true
    }

    /// Takes a cloud event: the item read again (once a burst settles) when the event is about it, a followed command's
    /// answer read when the event names it, nothing for anything else. An event that names nothing reads the item again.
    public func receive(_ event: CloudEvent?) {
        guard let event, let repo = CloudRepo(event.repo) else { return scheduleReload() }
        guard repo == item.repo else { return }
        if !event.command.isEmpty {
            if let follow = follows[event.command] { Task { await self.check(event.command, follow) } }
            return
        }
        if event.kind.isEmpty || concerns(kind: event.kind, id: event.id) { scheduleReload() }
    }

    /// Whether a record is the item, or for an errand one of its chat messages.
    private func concerns(kind: String, id: String) -> Bool {
        switch item.kind {
        case .commission: return kind == CloudKind.work && id == item.recordID
        case .errand: return (kind == CloudKind.session && id == item.recordID) || (kind == CloudKind.chat && id.hasPrefix(item.recordID + "/"))
        }
    }

    private func scheduleReload() {
        reload?.cancel()
        reload = Task { [weak self, wait] in
            do { try await wait(Self.reloadDelay) } catch { return }
            if Task.isCancelled { return }
            await self?.load()
        }
    }

    /// Whether an answer like this one is on its way, so its buttons wait.
    public func isSending(_ action: CloudAction) -> Bool { inFlight.contains(action.answerKey) }

    /// The latest command sent with this answer's key.
    public func outcome(of action: CloudAction) -> CloudSentCommand? { sent.last { $0.action.answerKey == action.answerKey } }

    /// Sends a command to the Mac that runs the item, then follows it until that Mac answers. A second press while the
    /// same answer is on its way sends nothing. Reports whether the command was taken (pending or done), so a box can keep
    /// what was typed when it was not.
    @discardableResult
    public func send(_ action: CloudAction) async -> Bool {
        let key = action.answerKey
        guard inFlight.insert(key).inserted else { return false }
        let command: CloudCommand
        do {
            let args = try JSONSerialization.jsonObject(with: action.encodedArgs())
            let body: JSON = ["repo": item.repo.slug, "kind": action.targetKind, "id": item.recordID, "action": action.name,
                              "args": args, "idem_key": UUID().uuidString]
            command = try await JSONDecoder().decode(CloudCommand.self, from: daemon.post(CloudSyncPaths.commands, body))
        } catch {
            inFlight.remove(key)
            self.error = CloudSyncModel.words(error)
            return false
        }
        error = ""
        record(command, as: action)
        follows[command.id] = Task { [weak self] in await self?.follow(command.id, action) }
        return command.status == .pending || command.status == .done
    }

    /// Waits until the item has been read again and every command sent has its answer (or was let go).
    public func settle() async {
        await reload?.value
        while let next = follows.values.first { await next.value }
    }

    /// Stops following the commands sent; call it when the page closes.
    public func close() {
        reload?.cancel()
        follows.values.forEach { $0.cancel() }
    }

    /// Polls a pending command, waiting longer each time, until its Mac answers or the follow limit is reached; then the
    /// answer can be sent again. A poll that says pending is no failure.
    private func follow(_ id: String, _ action: CloudAction) async {
        defer {
            follows[id] = nil
            inFlight.remove(action.answerKey)
        }
        let deadline = now().addingTimeInterval(Self.followLimit.time)
        var backoff = RemoteBackoff()
        var failures = 0
        while status(of: id) == .pending {
            if failures >= Self.followLimit.failures || now() >= deadline {
                if let i = sent.firstIndex(where: { $0.id == id }) { sent[i].unanswered = true }
                return
            }
            do { try await wait(backoff.next()) } catch { return }
            do {
                record(try await fetch(id), as: action)
                failures = 0
            } catch {
                if Task.isCancelled { return }
                failures += 1
            }
        }
        await load() // its Mac's change follows the answer
    }

    /// Reads a followed command's answer at once, and lets the follow go when it has one.
    private func check(_ id: String, _ follow: Task<Void, Never>) async {
        guard let action = sent.last(where: { $0.id == id })?.action, let command = try? await fetch(id) else { return }
        record(command, as: action)
        if command.status != .pending { follow.cancel() }
    }

    private func fetch(_ id: String) async throws -> CloudCommand {
        try await JSONDecoder().decode(CloudCommand.self, from: daemon.get(CloudSyncPaths.command(id, in: item.repo)))
    }

    private func status(of id: String) -> CloudCommandStatus? { sent.last { $0.id == id }?.status }

    private func record(_ command: CloudCommand, as action: CloudAction) {
        let entry = CloudSentCommand(id: command.id, action: action, status: command.status, message: command.message)
        if let i = sent.firstIndex(where: { $0.id == command.id }) { sent[i] = entry } else { sent.append(entry) }
    }
}
