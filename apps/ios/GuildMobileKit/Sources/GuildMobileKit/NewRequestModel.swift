import AgentKit
import Foundation
import Observation

/// The New screen: a commission (a master plans, builders build) or an errand (one agent,
/// straight away), in a repo, started on one of the person's own Macs that syncs it. Work never
/// starts on someone else's Mac.
@MainActor
@Observable
public final class NewRequestModel {
    public var kind = CloudWorkKind.commission
    /// The chosen repo; choosing another picks the first of its Macs.
    public var repo: CloudRepo? {
        didSet { if oldValue != repo { machineID = machines.first?.machineID ?? "" } }
    }
    /// The chosen Mac.
    public var machineID = ""
    /// The commission's objective or the errand's prompt.
    public var text = ""
    public private(set) var busy = false
    public private(set) var error: String?

    @ObservationIgnored private let home: HomeModel

    /// repo is the one to start in, when it is one of the repos offered.
    public init(home: HomeModel, repo: CloudRepo? = nil) {
        self.home = home
        let offered = Self.repos(home.machines)
        self.repo = repo.flatMap { offered.contains($0) ? $0 : nil } ?? offered.first
        machineID = self.repo.flatMap { home.machines(syncing: $0).first?.machineID } ?? ""
    }

    /// The repos one of the person's Macs syncs: the only ones New can start work in.
    public var repos: [CloudRepo] { Self.repos(home.machines) }

    /// The person's Macs that sync the chosen repo.
    public var machines: [CloudMachine] { repo.map(home.machines(syncing:)) ?? [] }

    private static func repos(_ machines: [CloudMachine]) -> [CloudRepo] { Set(machines.flatMap(\.repos)).sorted() }

    private var trimmedText: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// Whether Start can be pressed.
    public var canStart: Bool {
        !busy && !trimmedText.isEmpty && machines.contains { $0.machineID == machineID }
    }

    /// Asks the chosen Mac to start it. Returns the command, which Home follows until the Mac
    /// answers; nil when it was not sent, with error saying why.
    public func start() async -> SentCommand? {
        guard canStart, let repo, let mac = machines.first(where: { $0.machineID == machineID }) else { return nil }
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
