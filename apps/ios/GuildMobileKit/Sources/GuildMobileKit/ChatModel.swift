import AgentKit
import Foundation
import Observation

/// An errand's conversation: the messages, sending, stopping the agent, and replying when it
/// asks to run something or asks a question.
@MainActor
@Observable
public final class ChatModel: MacEventReceiver {
    public let sessionID: String
    public private(set) var state = ChatState()
    public var draft = ""
    public private(set) var error: String?

    @ObservationIgnored private let connection: MacConnection
    /// The snapshot fetch under way, if any; tests wait on it.
    @ObservationIgnored private(set) var loading: Task<Void, Never>?

    public init(sessionID: String, connection: MacConnection) {
        self.sessionID = sessionID
        self.connection = connection
        connection.register(self)
    }

    private var path: String { "/v1/sessions/\(sessionID)/chat" }

    /// Fetches the newest messages; changes that arrive meanwhile are applied after it.
    public func load() async {
        do {
            let snapshot = try await connection.json("GET", "\(path)?limit=\(ChatState.initialLimit)")
            error = nil
            if state.load(snapshot) == .gap { reloadSoon() }
        } catch {
            self.error = connection.explain(error)
        }
    }

    func receive(_ event: MacEvent) {
        switch event.type {
        case "chat" where event.data.str("session") == sessionID:
            if state.apply(event.data) == .gap { reloadSoon() }
        case "hello":
            reloadSoon()
        default:
            break
        }
    }

    private func reloadSoon() {
        guard loading == nil else { return }
        loading = Task {
            await load()
            loading = nil
        }
    }

    // MARK: Acting

    /// Sends the draft; it is cleared once the Mac has it.
    public func send() async {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty else { return }
        if await post("send", ["text": text]) { draft = "" }
    }

    /// Stops what the agent is doing.
    public func interrupt() async { await post("interrupt", [:]) }

    /// Allows or denies the step the agent asked to run.
    public func reply(_ permission: ChatPermission, allow: Bool) async {
        await post("permission", ["id": permission.id, "allow": allow])
    }

    /// Answers the questions the agent asked, keyed by each question's text.
    public func reply(_ permission: ChatPermission, answers: ChatAnswers) async {
        await post("permission", ["id": permission.id, "answers": answers.reply(for: permission.questions)])
    }

    @discardableResult
    private func post(_ action: String, _ body: JSON) async -> Bool {
        do {
            _ = try await connection.json("POST", "\(path)/\(action)", body)
            error = nil
            return true
        } catch {
            self.error = connection.explain(error)
            return false
        }
    }
}
