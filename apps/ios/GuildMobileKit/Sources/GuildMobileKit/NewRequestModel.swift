import AgentKit
import Foundation
import Observation

/// The New screen: a commission (a master plans, builders build) or an errand (one agent, straight
/// away), in one of the Mac's projects.
@MainActor
@Observable
public final class NewRequestModel {
    public enum Kind: String, CaseIterable, Identifiable, Sendable {
        case commission, errand
        public var id: String { rawValue }
        public var title: String { self == .commission ? "Commission" : "Errand" }
    }

    /// What was started, for opening its page.
    public enum Started: Equatable, Sendable {
        case commission(String)
        case errand(String)
    }

    public struct Project: Identifiable, Equatable, Sendable {
        public let name: String
        public let title: String
        public var id: String { name }
    }

    public var kind = Kind.commission
    /// The chosen project's name; empty runs an errand outside any project.
    public var project = ""
    /// The commission's objective or the errand's prompt.
    public var text = ""
    public private(set) var projects: [Project] = []
    public private(set) var busy = false
    public private(set) var error: String?
    /// A warning the Mac wants confirmed before it starts (over budget, or the errand clashes
    /// with other work). Start again with confirmed set to go ahead.
    public private(set) var warning: String?

    @ObservationIgnored private let connection: MacConnection
    @ObservationIgnored private var autonomy = WorkPolicySet().defaultLevel

    public init(connection: MacConnection) {
        self.connection = connection
    }

    /// Whether Start can be pressed.
    public var canStart: Bool {
        !busy && !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && (kind == .errand || !project.isEmpty)
    }

    /// Fetches the projects, and the involvement level a new commission starts with.
    public func load() async {
        do {
            let repos = try await connection.json("GET", "/v1/repos").list("repos")
            let titles = ProjectNames.titles(from: repos)
            projects = repos.map { Project(name: $0.str("name"), title: ProjectNames.title($0.str("name"), titles: titles)) }
            if project.isEmpty, let first = projects.first { project = first.name }
            autonomy = WorkPolicySet(try await connection.json("GET", "/v1/work/policy")).defaultLevel
            error = nil
        } catch {
            self.error = connection.explain(error)
        }
    }

    /// Starts it. Returns nil when it did not start, with error or warning set.
    public func start(confirmed: Bool = false) async -> Started? {
        guard canStart else { return nil }
        busy = true
        defer { busy = false }
        warning = nil
        do {
            let started = try await kind == .commission ? startCommission(confirmed) : startErrand(confirmed)
            if started != nil { text = "" }
            error = nil
            return started
        } catch let failure as DaemonError where failure.status == 409 && !failure.payload.str("budget_warning").isEmpty {
            warning = failure.payload.str("budget_warning")
        } catch {
            self.error = connection.explain(error)
        }
        return nil
    }

    private var trimmedText: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

    private func startCommission(_ confirmed: Bool) async throws -> Started? {
        let body = WorkCreateBody.make(repo: project, objective: trimmedText, autonomy: autonomy, confirmBudget: confirmed)
        let page = try await connection.json("POST", "/v1/work", body)
        guard let detail = WorkDetail(page) else { throw DaemonError.connect("Your Mac didn't return the new commission.") }
        return .commission(detail.work.id)
    }

    /// Checks first, as the Mac does, whether the errand would clash with other work or go over
    /// budget, and asks before starting it then.
    private func startErrand(_ confirmed: Bool) async throws -> Started? {
        let request = errandRequest(confirmed)
        if !confirmed {
            let check = try await connection.json("POST", "/v1/sessions/preflight", request)
            let concerns = check.strings("conflicts") + [check.str("budget_warning")].filter { !$0.isEmpty }
            if !concerns.isEmpty {
                warning = concerns.joined(separator: "\n")
                return nil
            }
        }
        let row = try await connection.json("POST", "/v1/sessions", request)
        return .errand(row.str("id"))
    }

    /// The errand as the Mac's own New menu sends it, as a chat: the phone has no terminal.
    func errandRequest(_ confirmed: Bool) -> JSON {
        ["repo": project, "prompt": trimmedText, "name": "", "model": "", "tool": "", "effort": "", "base": "",
         "branch": "", "new_branch": true, "no_repo": project.isEmpty, "mode": "chat", "role": "",
         "confirm_budget": confirmed]
    }
}
