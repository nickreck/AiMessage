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
    /// The agent waits for a step to be allowed, which only its Mac can answer: the request
    /// itself is not shared.
    public var waitsForPermission: Bool { session?.status == "approval" }
    /// Whether a message can go: the session is still shared and not finished.
    public var canSend: Bool {
        guard let session else { return false }
        return session.status != "finished" && session.status != "stopped"
    }

    /// The newest message sent from here, and whether its Mac took it.
    public var lastCommand: SentCommand? { home.latest(for: sessionID, in: repo) }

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
