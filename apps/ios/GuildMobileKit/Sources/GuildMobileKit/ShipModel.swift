import AgentKit
import Foundation
import Observation

/// The Ship sheet of an errand, as the Mac's: a commit message, the pull request's title and
/// body, and switches for commit, push, open a pull request and draft, sent to the Mac that runs
/// the errand. Draft with AI asks that Mac to write the title and body. The changes themselves
/// never leave the Mac, so the sheet shows no diff.
@MainActor
@Observable
public final class ShipModel: Identifiable {
    /// The repo of the errand shipped.
    public let repo: CloudRepo
    /// The errand shipped.
    public let sessionID: String
    /// What the errand is called, for the sheet's title and the list of sent commands.
    public let name: String
    /// The commit message; needed when commit is on.
    public var message = ""
    /// The pull request's title.
    public var title = ""
    /// The pull request's description.
    public var body = ""
    /// Commits the errand's changes.
    public var commit = true
    /// Pushes the errand's branch.
    public var push = true
    /// Opens a pull request for the branch.
    public var openPR = true
    /// Opens the pull request as a draft; only with openPR.
    public var draft = false
    /// True while the Mac is asked for the title and body.
    public private(set) var drafting = false
    /// True while the ship command is on its way to the cloud.
    public private(set) var shipping = false
    /// Why the last ship or Draft with AI didn't work, in plain words.
    public private(set) var error: String?

    /// What the sheet says in place of a diff.
    public static let changesNote = "The changes stay on your Mac; open them there to read them."

    @ObservationIgnored private let home: HomeModel
    @ObservationIgnored private let wait: @Sendable (Duration) async throws -> Void
    @ObservationIgnored private let pollEvery: Duration
    @ObservationIgnored private let pollLimit: Int

    /// wait is the pause between looks for the Mac's text, pollEvery long, at most pollLimit times.
    public init(repo: CloudRepo, sessionID: String, name: String, home: HomeModel,
                wait: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) },
                pollEvery: Duration = .seconds(2), pollLimit: Int = 90) {
        self.repo = repo
        self.sessionID = sessionID
        self.name = name
        self.home = home
        self.wait = wait
        self.pollEvery = pollEvery
        self.pollLimit = pollLimit
    }

    /// Why Ship can't go yet, in plain words; nil when it can.
    public var blockedReason: String? {
        if !commit && !push && !openPR { return "Turn on at least one of Commit, Push or Open pull request." }
        if commit && message.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
            return "Write a commit message, or turn off Commit."
        }
        return nil
    }

    /// Whether Ship can go now: nothing blocks it and nothing is on its way.
    public var canShip: Bool { blockedReason == nil && !shipping && !drafting }

    /// What Ship sends: the three switches always, the texts trimmed, draft only with a pull request.
    public var request: CloudShip {
        CloudShip(commit: commit, message: message.trimmingCharacters(in: .whitespacesAndNewlines), push: push,
                  openPR: openPR, title: title.trimmingCharacters(in: .whitespacesAndNewlines),
                  body: body.trimmingCharacters(in: .whitespacesAndNewlines), draft: openPR && draft)
    }

    /// Sends the ship command; true once the cloud has it.
    @discardableResult
    public func ship() async -> Bool {
        guard canShip else { return false }
        shipping = true
        defer { shipping = false }
        do {
            try await home.send(.sessionShip(request), to: sessionID, in: repo, about: "Ship \(name)")
            error = nil
            return true
        } catch {
            self.error = CloudLink.text(error)
            return false
        }
    }

    /// Asks the Mac to write the pull request's title and body, and fills them in from its
    /// reply; the commit message too, when it is empty, as on the Mac.
    public func draftWithAI() async {
        guard !drafting else { return }
        drafting = true
        defer { drafting = false }
        do {
            let command = try await home.send(.sessionShipText, to: sessionID, in: repo,
                                              about: "Draft the pull request text of \(name)")
            error = nil
            try take(try await reply(to: command.id))
        } catch is CancellationError {
            return
        } catch {
            self.error = CloudLink.text(error)
        }
    }

    /// Looks for the reply to command id until it comes or the command ends without one.
    private func reply(to id: String) async throws -> CloudReply {
        for _ in 0..<pollLimit {
            // Seen before the look, since the Mac writes its reply before it ends the command.
            let ended = home.sent.first { $0.id == id }.flatMap { $0.isFinished ? $0 : nil }
            if let reply = try await home.link.call({ try await $0.reply(id) }) { return reply }
            if let ended {
                throw DraftError(ended.status == .done ? "The Mac sent no text. Try again." : ended.statusText)
            }
            try await wait(pollEvery)
        }
        throw DraftError("The Mac didn't answer. Try again when it is online.")
    }

    private func take(_ reply: CloudReply) throws {
        guard reply.status == .ok, case .object(let text) = reply.body else {
            throw DraftError(reply.error.isEmpty ? "The Mac couldn't draft the text." : "The Mac couldn't draft the text: \(reply.error)")
        }
        if case .string(let drafted) = text["title"] { title = drafted }
        if case .string(let drafted) = text["body"] { body = drafted }
        if message.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { message = title }
    }

    private struct DraftError: LocalizedError {
        let errorDescription: String?
        init(_ text: String) { errorDescription = text }
    }
}
