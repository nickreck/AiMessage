import AgentKit
import Foundation
import Observation

/// An errand's conversation, as the Mac that runs it shares it: the messages (secrets taken out,
/// tool steps in a line each, files by name), and sending more, as a command to that Mac.
@MainActor
@Observable
public final class ChatModel {
    public let repo: CloudRepo
    public let sessionID: String
    public var draft = ""
    /// How much technical detail the page shows: model, branch and context left are for engineers.
    public var audience: UserAudience
    public private(set) var error: String?
    /// True while a message is on its way to the cloud.
    public private(set) var sending = false
    /// The permission requests whose answer is on its way to the cloud.
    private var answering: Set<String> = []

    @ObservationIgnored private let home: HomeModel

    public init(repo: CloudRepo, sessionID: String, home: HomeModel, audience: UserAudience = .engineer) {
        self.repo = repo
        self.sessionID = sessionID
        self.home = home
        self.audience = audience
    }

    public var isEngineer: Bool { audience != .domainExpert }

    /// Closed errands and the agents of a commission (which the master directs) are only read here.
    public var isReadOnly: Bool { session.map { $0.closed || !$0.workID.isEmpty } ?? true }

    /// Who else is looking at the errand; this phone itself is left out.
    public var viewers: [CloudViewer] {
        CloudPresence.viewers(home.viewers[repo] ?? [], sessionID: sessionID).filter { $0.machineID != home.deviceID }
    }

    /// The signed-in login, for the faces' words.
    public var me: String { home.me }

    /// The person typed here, so presence reads them as active.
    public func noteTyping() { home.noteTyping() }

    /// The words of the status strip, in order: cost and pull request for everyone, model, branch
    /// and context left for engineers.
    public var strip: [String] {
        guard let session else { return [] }
        var items = [String(format: "$%.2f", session.costUSD)]
        if isEngineer {
            if !session.model.isEmpty { items.append(session.model) }
            if !session.branch.isEmpty { items.append(session.branch) }
            if let left = session.contextLeftPct { items.append("\(left)% context left") }
        }
        return items
    }

    /// The errand's pull request, once it has one.
    public var pullRequest: URL? { session.flatMap { $0.prURL.isEmpty ? nil : URL(string: $0.prURL) } }

    /// Whether Stop shows: the agent is working and the errand is the person's to direct.
    public var canStop: Bool { !isReadOnly && session?.status == "working" }

    /// Asks the Mac to stop what the agent is doing.
    @discardableResult
    public func stop() async -> Bool { await control(.chatInterrupt, "Stop \(name)", allowed: !isReadOnly) }

    /// Asks the Mac to close the errand; it stays shared, read-only.
    @discardableResult
    public func close() async -> Bool { await control(.sessionClose, "Close \(name)", allowed: !isReadOnly) }

    /// Whether Reopen shows: the errand is closed, and is not a commission's agent.
    public var canReopen: Bool { session.map { $0.closed && $0.workID.isEmpty } ?? false }

    /// Asks the Mac to reopen the closed errand, so it can be directed again.
    @discardableResult
    public func reopen() async -> Bool { await control(.sessionReopen, "Reopen \(name)", allowed: canReopen) }

    /// Whether Ship shows: the errand is the person's to direct.
    public var canShip: Bool { !isReadOnly }

    /// The Ship sheet of this errand.
    public func shipSheet() -> ShipModel { ShipModel(repo: repo, sessionID: sessionID, name: name, home: home) }

    /// Whether Merge pull request shows: the errand is the person's to direct and its pull
    /// request is open, as the Mac offers Merge for a session's pull request.
    public var canMerge: Bool {
        guard let session, !isReadOnly, pullRequest != nil else { return false }
        return session.prState.caseInsensitiveCompare("open") == .orderedSame
    }

    /// Asks the Mac to merge the errand's pull request.
    @discardableResult
    public func merge() async -> Bool { await control(.sessionMerge, "Merge the pull request of \(name)", allowed: canMerge) }

    private func control(_ action: CloudAction, _ title: String, allowed: Bool) async -> Bool {
        guard allowed else { return false }
        do {
            try await home.send(action, to: sessionID, in: repo, about: title)
            error = nil
            return true
        } catch {
            self.error = CloudLink.text(error)
            return false
        }
    }

    public var session: CloudSession? { home.mirrors[repo]?.session(sessionID)?.body }
    public var messages: [CloudChatMessage] { home.mirrors[repo]?.messages(sessionID) ?? [] }
    public var name: String { Self.errandName(session) }

    /// What an errand is called: its name, or "Errand" when it has none or is no longer shared.
    nonisolated static func errandName(_ session: CloudSession?) -> String {
        guard let name = session?.name, !name.isEmpty else { return "Errand" }
        return name
    }
    public var statusText: String { session.map { StatusGlyph.words($0.status) } ?? "" }
    /// The steps the agent waits to be allowed, each answered from here with Allow or Deny.
    public var permissions: [CloudPermission] { session?.pendingPermissions ?? [] }
    /// The agent waits for an answer that is not shared, such as a question to the person,
    /// which only the Mac that runs it can take.
    public var answersOnTheMac: Bool { session?.status == "approval" && permissions.isEmpty }
    /// Whether a message can go: the session is still shared and not finished.
    public var canSend: Bool {
        guard let session, !isReadOnly else { return false }
        return session.status != "finished" && session.status != "stopped"
    }

    /// The newest message sent from here, and whether its Mac took it.
    public var lastCommand: SentCommand? { home.latest(for: sessionID, in: repo) }

    /// Whether permission has an answer on its way, to the cloud or waiting for the Mac that
    /// runs the errand, so its buttons wait: a request is answered once.
    public func isAnswering(_ permission: CloudPermission) -> Bool {
        answering.contains(permission.id) || home.sent.contains {
            guard case .chatPermission(permission.id, _) = $0.action else { return false }
            return $0.repo == repo && $0.targetID == sessionID && !$0.isFinished
        }
    }

    /// Allows or denies a step the agent waits on, unless it no longer waits or an answer to
    /// it is already on its way.
    public func answer(_ permission: CloudPermission, allow: Bool) async {
        guard !isReadOnly, permissions.contains(where: { $0.id == permission.id }), !isAnswering(permission) else { return }
        answering.insert(permission.id)
        defer { answering.remove(permission.id) }
        do {
            try await home.send(.chatPermission(id: permission.id, allow: allow), to: sessionID, in: repo,
                                about: Self.answerTitle(permission, allow: allow))
            error = nil
        } catch {
            self.error = CloudLink.text(error)
        }
    }

    /// What answering permission says, such as "Allow Bash: ls", for its button and the
    /// list of sent commands.
    public static func answerTitle(_ permission: CloudPermission, allow: Bool) -> String {
        let step = [permission.tool, permission.summary].filter { !$0.isEmpty }.joined(separator: ": ")
        return (allow ? "Allow " : "Deny ") + (step.isEmpty ? "the step" : step)
    }

    /// Sends the draft; it is cleared once the cloud has it.
    public func send() async {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, canSend else { return }
        sending = true
        defer { sending = false }
        do {
            try await home.send(.chatSend(text: text), to: sessionID, in: repo, about: "Message to \(name)")
            if draft.trimmingCharacters(in: .whitespacesAndNewlines) == text { draft = "" }
            error = nil
        } catch {
            self.error = CloudLink.text(error)
        }
    }
}
