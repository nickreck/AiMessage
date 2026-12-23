import AgentKit
import Foundation
import Observation

/// A closed errand, as History lists it.
public struct HistoryEntry: Identifiable, Equatable, Sendable {
    /// The repo whose Mac shares it.
    public let repo: CloudRepo
    /// The errand, as its Mac last shared it.
    public let session: CloudSession

    /// The repo and session id, since two repos may share a session id.
    public var id: String { "\(repo.slug)/\(session.id)" }
    /// The page it opens: the errand, read-only, with Reopen.
    public var destination: Destination { .errand(repo: repo, id: session.id) }
    /// What the errand is called, as the chat page names it.
    public var name: String { ChatModel.errandName(session) }
}

/// History, as the Mac's: the errands that were closed, newest first, each opening read-only
/// with Reopen, or forgotten for good once the Mac that has it agrees. The Macs share the newest closed errands of each
/// repo.
@MainActor
@Observable
public final class HistoryModel {
    /// The words the list is narrowed to; every word must be in the name, repo, branch or model.
    public var query = ""
    /// How much technical detail the rows show: branch and model are for engineers.
    public let audience: UserAudience
    /// Why the last Forget could not be sent, in plain words; nil when it went.
    public private(set) var error: String?

    @ObservationIgnored private let home: HomeModel

    public init(home: HomeModel, audience: UserAudience = .engineer) {
        self.home = home
        self.audience = audience
    }

    /// The closed errands of every repo followed that match the query, the last closed first.
    /// A commission's agents are left out: they close with their commission.
    public var entries: [HistoryEntry] {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        return home.mirrors.values
            .flatMap { mirror in mirror.sessions.map { HistoryEntry(repo: mirror.repo, session: $0.body) } }
            .filter { $0.session.closed && $0.session.workID.isEmpty }
            .filter { entry in
                let text = Self.searchText(entry)
                return words.allSatisfy { text.contains($0) }
            }
            .sorted { a, b in
                let (at, bt) = (a.session.updatedAt ?? .distantPast, b.session.updatedAt ?? .distantPast)
                return at != bt ? at > bt : a.id < b.id
            }
    }

    /// The line under an entry's name: its repo, for engineers its branch and model, and the day
    /// it was closed.
    public func subtitle(_ entry: HistoryEntry) -> String {
        var parts = [entry.repo.slug]
        if audience != .domainExpert { parts += [entry.session.branch, entry.session.model] }
        if let day = entry.session.updatedAt { parts.append(Self.day.string(from: day)) }
        return parts.filter { !$0.isEmpty }.joined(separator: " · ")
    }

    /// What the Forget confirmation asks, as the Mac's History does.
    public func forgetQuestion(_ entry: HistoryEntry) -> String { "Forget \u{201C}\(entry.name)\u{201D}?" }

    /// What Forget tells the person before it is sent.
    public static let forgetWarning = "It disappears from history. Its worktree and branch are not touched."

    /// Asks the Mac that has the errand to forget it. The row stays until the Mac has, and leaves on every device then.
    @discardableResult
    public func forget(_ entry: HistoryEntry) async -> Bool {
        do {
            try await home.send(.sessionForget, to: entry.session.id, in: entry.repo, about: "Forget \(entry.name)")
            error = nil
            return true
        } catch {
            self.error = CloudLink.text(error)
            return false
        }
    }

    /// What the Mac said to the newest Forget of each errand it did not forget, such as that the errand is still open,
    /// by entry id. One pass over the sent commands, newest first; an errand whose Forget waits or is done has none.
    public func forgetRefusals() -> [String: String] {
        var newest: Set<String> = []
        var refusals: [String: String] = [:]
        for command in home.sent where command.action == .sessionForget {
            let id = "\(command.repo.slug)/\(command.targetID)"
            guard newest.insert(id).inserted, [.rejected, .failed].contains(command.status) else { continue }
            refusals[id] = command.statusText
        }
        return refusals
    }

    private static func searchText(_ entry: HistoryEntry) -> String {
        [entry.name, entry.repo.slug, entry.session.branch, entry.session.model].joined(separator: " ").lowercased()
    }

    private static let day: DateFormatter = {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = TimeZone(identifier: "UTC")
        formatter.dateFormat = "yyyy-MM-dd"
        return formatter
    }()
}
