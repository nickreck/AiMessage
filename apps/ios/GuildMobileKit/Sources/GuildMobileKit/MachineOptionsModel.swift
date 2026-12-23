import AgentKit
import Foundation
import Observation

/// The choices of a Mac's new-errand form, asked of the Mac itself: its models, the efforts of each tool and a repo's
/// branches. They come back privately through the reply space. Answers are kept per Mac and repo, so going back and
/// forth between them asks once. While the Mac has not answered, or can't, the lists are empty and the forms offer the
/// Mac's defaults.
@MainActor
@Observable
public final class MachineOptionsModel {
    /// Where the options of the Mac and repo asked about last stand.
    public enum State: Equatable {
        case idle
        case loading
        case loaded
        /// Why the Mac gave none, in plain words.
        case failed(String)
    }

    /// Where the last ask stands.
    public private(set) var state = State.idle
    /// The options of the Mac and repo asked about last; empty until they are loaded.
    public private(set) var options: CloudMachineOptions? {
        didSet { models = Self.ordered(options?.models ?? []) }
    }
    /// The Mac's models, Claude's first, then Grok's, then the rest, each tool in the Mac's order.
    public private(set) var models: [CloudModel] = []

    /// A Mac and a repo, which the options belong to.
    private struct Key: Hashable {
        let machineID: String
        let repo: CloudRepo
    }

    @ObservationIgnored private var cache: [Key: CloudMachineOptions] = [:]
    /// The newest ask, so an older one that ends later changes nothing.
    @ObservationIgnored private var asking = UUID()
    @ObservationIgnored private let home: HomeModel
    @ObservationIgnored private let wait: @Sendable (Duration) async throws -> Void
    @ObservationIgnored private let pollEvery: Duration
    @ObservationIgnored private let pollLimit: Int

    /// wait is the pause between looks for the Mac's answer, pollEvery long, at most pollLimit times.
    public init(home: HomeModel,
                wait: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
                pollEvery: Duration = .seconds(1), pollLimit: Int = 20) {
        self.home = home
        self.wait = wait
        self.pollEvery = pollEvery
        self.pollLimit = pollLimit
    }

    /// Loads the options of mac for repo: from what is kept, or by asking the Mac. A failure is shown as state and
    /// leaves the options empty; it is not kept, so asking again tries again.
    public func load(mac: CloudMachine?, repo: CloudRepo?) async {
        let token = UUID()
        asking = token
        options = nil
        guard let mac, let repo else {
            state = .idle
            return
        }
        let key = Key(machineID: mac.machineID, repo: repo)
        if let kept = cache[key] {
            options = kept
            state = .loaded
            return
        }
        state = .loading
        do {
            let found = try await fetch(from: mac, for: repo)
            guard asking == token else { return }
            cache[key] = found
            options = found
            state = .loaded
        } catch is CancellationError {
            if asking == token { state = .idle }
        } catch {
            guard asking == token else { return }
            state = .failed(CloudLink.text(error))
        }
    }

    private func fetch(from mac: CloudMachine, for repo: CloudRepo) async throws -> CloudMachineOptions {
        let name = mac.name.isEmpty ? "your Mac" : mac.name
        let command = try await home.send(.machineOptions(repo: repo), to: mac.machineID, in: repo, about: "Ask \(name) for its choices")
        for _ in 0..<pollLimit {
            // Seen before the look, since the Mac writes its reply before it ends the command.
            let ended = home.sent.first { $0.id == command.id }.flatMap { $0.isFinished ? $0 : nil }
            if let reply = try await home.link.call({ try await $0.reply(command.id) }) {
                guard let found = try CloudMachineOptions(reply) else {
                    throw OptionsError(reply.error.isEmpty ? "\(name) could not list its choices." : "\(name) could not list its choices: \(reply.error)")
                }
                return found
            }
            if let ended { throw OptionsError(ended.status == .done ? "\(name) sent no choices." : ended.statusText) }
            try await wait(pollEvery)
        }
        throw OptionsError("\(name) didn't answer.")
    }

    private struct OptionsError: LocalizedError {
        let errorDescription: String?
        init(_ text: String) { errorDescription = text }
    }

    // MARK: What the forms offer

    private static func ordered(_ models: [CloudModel]) -> [CloudModel] {
        let rank = { (model: CloudModel) in ["claude": 0, "grok": 1][model.tool] ?? 2 }
        return models.enumerated()
            .sorted { rank($0.element) != rank($1.element) ? rank($0.element) < rank($1.element) : $0.offset < $1.offset }
            .map(\.element)
    }

    /// The model with this id; nil for "" (the Mac's default) or one the Mac does not list.
    public func model(_ id: String) -> CloudModel? { models.first { $0.id == id } }

    /// The Mac's models of one tool, in the Mac's order.
    public func models(of tool: CloudTool) -> [CloudModel] { models.filter { $0.tool == tool.rawValue } }

    /// The efforts a tool accepts, in the Mac's order.
    public func efforts(for tool: CloudTool) -> [String] { options?.efforts[tool.rawValue] ?? [] }

    /// The efforts the model's tool accepts, in the Mac's order; none for the Mac's default model.
    public func efforts(of modelID: String) -> [String] {
        model(modelID).flatMap { options?.efforts[$0.tool] } ?? []
    }

    /// The Mac's branches of the repo; empty when it listed none.
    public var branches: [String] { options?.branches ?? [] }

    /// What a model is called in a list: its tool and its name.
    public static func label(_ model: CloudModel) -> String {
        let name = model.name.isEmpty ? model.id : model.name
        return model.tool.isEmpty ? name : "\(toolName(model.tool)) · \(name)"
    }

    /// An effort in the Mac's words.
    public static func effortLabel(_ effort: String) -> String {
        effort == "xhigh" ? "Extra high" : effort.prefix(1).uppercased() + effort.dropFirst()
    }

    private static func toolName(_ tool: String) -> String {
        switch tool {
        case "claude": return "Claude"
        case "grok": return "Grok"
        default: return tool
        }
    }
}
