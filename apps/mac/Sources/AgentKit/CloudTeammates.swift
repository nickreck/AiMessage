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

/// A teammate's commission or errand, as the list shows it.
public struct CloudTeammateItem: Identifiable, Equatable, Sendable {
    public enum Kind: Sendable { case commission, errand }

    public let repo: CloudRepo
    /// The project the repo is on this Mac.
    public let project: String
    /// The work or session record's id: what a command names.
    public let recordID: String
    public let kind: Kind
    /// Whose it is (the GitHub login of the Mac that runs it).
    public let login: String
    public let title: String
    /// Where it stands, in words.
    public let status: String
    /// The work's phase, for its ring; empty for an errand.
    public let phase: String
    /// The session's status, for its dot; empty for a commission.
    public let sessionStatus: String
    public let updatedAt: Date?

    /// The list id: never a local work ("w:") or session id.
    public var id: String { CloudTeammates.listID(repo: repo, kind: recordKind, id: recordID) }
    /// The record kind: work for a commission, session for an errand.
    public var recordKind: String { kind == .commission ? CloudKind.work : CloudKind.session }
    /// The name to call its owner by.
    public var owner: String { login.isEmpty ? "A teammate" : login }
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

    /// The teammates' items of the synced projects: every commission another Mac runs, and every errand (a session of
    /// no commission; a commission's sessions are its agents). A record of a repo no project here syncs is left out.
    public static func items(_ records: [CloudMirroredRecord], status: CloudSyncStatus) -> [CloudTeammateItem] {
        records.compactMap { m in
            guard !m.mine, !m.record.deleted, let project = status.localName(of: m.repo) else { return nil }
            let r = m.record
            switch r.body {
            case .work(let w):
                let words = w.questions.isEmpty ? WorkPhase.label(w.phase) : "Waiting for an answer"
                return CloudTeammateItem(repo: m.repo, project: project, recordID: r.id, kind: .commission, login: r.login,
                                         title: w.title.isEmpty ? w.objective : w.title, status: words, phase: w.phase,
                                         sessionStatus: "", updatedAt: w.updatedAt ?? r.updatedAt)
            case .session(let s) where s.workID.isEmpty:
                let words = s.pendingPermissions.isEmpty ? StatusGlyph.words(s.status) : "Waiting for permission"
                return CloudTeammateItem(repo: m.repo, project: project, recordID: r.id, kind: .errand, login: r.login,
                                         title: s.name, status: words, phase: "", sessionStatus: s.status,
                                         updatedAt: s.updatedAt ?? r.updatedAt)
            default:
                return nil
            }
        }
    }

    /// An item as a row of the list: in its project's group, never under Needs me (it is its owner's to act on), with the
    /// owner's login in front of the project so it shows however the list is grouped.
    public static func entry(_ item: CloudTeammateItem, projectTitle: String) -> NavEntry {
        let subtitle = [item.owner, projectTitle].filter { !$0.isEmpty }.joined(separator: " · ")
        switch item.kind {
        case .commission:
            let request = RequestItem(id: item.id, title: item.title, project: item.project, status: item.status,
                                      progress: RequestList.fraction(phase: item.phase, pieces: nil), needsYou: 0, isFast: false,
                                      isFinished: false, updatedAt: item.updatedAt,
                                      mark: RequestList.mark(phase: item.phase, closed: false))
            return NavEntry(id: item.id, title: item.title, subtitle: subtitle, status: item.status, needsYou: 0, isFinished: false,
                            request: request, state: .working, repo: item.project, kind: .job, updated: item.updatedAt)
        case .errand:
            return NavEntry(id: item.id, title: item.title, subtitle: subtitle, status: item.status, needsYou: 0, isFinished: false,
                            sessionStatus: item.sessionStatus, state: .working, repo: item.project, kind: .task, updated: item.updatedAt)
        }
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

    /// Where it stands, in words.
    public func words(owner: String) -> String {
        switch status {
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
    /// answered once; a message is one send of its text.
    var answerKey: String {
        switch self {
        case let .workAnswer(entry, _, _, _): return "answer:\(entry)"
        case let .workApprove(version, _), let .workReject(version, _): return "plan:\(version)"
        case let .workMessage(text): return "message:" + text
        case let .chatSend(text): return "send:" + text
        case let .chatPermission(id, _): return "permission:" + id
        case .todoUpdate: return "todo"
        case .workCreate: return "create"
        }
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

    private let daemon: DaemonTransport
    private let wait: @Sendable (Duration) async throws -> Void
    private let pollEvery: Duration
    /// Answers on their way: posted, or pending on the owning Mac.
    private var inFlight: Set<String> = []
    private var follows: [String: Task<Void, Never>] = [:]

    /// Takes the daemon, the wait between polls of a pending command and how often to poll.
    public init(item: CloudTeammateItem, daemon: DaemonTransport, pollEvery: Duration = .seconds(2),
                wait: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }) {
        self.item = item
        self.daemon = daemon
        self.pollEvery = pollEvery
        self.wait = wait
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

    /// Whether an answer like this one is on its way, so its buttons wait.
    public func isSending(_ action: CloudAction) -> Bool { inFlight.contains(action.answerKey) }

    /// The latest command sent with this answer's key.
    public func outcome(of action: CloudAction) -> CloudSentCommand? { sent.last { $0.action.answerKey == action.answerKey } }

    /// Sends a command to the Mac that runs the item, then follows it until that Mac answers. A second press while the
    /// same answer is on its way sends nothing.
    public func send(_ action: CloudAction) async {
        let key = action.answerKey
        guard inFlight.insert(key).inserted else { return }
        let command: CloudCommand
        do {
            let args = try JSONSerialization.jsonObject(with: action.encodedArgs())
            let body: JSON = ["repo": item.repo.slug, "kind": action.targetKind, "id": item.recordID, "action": action.name,
                              "args": args, "idem_key": UUID().uuidString]
            command = try await JSONDecoder().decode(CloudCommand.self, from: daemon.post(CloudSyncPaths.commands, body))
        } catch {
            inFlight.remove(key)
            self.error = CloudSyncModel.words(error)
            return
        }
        error = ""
        record(command, as: action)
        follows[command.id] = Task { [weak self] in await self?.follow(command.id, action) }
    }

    /// Waits until every command sent has its answer (or was stopped).
    public func settle() async {
        while let next = follows.values.first { await next.value }
    }

    /// Stops following the commands sent; call it when the page closes.
    public func close() {
        follows.values.forEach { $0.cancel() }
    }

    private func follow(_ id: String, _ action: CloudAction) async {
        defer {
            follows[id] = nil
            inFlight.remove(action.answerKey)
        }
        var status = sent.last { $0.id == id }?.status
        while status == .pending {
            do { try await wait(pollEvery) } catch { return }
            do {
                let command = try await JSONDecoder().decode(CloudCommand.self, from: daemon.get(CloudSyncPaths.command(id, in: item.repo)))
                record(command, as: action)
                status = command.status
                error = ""
            } catch {
                if Task.isCancelled { return }
                self.error = CloudSyncModel.words(error)
            }
        }
        if status != .pending { await load() } // its Mac's change follows the answer
    }

    private func record(_ command: CloudCommand, as action: CloudAction) {
        let entry = CloudSentCommand(id: command.id, action: action, status: command.status, message: command.message)
        if let i = sent.firstIndex(where: { $0.id == command.id }) { sent[i] = entry } else { sent.append(entry) }
    }
}
