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
    public private(set) var error: String?
    /// True while a message is on its way to the cloud.
    public private(set) var sending = false
    /// The permission requests whose answer is on its way to the cloud.
    private var answering: Set<String> = []

    @ObservationIgnored private let home: HomeModel

    public init(repo: CloudRepo, sessionID: String, home: HomeModel) {
        self.repo = repo
        self.sessionID = sessionID
        self.home = home
    }

    public var session: CloudSession? { home.mirrors[repo]?.session(sessionID)?.body }
    public var messages: [CloudChatMessage] { home.mirrors[repo]?.messages(sessionID) ?? [] }
    public var name: String { session?.name.isEmpty == false ? session!.name : "Errand" }
    public var statusText: String { session.map { StatusGlyph.words($0.status) } ?? "" }
    /// The steps the agent waits to be allowed, each answered from here with Allow or Deny.
    public var permissions: [CloudPermission] { session?.pendingPermissions ?? [] }
    /// The agent waits for an answer that is not shared, such as a question to the person,
    /// which only the Mac that runs it can take.
    public var answersOnTheMac: Bool { session?.status == "approval" && permissions.isEmpty }
    /// Whether a message can go: the session is still shared and not finished.
    public var canSend: Bool {
        guard let session else { return false }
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
        guard permissions.contains(where: { $0.id == permission.id }), !isAnswering(permission) else { return }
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
