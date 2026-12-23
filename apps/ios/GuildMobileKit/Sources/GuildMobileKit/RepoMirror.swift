import AgentKit
import Foundation

/// What the phone holds of one repo's records: the newest write of each, from the records pages
/// and the feed, which may overlap and arrive in any order.
public struct RepoMirror: Equatable, Sendable {
    public let repo: CloudRepo
    /// The highest record seq held: where the next page or feed carries on from.
    public private(set) var seq: Int64 = 0
    /// Every record but chat messages by kind and id, deleted ones included, so an older write
    /// arriving late cannot bring a deleted record back.
    private var records: [Key: CloudRecord] = [:]
    /// The newest chat messages of each session, for the chat pages.
    private var chats: [String: ChatWindow] = [:]

    /// The most chat messages held per session: a long errand has thousands, and the phone
    /// shows the end of the conversation.
    public static let chatLimitPerSession = 200

    struct Key: Hashable {
        let kind: String
        let id: String
    }

    public init(repo: CloudRepo) { self.repo = repo }

    /// Takes record unless a newer write of it is held already. Returns whether it changed.
    @discardableResult
    public mutating func apply(_ record: CloudRecord) -> Bool {
        seq = max(seq, record.seq)
        if record.kind == CloudKind.chat { return file(chat: record) }
        let key = Key(kind: record.kind, id: record.id)
        if let held = records[key], held.seq >= record.seq { return false }
        records[key] = record
        return true
    }

    /// The live (not deleted) bodies of every commission.
    public var works: [Item<CloudWork>] {
        records.values.compactMap { record in
            guard case .work(let work)? = record.body, !record.deleted else { return nil }
            return Item(record: record, body: work)
        }
    }

    /// The live bodies of every session.
    public var sessions: [Item<CloudSession>] {
        records.values.compactMap { record in
            guard case .session(let session)? = record.body, !record.deleted else { return nil }
            return Item(record: record, body: session)
        }
    }

    /// The live bodies of every to-do.
    public var todos: [Item<CloudTodo>] {
        records.values.compactMap { record in
            guard case .todo(let todo)? = record.body, !record.deleted else { return nil }
            return Item(record: record, body: todo)
        }
    }

    /// The live bodies of every memory record.
    public var memories: [Item<CloudMemory>] {
        records.values.compactMap { record in
            guard case .memory(let memory)? = record.body, !record.deleted else { return nil }
            return Item(record: record, body: memory)
        }
    }

    public func work(_ id: String) -> Item<CloudWork>? {
        guard let record = records[Key(kind: CloudKind.work, id: id)], case .work(let work)? = record.body,
              !record.deleted
        else { return nil }
        return Item(record: record, body: work)
    }

    public func session(_ id: String) -> Item<CloudSession>? {
        guard let record = records[Key(kind: CloudKind.session, id: id)], case .session(let session)? = record.body,
              !record.deleted
        else { return nil }
        return Item(record: record, body: session)
    }

    public func todo(_ id: String) -> Item<CloudTodo>? {
        guard let record = records[Key(kind: CloudKind.todo, id: id)], case .todo(let todo)? = record.body,
              !record.deleted
        else { return nil }
        return Item(record: record, body: todo)
    }

    /// A session's messages in order.
    public func messages(_ sessionID: String) -> [CloudChatMessage] {
        chats[sessionID]?.messages ?? []
    }

    /// Files a chat record under its session; its id is "<session>/<index>", which is all a
    /// deleted one still carries. Returns whether it changed what is held.
    private mutating func file(chat record: CloudRecord) -> Bool {
        guard let slash = record.id.lastIndex(of: "/"), let index = Int(record.id[record.id.index(after: slash)...]) else {
            return false
        }
        var message: CloudChatMessage?
        if case .chat(let body)? = record.body, !record.deleted { message = body }
        return chats[String(record.id[..<slash]), default: ChatWindow()].apply(index: index, seq: record.seq, message: message)
    }

    /// A session's newest chat messages by index, deleted ones included as nil, and the lowest
    /// index still held once older ones were let go: those stay gone, even written again late.
    private struct ChatWindow: Equatable, Sendable {
        struct Entry: Equatable, Sendable {
            let seq: Int64
            let message: CloudChatMessage?
        }

        private(set) var entries: [Int: Entry] = [:]
        private var lowestKept = Int.min

        var messages: [CloudChatMessage] { entries.sorted { $0.key < $1.key }.compactMap(\.value.message) }

        mutating func apply(index: Int, seq: Int64, message: CloudChatMessage?) -> Bool {
            guard index >= lowestKept else { return false }
            if let held = entries[index], held.seq >= seq { return false }
            entries[index] = Entry(seq: seq, message: message)
            let excess = entries.count - RepoMirror.chatLimitPerSession
            if excess > 0 {
                let oldest = entries.keys.sorted()
                oldest.prefix(excess).forEach { entries[$0] = nil }
                lowestKept = oldest[excess]
            }
            return entries[index] != nil
        }
    }

    /// A record's body with who wrote it.
    public struct Item<Body: Equatable & Sendable>: Equatable, Sendable {
        public let record: CloudRecord
        public let body: Body
    }
}
