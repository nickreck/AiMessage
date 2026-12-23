import AgentKit
import Foundation
import Observation

/// Which of the person's own Macs, for which repo: the repos one of their Macs syncs, and one of
/// the Macs that syncs the chosen repo. New work and new to-dos never go to someone else's Mac.
@MainActor
@Observable
public final class MacChoice {
    /// The chosen repo; choosing another picks the first of its Macs.
    public var repo: CloudRepo? {
        didSet { if oldValue != repo { machineID = machines.first?.machineID ?? "" } }
    }
    /// The chosen Mac's id.
    public var machineID = ""

    @ObservationIgnored private let home: HomeModel

    /// repo is the one to start with, when it is one of the repos offered.
    public init(home: HomeModel, repo: CloudRepo? = nil) {
        self.home = home
        let offered = Self.repos(home.machines)
        self.repo = repo.flatMap { offered.contains($0) ? $0 : nil } ?? offered.first
        machineID = self.repo.flatMap { home.machines(syncing: $0).first?.machineID } ?? ""
    }

    /// The repos one of the person's Macs syncs: the only ones offered.
    public var repos: [CloudRepo] { Self.repos(home.machines) }

    /// The person's Macs that sync the chosen repo.
    public var machines: [CloudMachine] { repo.map(home.machines(syncing:)) ?? [] }

    /// The chosen Mac, while it syncs the chosen repo; nil otherwise.
    public var machine: CloudMachine? { machines.first { $0.machineID == machineID } }

    private static func repos(_ machines: [CloudMachine]) -> [CloudRepo] { Set(machines.flatMap(\.repos)).sorted() }
}
