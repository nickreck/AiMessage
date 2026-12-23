import AgentKit
import Foundation

/// A memory record of a followed repo, as Memory lists it.
public struct MemoryEntry: Identifiable, Equatable, Sendable {
    /// The repo whose Macs share it.
    public let repo: CloudRepo
    /// The record, as a Mac last shared it.
    public let memory: CloudMemory

    /// The repo, label and key, which name one record.
    public var id: String { "\(repo.slug)/\(memory.label)/\(memory.key)" }
}

/// Memory, read-only: the project memory (decisions, lessons, preferences and the like) the Macs
/// share for every repo followed, newest first, narrowed by a search.
@MainActor
public struct MemoryModel {
    /// The words the list is narrowed to; every word must be in the name, summary or aliases.
    public var query = ""

    /// The statuses the Mac's memory search shows; superseded and flagged records are left out.
    static let shownStatuses: Set<String> = ["active", "abandoned"]

    private let home: HomeModel

    public init(home: HomeModel) { self.home = home }

    /// The records of every repo followed that match the query, the last changed first.
    public var entries: [MemoryEntry] {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        return home.mirrors.values
            .flatMap { mirror in mirror.memories.map { MemoryEntry(repo: mirror.repo, memory: $0.body) } }
            .filter { Self.shownStatuses.contains($0.memory.status) }
            .filter { entry in
                let text = Self.searchText(entry.memory)
                return words.allSatisfy { text.contains($0) }
            }
            .sorted { a, b in
                let (at, bt) = (Self.changed(a), Self.changed(b))
                return at != bt ? at > bt : a.id < b.id
            }
    }

    /// The line under a record's summary: who recorded it, when it last changed, and its repo.
    public func subtitle(_ entry: MemoryEntry, now: Date = Date()) -> String {
        let when = entry.memory.updatedAt ?? entry.memory.createdAt
        return [entry.memory.login, when.map { RequestList.relativeTime($0, now: now) } ?? "", entry.repo.slug]
            .filter { !$0.isEmpty }.joined(separator: " · ")
    }

    private static func changed(_ entry: MemoryEntry) -> Date {
        entry.memory.updatedAt ?? entry.memory.createdAt ?? .distantPast
    }

    private static func searchText(_ memory: CloudMemory) -> String {
        ([memory.name, memory.summary] + memory.aliases).joined(separator: " ").lowercased()
    }
}
