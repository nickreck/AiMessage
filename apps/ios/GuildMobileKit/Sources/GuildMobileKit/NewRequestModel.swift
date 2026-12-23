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
    /// The Mac's own choices for an errand: its models, efforts and branches.
    public let options: MachineOptionsModel
    /// The errand's model id; empty takes the Mac's default.
    public private(set) var model = ""
    /// The errand's effort; empty takes the default of the model's tool.
    public var effort = ""
    /// The branch to work on, or the name of a new one; empty takes the repo's default branch.
    public var branch = ""
    /// Makes branch a new branch.
    public var newBranch = false
    /// Whether the errand runs in the background, in chat, where the phone can follow it; otherwise it opens in a
    /// terminal on the Mac, of which the phone shows the status only.
    public var inChat = true
    /// What to call the errand; empty lets the Mac name it from the prompt.
    public var name = ""
    public private(set) var busy = false
    public private(set) var error: String?

    @ObservationIgnored private let home: HomeModel

    /// repo is the one to start in, when it is one of the repos offered. options asks the Mac for its choices.
    public init(kind: CloudWorkKind, home: HomeModel, repo: CloudRepo? = nil, options: MachineOptionsModel? = nil) {
        self.kind = kind
        self.home = home
        choice = MacChoice(home: home, repo: repo)
        self.options = options ?? MachineOptionsModel(home: home)
    }

    /// Asks the chosen Mac for its choices; only an errand has any.
    public func loadOptions() async {
        guard kind == .errand else { return }
        await options.load(mac: choice.machine, repo: choice.repo)
        if options.model(model) == nil { pick(model: "") }
        if !newBranch && !options.branches.contains(branch) { branch = "" }
    }

    /// Picks the errand's model, which fixes its tool and the efforts to choose from; an effort its tool does not take
    /// is dropped.
    public func pick(model id: String) {
        model = id
        if !options.efforts(of: id).contains(effort) { effort = "" }
    }

    /// Whether the branch is typed: always for a new branch, and when the Mac listed none.
    public var typesBranch: Bool { newBranch || options.branches.isEmpty }

    /// What the errand sends beyond its words; nothing for a commission, which the cloud refuses options on.
    var errandOptions: CloudErrandOptions {
        guard kind == .errand else { return CloudErrandOptions() }
        return CloudErrandOptions(tool: options.model(model).flatMap { CloudTool(rawValue: $0.tool) }, model: model, effort: effort,
                                  branch: branch.trimmingCharacters(in: .whitespacesAndNewlines), newBranch: newBranch,
                                  mode: inChat ? .chat : .terminal)
    }

    private var errandTitle: String { kind == .errand ? name.trimmingCharacters(in: .whitespacesAndNewlines) : "" }

    /// The screen's title, in the Mac's words.
    public var title: String { kind == .commission ? "New commission" : "Quick errand" }

    /// What the text box asks for.
    public var prompt: String { kind == .commission ? "What should be done?" : "What should the agent do?" }

    /// What the kind means.
    public var explanation: String {
        kind == .commission ? "A master plans it with you, then builders build it." : "One agent starts on it straight away."
    }

    private var trimmedText: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    private var newBranchUnnamed: Bool {
        kind == .errand && newBranch && branch.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    /// Whether Start can be pressed.
    public var canStart: Bool {
        !busy && !trimmedText.isEmpty && choice.machine != nil && !newBranchUnnamed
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
            let sent = try await home.send(.workCreate(kind: kind, objective: objective, title: errandTitle, options: errandOptions), to: mac.machineID, in: repo, about: title)
            text = ""
            name = ""
            error = nil
            return sent
        } catch {
            self.error = CloudLink.text(error)
            return nil
        }
    }
}
