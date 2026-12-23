import AgentKit
import Foundation
import Observation

/// Compare Claude and Grok, as the Mac's: one prompt given to both agents, each on its own branch, in a repo, started
/// on one of the person's own Macs that syncs it. The phone starts both in chat, which it can follow, and each agent
/// uses its default model.
@MainActor
@Observable
public final class CompareModel {
    /// The repo and the Mac that runs both.
    public let choice: MacChoice
    /// The Mac's own choices; here only the branches are used.
    public let options: MachineOptionsModel
    /// What both agents work on.
    public var text = ""
    /// The branch both start from; empty takes the repo's default branch.
    public var branch = ""
    /// What to call the pair; empty lets the Mac name it from the prompt.
    public var name = ""
    /// Whether the compare is being sent.
    public private(set) var busy = false
    /// Why the compare was not started, or what the Mac said when it failed.
    public private(set) var error: String?

    @ObservationIgnored private let home: HomeModel
    @ObservationIgnored private let wait: @Sendable (Duration) async throws -> Void
    @ObservationIgnored private let pollEvery: Duration
    @ObservationIgnored private let pollLimit: Int

    /// repo is the one to start in, when it is one of the repos offered. options asks the Mac for its branches. wait is the pause between looks at the Mac's
    /// result, pollEvery long, at most pollLimit times.
    public init(home: HomeModel, repo: CloudRepo? = nil, options: MachineOptionsModel? = nil,
                wait: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
                pollEvery: Duration = .seconds(1), pollLimit: Int = 30) {
        self.home = home
        self.wait = wait
        self.pollEvery = pollEvery
        self.pollLimit = pollLimit
        choice = MacChoice(home: home, repo: repo)
        self.options = options ?? MachineOptionsModel(home: home)
    }

    /// Asks the chosen Mac for the repo's branches.
    public func loadOptions() async {
        await options.load(mac: choice.machine, repo: choice.repo)
        if !options.branches.contains(branch) { branch = "" }
    }

    private var trimmedText: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// Whether Start can be pressed.
    public var canStart: Bool { !busy && !trimmedText.isEmpty && choice.machine != nil }

    /// Asks the chosen Mac to start both errands and waits for it to say so. Returns the Claude errand to open; nil
    /// when nothing was started or the Mac has not answered yet (Home keeps following the command), with error saying
    /// why when it failed.
    public func start() async -> Destination? {
        guard canStart, let repo = choice.repo, let mac = choice.machine else { return nil }
        busy = true
        defer { busy = false }
        let action = CloudAction.workCompare(objective: trimmedText, title: name.trimmingCharacters(in: .whitespacesAndNewlines),
                                             branch: branch)
        do {
            let sent = try await home.send(action, to: mac.machineID, in: repo,
                                           about: "Compare Claude and Grok on \(mac.name.isEmpty ? "your Mac" : mac.name)")
            error = nil
            guard let result = try await result(of: sent.id) else { return nil }
            guard result.status == .done else {
                error = result.statusText
                return nil
            }
            text = ""
            name = ""
            return Self.claudeErrand(workID: result.workID, in: repo)
        } catch is CancellationError {
            return nil
        } catch {
            self.error = CloudLink.text(error)
            return nil
        }
    }

    /// The Claude errand a work.compare's work_id of "<claude id>,<grok id>" or "<claude id>" names. It mirrors AgentKit's
    /// CloudComparedSessions, and is replaced by it once its init is public.
    static func claudeErrand(workID: String, in repo: CloudRepo) -> Destination? {
        workID.split(separator: ",").first.map { .errand(repo: repo, id: String($0)) }
    }

    /// Looks at the command until the Mac ends it; nil when it has not by the last look.
    private func result(of id: String) async throws -> SentCommand? {
        for _ in 0..<pollLimit {
            if let ended = home.sent.first(where: { $0.id == id && $0.isFinished }) { return ended }
            try await wait(pollEvery)
        }
        return nil
    }
}
