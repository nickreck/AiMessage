import AgentKit
import Foundation
import Observation

/// The New screen: a commission (a master plans, builders build) or an errand (one agent,
/// straight away), in a repo, started on one of the person's own Macs that syncs it. Work never
/// starts on someone else's Mac.
@MainActor
@Observable
public final class NewRequestModel {
    /// What is started; each New menu item fixes it.
    public let kind: CloudWorkKind
    /// The repo and the Mac it starts on.
    public let choice: MacChoice
    /// The commission's objective or the errand's prompt.
    public var text = ""
    public private(set) var busy = false
    public private(set) var error: String?

    @ObservationIgnored private let home: HomeModel

    /// repo is the one to start in, when it is one of the repos offered.
    public init(kind: CloudWorkKind, home: HomeModel, repo: CloudRepo? = nil) {
        self.kind = kind
        self.home = home
        choice = MacChoice(home: home, repo: repo)
    }

    /// The screen's title, in the Mac's words.
    public var title: String { kind == .commission ? "New commission" : "Quick errand" }

    /// What the text box asks for.
    public var prompt: String { kind == .commission ? "What should be done?" : "What should the agent do?" }

    /// What the kind means.
    public var explanation: String {
        kind == .commission ? "A master plans it with you, then builders build it." : "One agent starts on it straight away."
    }

    private var trimmedText: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// Whether Start can be pressed.
    public var canStart: Bool {
        !busy && !trimmedText.isEmpty && choice.machine != nil
    }

    /// Asks the chosen Mac to start it. Returns the command, which Home follows until the Mac
    /// answers; nil when it was not sent, with error saying why.
    public func start() async -> SentCommand? {
        guard canStart, let repo = choice.repo, let mac = choice.machine else { return nil }
        busy = true
        defer { busy = false }
        let objective = trimmedText
        let title = "Start \(kind == .commission ? "a commission" : "an errand") on \(mac.name.isEmpty ? "your Mac" : mac.name)"
        do {
            let sent = try await home.send(.workCreate(kind: kind, objective: objective), to: mac.machineID, in: repo, about: title)
            text = ""
            error = nil
            return sent
        } catch {
            self.error = CloudLink.text(error)
            return nil
        }
    }
}
