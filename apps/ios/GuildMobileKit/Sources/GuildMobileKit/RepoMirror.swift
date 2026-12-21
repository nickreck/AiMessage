import AgentKit
import Foundation

/// What the phone holds of one repo's records: the newest write of each, from the records pages
/// and the feed, which may overlap and arrive in any order.
public struct RepoMirror: Equatable, Sendable {
    public let repo: CloudRepo
    /// The highest record seq held: where the next page or feed carries on from.
    public private(set) var seq: Int64 = 0
    /// Every record by kind and id, deleted ones included, so an older write arriving late
    /// cannot bring a deleted record back.
    private var records: [Key: CloudRecord] = [:]
    /// The chat messages by session and index, for the chat pages.
    private var chats: [String: [Int: CloudChatMessage]] = [:]

    struct Key: Hashable {
        let kind: String
        let id: String
    }

    public init(repo: CloudRepo) { self.repo = repo }

    /// Takes record unless a newer write of it is held already. Returns whether it changed.
    @discardableResult
    public mutating func apply(_ record: CloudRecord) -> Bool {
        seq = max(seq, record.seq)
        let key = Key(kind: record.kind, id: record.id)
        if let held = records[key], held.seq >= record.seq { return false }
        records[key] = record
        if record.kind == CloudKind.chat { index(chat: record) }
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

    /// A session's messages in order.
    public func messages(_ sessionID: String) -> [CloudChatMessage] {
        (chats[sessionID] ?? [:]).sorted { $0.key < $1.key }.map(\.value)
    }

    /// Files a chat record under its session; its id is "<session>/<index>", which is all a
    /// deleted one still carries.
    private mutating func index(chat record: CloudRecord) {
        guard let slash = record.id.lastIndex(of: "/"), let index = Int(record.id[record.id.index(after: slash)...]) else {
            return
        }
        let session = String(record.id[..<slash])
        if case .chat(let message)? = record.body, !record.deleted {
            chats[session, default: [:]][index] = message
        } else {
            chats[session]?[index] = nil
        }
    }

    /// A record's body with who wrote it.
    public struct Item<Body: Equatable & Sendable>: Equatable, Sendable {
        public let record: CloudRecord
        public let body: Body
    }
}
