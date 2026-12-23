import AgentKit
import Foundation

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
/// with Reopen. The Macs share the newest closed errands of each repo.
@MainActor
public struct HistoryModel {
    /// The words the list is narrowed to; every word must be in the name, repo, branch or model.
    public var query = ""
    /// How much technical detail the rows show: branch and model are for engineers.
    public let audience: UserAudience

    private let home: HomeModel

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
