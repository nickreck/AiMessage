import Foundation

// Version 1 of the Guild cloud contract as the apps read it: the Swift side of the Go package
// internal/cloud/wire. Decoding is lenient where Go leaves fields out (omitempty, nil slices) and
// strict about types: a field of the wrong type fails.

/// A GitHub repo as the cloud keys it: "owner/repo", lowercased.
public struct CloudRepo: Hashable, Comparable, Codable, Sendable, CustomStringConvertible {
    public let slug: String

    /// The repo text names, or nil when it is not owner/repo with GitHub's characters.
    public init?(_ text: String) {
        let parts = text.lowercased().split(separator: "/", omittingEmptySubsequences: false).map(String.init)
        guard parts.count == 2,
              Self.valid(parts[0], max: 39), !parts[0].hasPrefix("."),
              Self.valid(parts[1], max: 100), parts[1] != ".", parts[1] != ".."
        else { return nil }
        slug = parts.joined(separator: "/")
    }

    public var owner: String { String(slug.prefix { $0 != "/" }) }
    public var name: String { String(slug.drop { $0 != "/" }.dropFirst()) }
    public var description: String { slug }

    public static func < (a: CloudRepo, b: CloudRepo) -> Bool { a.slug < b.slug }

    public init(from decoder: Decoder) throws {
        let text = try decoder.singleValueContainer().decode(String.self)
        guard let repo = CloudRepo(text) else {
            throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath, debugDescription: "\(text) is not owner/repo"))
        }
        self = repo
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        try c.encode(slug)
    }

    /// 1...max of the characters GitHub allows in owner and repo names, lowercased.
    private static func valid(_ s: String, max: Int) -> Bool {
        !s.isEmpty && s.utf8.count <= max && s.unicodeScalars.allSatisfy {
            ("a"..."z").contains($0) || ("0"..."9").contains($0) || $0 == "-" || $0 == "_" || $0 == "."
        }
    }
}

/// Any JSON value, for the parts of a record the apps pass along without reading. Numbers are
/// Doubles, so an integer beyond 2^53 loses precision; nothing the apps act on is kept this way.
public enum JSONValue: Codable, Equatable, Sendable {
    case null
    case bool(Bool)
    case number(Double)
    case string(String)
    case array([JSONValue])
    case object([String: JSONValue])

    public init(from decoder: Decoder) throws {
        let c = try decoder.singleValueContainer()
        if c.decodeNil() { self = .null }
        else if let b = try? c.decode(Bool.self) { self = .bool(b) }
        else if let n = try? c.decode(Double.self) { self = .number(n) }
        else if let s = try? c.decode(String.self) { self = .string(s) }
        else if let a = try? c.decode([JSONValue].self) { self = .array(a) }
        else { self = .object(try c.decode([String: JSONValue].self)) }
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.singleValueContainer()
        switch self {
        case .null: try c.encodeNil()
        case .bool(let b): try c.encode(b)
        case .number(let n): try c.encode(n)
        case .string(let s): try c.encode(s)
        case .array(let a): try c.encode(a)
        case .object(let o): try c.encode(o)
        }
    }
}

// MARK: Accounts and machines

/// GET /v1/me: the signed-in GitHub account.
public struct CloudMe: Decodable, Equatable, Sendable {
    public let login: String
    public let id: Int64
}

/// One of the signed-in person's Macs, as GET /v1/machines lists them.
public struct CloudMachine: Decodable, Equatable, Sendable, Identifiable {
    public let machineID: String
    public let name: String
    /// The repos the Mac syncs.
    public let repos: [CloudRepo]
    public let lastSeenAt: Date?

    public var id: String { machineID }

    enum CodingKeys: String, CodingKey {
        case name, repos
        case machineID = "machine_id"
        case lastSeenAt = "last_seen_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        machineID = try c.decode(String.self, forKey: .machineID)
        name = try c.lenient(.name, "")
        repos = try c.lenient(.repos, [])
        lastSeenAt = try c.time(.lastSeenAt)
    }
}

// MARK: Records

/// The record kinds. Only the Mac that first wrote a work, session, chat or todo record changes
/// it; memory and repo settings are shared, the newest write winning.
public enum CloudKind {
    public static let work = "work"
    public static let session = "session"
    public static let chat = "chat"
    public static let todo = "todo"
    public static let memory = "memory"
    public static let repoSettings = "repo_settings"
    /// The kind of a command addressed to a Mac rather than a record.
    public static let machine = "machine"
}

/// A stored record, as GET /v1/repos/{o}/{r}/records returns it and the feed streams it.
public struct CloudRecord: Decodable, Equatable, Sendable {
    public let kind: String
    public let id: String
    /// The Mac that wrote it, and its owner's GitHub login.
    public let machineID: String
    public let login: String
    public let version: Int64
    public let deleted: Bool
    /// The repo's sequence number of the write, and the feed's event id.
    public let seq: Int64
    public let updatedAt: Date?
    /// The snapshot; nil for a deleted record.
    public let body: CloudRecordBody?

    enum CodingKeys: String, CodingKey {
        case kind, id, login, version, deleted, seq, body
        case machineID = "machine_id"
        case updatedAt = "updated_at"
    }

    /// The envelope is strict: kind, id, version and seq must be there, and nothing may have the
    /// wrong type. The body is not: one that does not decode is kept as undecodable, so a page
    /// or the feed's cursor still moves past it.
    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        kind = try c.decode(String.self, forKey: .kind)
        id = try c.decode(String.self, forKey: .id)
        machineID = try c.lenient(.machineID, "")
        login = try c.lenient(.login, "")
        version = try c.decode(Int64.self, forKey: .version)
        deleted = try c.lenient(.deleted, false)
        seq = try c.decode(Int64.self, forKey: .seq)
        updatedAt = try c.time(.updatedAt)
        guard try c.contains(.body) && !c.decodeNil(forKey: .body) else {
            body = nil
            return
        }
        do {
            body = try CloudRecordBody(kind: kind, from: c.superDecoder(forKey: .body))
        } catch let error as DecodingError {
            body = .undecodable(reason: error.reason)
        }
    }
}

/// A record's snapshot, by kind.
public enum CloudRecordBody: Equatable, Sendable {
    case work(CloudWork)
    case session(CloudSession)
    case chat(CloudChatMessage)
    case todo(CloudTodo)
    case memory(CloudMemory)
    case repoSettings(CloudRepoSettings)
    /// A kind this version of the app does not know.
    case other
    /// A body of a known kind that does not fit its shape, with why.
    case undecodable(reason: String)

    init(kind: String, from decoder: Decoder) throws {
        switch kind {
        case CloudKind.work: self = .work(try CloudWork(from: decoder))
        case CloudKind.session: self = .session(try CloudSession(from: decoder))
        case CloudKind.chat: self = .chat(try CloudChatMessage(from: decoder))
        case CloudKind.todo: self = .todo(try CloudTodo(from: decoder))
        case CloudKind.memory: self = .memory(try CloudMemory(from: decoder))
        case CloudKind.repoSettings: self = .repoSettings(try CloudRepoSettings(from: decoder))
        default: self = .other
        }
    }
}

/// GET /v1/repos/{o}/{r}/records: the records written after the asked seq, in seq order. Next is
/// the seq to ask after for the next page; a page shorter than the limit is the last.
public struct CloudRecordPage: Decodable, Equatable, Sendable {
    public let records: [CloudRecord]
    public let next: Int64

    enum CodingKeys: String, CodingKey { case records, next }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        records = try c.lenient(.records, [])
        next = try c.lenient(.next, 0)
    }
}

/// A commission or errand, as the Mac running it last saw it.
public struct CloudWork: Decodable, Equatable, Sendable {
    public let id: String
    public let title: String
    public let objective: String
    public let repoSlug: String
    /// "commission" or "errand".
    public let kind: String
    public let phase: String
    public let status: String
    public let spendUSD: Double
    public let autonomy: Int
    /// The latest plan; nil before there is one.
    public let plan: CloudPlan?
    /// The questions still open.
    public let questions: [CloudQuestion]
    /// The last 50 entries, oldest first.
    public let entries: [CloudWorkEntry]
    public let updatedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, title, objective, kind, phase, status, autonomy, plan, questions, entries
        case repoSlug = "repo_slug"
        case spendUSD = "spend_usd"
        case updatedAt = "updated_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.lenient(.title, "")
        objective = try c.lenient(.objective, "")
        repoSlug = try c.lenient(.repoSlug, "")
        kind = try c.lenient(.kind, "")
        phase = try c.lenient(.phase, "")
        status = try c.lenient(.status, "")
        spendUSD = try c.lenient(.spendUSD, 0)
        autonomy = try c.lenient(.autonomy, 0)
        plan = try c.decodeIfPresent(CloudPlan.self, forKey: .plan)
        questions = try c.lenient(.questions, [])
        entries = try c.lenient(.entries, [])
        updatedAt = try c.time(.updatedAt)
    }
}

/// A version of a work item's plan.
public struct CloudPlan: Decodable, Equatable, Sendable {
    public let version: Int
    public let body: String

    enum CodingKeys: String, CodingKey { case version, body }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decode(Int.self, forKey: .version)
        body = try c.lenient(.body, "")
    }
}

/// An open question of a work item; entry is what a work.answer command names.
public struct CloudQuestion: Decodable, Equatable, Sendable {
    public let entry: Int64
    public let text: String
    public let context: String
    public let options: [String]
    public let questionClass: String

    enum CodingKeys: String, CodingKey {
        case entry, text, context, options
        case questionClass = "class"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        entry = try c.decode(Int64.self, forKey: .entry)
        text = try c.lenient(.text, "")
        context = try c.lenient(.context, "")
        options = try c.lenient(.options, [])
        questionClass = try c.lenient(.questionClass, "")
    }
}

/// One entry of a work item's log.
public struct CloudWorkEntry: Decodable, Equatable, Sendable {
    public let id: Int64
    public let at: Date?
    public let kind: String
    public let fromRole: String
    public let toRole: String
    public let title: String
    public let entryClass: String
    public let body: String

    enum CodingKeys: String, CodingKey {
        case id, at, kind, title, body
        case fromRole = "from_role"
        case toRole = "to_role"
        case entryClass = "class"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(Int64.self, forKey: .id)
        at = try c.time(.at)
        kind = try c.lenient(.kind, "")
        fromRole = try c.lenient(.fromRole, "")
        toRole = try c.lenient(.toRole, "")
        title = try c.lenient(.title, "")
        entryClass = try c.lenient(.entryClass, "")
        body = try c.lenient(.body, "")
    }
}

/// A session's name and state; its messages are chat records.
public struct CloudSession: Decodable, Equatable, Sendable {
    public let id: String
    public let name: String
    public let status: String
    public let agent: String
    public let model: String
    /// The work item the session belongs to, if any.
    public let workID: String
    public let updatedAt: Date?
    /// The tool calls the session waits on, each answered with allow or deny (a chat.permission
    /// command). A question to the person (Claude's AskUserQuestion) is never listed: it is
    /// answered on the Mac running the session.
    public let pendingPermissions: [CloudPermission]

    enum CodingKeys: String, CodingKey {
        case id, name, status, agent, model
        case workID = "work_id"
        case updatedAt = "updated_at"
        case pendingPermissions = "pending_permissions"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.lenient(.name, "")
        status = try c.lenient(.status, "")
        agent = try c.lenient(.agent, "")
        model = try c.lenient(.model, "")
        workID = try c.lenient(.workID, "")
        updatedAt = try c.time(.updatedAt)
        pendingPermissions = try c.lenient(.pendingPermissions, [])
    }
}

/// A tool call a session waits on: which tool, and what it would do, cleaned of secrets and
/// local folders on the Mac that sent it. Its input is never sent.
public struct CloudPermission: Decodable, Equatable, Sendable, Identifiable {
    /// What a chat.permission command names.
    public let id: String
    public let tool: String
    public let summary: String

    enum CodingKeys: String, CodingKey { case id, tool, summary }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        tool = try c.lenient(.tool, "")
        summary = try c.lenient(.summary, "")
    }
}

/// One message of a session's chat; its record id is "<session>/<index>".
public struct CloudChatMessage: Decodable, Equatable, Sendable {
    public let sessionID: String
    /// The message's place in the session, from 0.
    public let index: Int
    public let role: String
    public let at: Date?
    public let parts: [CloudChatPart]

    enum CodingKeys: String, CodingKey {
        case index, role, at, parts
        case sessionID = "session_id"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        sessionID = try c.decode(String.self, forKey: .sessionID)
        index = try c.decode(Int.self, forKey: .index)
        role = try c.lenient(.role, "")
        at = try c.time(.at)
        parts = try c.lenient(.parts, [])
    }
}

/// A part of a chat message. Thinking and tool parts arrive as text; an image or file arrives
/// as its name only.
public enum CloudChatPart: Decodable, Equatable, Sendable {
    case text(String)
    case attachment(name: String)
    /// A part type this version of the app does not know.
    case other(type: String)

    enum CodingKeys: String, CodingKey { case type, text, name }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        switch try c.decode(String.self, forKey: .type) {
        case "text": self = .text(try c.lenient(.text, ""))
        case "attachment": self = .attachment(name: try c.lenient(.name, ""))
        case let type: self = .other(type: type)
        }
    }
}

/// A todo.
public struct CloudTodo: Decodable, Equatable, Sendable {
    public let id: String
    public let title: String
    public let notes: String
    public let done: Bool
    public let workID: String
    public let sessionID: String
    public let issueURL: String
    public let updatedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, title, notes, done
        case workID = "work_id"
        case sessionID = "session_id"
        case issueURL = "issue_url"
        case updatedAt = "updated_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.lenient(.title, "")
        notes = try c.lenient(.notes, "")
        done = try c.lenient(.done, false)
        workID = try c.lenient(.workID, "")
        sessionID = try c.lenient(.sessionID, "")
        issueURL = try c.lenient(.issueURL, "")
        updatedAt = try c.time(.updatedAt)
    }
}

/// A memory record of the repo's project (a decision, lesson, preference and so on).
public struct CloudMemory: Decodable, Equatable, Sendable {
    public let label: String
    public let key: String
    public let name: String
    public let summary: String
    public let aliases: [String]
    public let props: [String: JSONValue]
    public let status: String
    public let confidence: Double
    public let createdAt: Date?
    public let updatedAt: Date?
    /// Who shared it.
    public let login: String

    enum CodingKeys: String, CodingKey {
        case label, key, name, summary, aliases, props, status, confidence, login
        case createdAt = "created_at"
        case updatedAt = "updated_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        label = try c.decode(String.self, forKey: .label)
        key = try c.decode(String.self, forKey: .key)
        name = try c.lenient(.name, "")
        summary = try c.lenient(.summary, "")
        aliases = try c.lenient(.aliases, [])
        props = try c.lenient(.props, [:])
        status = try c.lenient(.status, "")
        confidence = try c.lenient(.confidence, 0)
        createdAt = try c.time(.createdAt)
        updatedAt = try c.time(.updatedAt)
        login = try c.lenient(.login, "")
    }
}

/// A repo's shared settings: its rubrics, skills and memory project rules.
public struct CloudRepoSettings: Decodable, Equatable, Sendable {
    public let rubrics: [CloudRubric]
    public let skills: [CloudSkill]
    public let memoryRules: CloudMemoryRules

    enum CodingKeys: String, CodingKey {
        case rubrics, skills
        case memoryRules = "memory_rules"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        rubrics = try c.lenient(.rubrics, [])
        skills = try c.lenient(.skills, [])
        memoryRules = try c.lenient(.memoryRules, CloudMemoryRules())
    }
}

/// A shared rubric file. A .py rubric runs code, so a Mac uses it only once its owner approves
/// that sha256.
public struct CloudRubric: Decodable, Equatable, Sendable {
    public let use: String
    public let file: String
    /// "md" or "py".
    public let kind: String
    public let content: String
    public let sha256: String

    enum CodingKeys: String, CodingKey { case use, file, kind, content, sha256 }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        use = try c.decode(String.self, forKey: .use)
        file = try c.decode(String.self, forKey: .file)
        kind = try c.lenient(.kind, "")
        content = try c.lenient(.content, "")
        sha256 = try c.decode(String.self, forKey: .sha256)
    }
}

/// A shared skill: the Mac's skill settings with secret values left out (only keychain: and env:
/// references remain).
public struct CloudSkill: Decodable, Equatable, Sendable {
    public let id: String
    public let sha256: String
    public let name: String
    public let description: String
    /// The whole skill as sent, for the fields the apps do not read.
    public let fields: [String: JSONValue]

    enum CodingKeys: String, CodingKey { case id, sha256, name, description }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        sha256 = try c.decode(String.self, forKey: .sha256)
        name = try c.lenient(.name, "")
        description = try c.lenient(.description, "")
        fields = try [String: JSONValue](from: decoder)
    }
}

/// The repo's memory project rules.
public struct CloudMemoryRules: Decodable, Equatable, Sendable {
    public let name: String
    public let aliases: [String]
    /// Paths memory leaves out.
    public let exclude: [String]

    enum CodingKeys: String, CodingKey { case name, aliases, exclude }

    init() {
        name = ""
        aliases = []
        exclude = []
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.lenient(.name, "")
        aliases = try c.lenient(.aliases, [])
        exclude = try c.lenient(.exclude, [])
    }
}

// MARK: Commands

/// What a command asks the Mac that owns its target to do. The target is a record of the
/// action's kind, or, for work.create, one of the person's own Macs.
public enum CloudAction: Equatable, Sendable {
    /// Answers an open question: answers keyed by question, free text, or youDecide to leave it
    /// to the manager.
    case workAnswer(entry: Int64, answers: [String: String] = [:], text: String = "", youDecide: Bool = false)
    case workApprove(version: Int, reason: String = "")
    /// A rejection needs a reason.
    case workReject(version: Int, reason: String)
    /// A message to the work item's manager.
    case workMessage(text: String)
    case chatSend(text: String)
    /// Answers a session's permission request.
    case chatPermission(id: String, allow: Bool)
    /// Changes the fields it sets.
    case todoUpdate(title: String? = nil, done: Bool? = nil, notes: String? = nil)
    /// Starts a commission or an errand on the target Mac.
    case workCreate(kind: CloudWorkKind, objective: String, title: String = "")

    /// The action's name on the wire.
    public var name: String {
        switch self {
        case .workAnswer: return "work.answer"
        case .workApprove: return "work.approve"
        case .workReject: return "work.reject"
        case .workMessage: return "work.message"
        case .chatSend: return "chat.send"
        case .chatPermission: return "chat.permission"
        case .todoUpdate: return "todo.update"
        case .workCreate: return "work.create"
        }
    }

    /// The kind of target the action acts on.
    public var targetKind: String {
        switch self {
        case .workAnswer, .workApprove, .workReject, .workMessage: return CloudKind.work
        case .chatSend, .chatPermission: return CloudKind.session
        case .todoUpdate: return CloudKind.todo
        case .workCreate: return CloudKind.machine
        }
    }

    /// The arguments as the service checks them: no unknown keys, and empty ones left out.
    func encodedArgs() throws -> Data {
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        switch self {
        case let .workAnswer(entry, answers, text, youDecide):
            return try encoder.encode(AnswerArgs(entry: entry, answers: answers.isEmpty ? nil : answers,
                                                 text: text.isEmpty ? nil : text, you_decide: youDecide ? true : nil))
        case let .workApprove(version, reason), let .workReject(version, reason):
            return try encoder.encode(PlanArgs(version: version, reason: reason.isEmpty ? nil : reason))
        case let .workMessage(text), let .chatSend(text):
            return try encoder.encode(TextArgs(text: text))
        case let .chatPermission(id, allow):
            return try encoder.encode(PermissionArgs(id: id, allow: allow))
        case let .todoUpdate(title, done, notes):
            return try encoder.encode(TodoArgs(title: title, done: done, notes: notes))
        case let .workCreate(kind, objective, title):
            return try encoder.encode(CreateArgs(kind: kind, objective: objective, title: title.isEmpty ? nil : title))
        }
    }

    /// The action named name with the arguments decoder reads, or nil for an action this version
    /// of the app does not know.
    init?(name: String, args decoder: Decoder) throws {
        switch name {
        case "work.answer":
            let a = try AnswerArgs(from: decoder)
            self = .workAnswer(entry: a.entry, answers: a.answers ?? [:], text: a.text ?? "", youDecide: a.you_decide ?? false)
        case "work.approve":
            let a = try PlanArgs(from: decoder)
            self = .workApprove(version: a.version, reason: a.reason ?? "")
        case "work.reject":
            let a = try PlanArgs(from: decoder)
            self = .workReject(version: a.version, reason: a.reason ?? "")
        case "work.message": self = .workMessage(text: try TextArgs(from: decoder).text)
        case "chat.send": self = .chatSend(text: try TextArgs(from: decoder).text)
        case "chat.permission":
            let a = try PermissionArgs(from: decoder)
            self = .chatPermission(id: a.id, allow: a.allow)
        case "todo.update":
            let a = try TodoArgs(from: decoder)
            self = .todoUpdate(title: a.title, done: a.done, notes: a.notes)
        case "work.create":
            let a = try CreateArgs(from: decoder)
            self = .workCreate(kind: a.kind, objective: a.objective, title: a.title ?? "")
        default:
            return nil
        }
    }

    // The argument shapes of internal/cloud/wire; nil fields are left out.
    private struct AnswerArgs: Codable {
        var entry: Int64
        var answers: [String: String]?
        var text: String?
        var you_decide: Bool?
    }

    private struct PlanArgs: Codable {
        var version: Int
        var reason: String?
    }

    private struct TextArgs: Codable { var text: String }

    private struct PermissionArgs: Codable {
        var id: String
        var allow: Bool
    }

    private struct TodoArgs: Codable {
        var title: String?
        var done: Bool?
        var notes: String?
    }

    private struct CreateArgs: Codable {
        var kind: CloudWorkKind
        var objective: String
        var title: String?
    }
}

/// What work.create starts.
public enum CloudWorkKind: String, Codable, Sendable {
    case commission, errand
}

/// Where a command stands. It is pending until the Mac that owns its target answers.
public enum CloudCommandStatus: String, Decodable, Sendable {
    case pending, done
    /// The item refused it, say a question that was already answered.
    case rejected
    case failed
}

/// A command and, once the owning Mac has answered, its result.
public struct CloudCommand: Decodable, Equatable, Sendable, Identifiable {
    public let id: String
    public let kind: String
    /// The target record's id, or the Mac's for a machine command.
    public let targetID: String
    /// The action's wire name; see request for the action itself.
    public let action: String
    /// The action with its arguments; nil for an action this version of the app does not know.
    public let request: CloudAction?
    /// Who sent it.
    public let login: String
    public let status: CloudCommandStatus
    /// The owning Mac's answer, such as why it was rejected.
    public let message: String
    /// The work item a work.create made.
    public let workID: String
    public let createdAt: Date?
    public let updatedAt: Date?

    enum CodingKeys: String, CodingKey {
        case id, kind, action, args, login, status, message
        case targetID = "target_id"
        case workID = "work_id"
        case createdAt = "created_at"
        case updatedAt = "updated_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        kind = try c.decode(String.self, forKey: .kind)
        targetID = try c.lenient(.targetID, "")
        action = try c.decode(String.self, forKey: .action)
        request = try CloudAction(name: action, args: c.superDecoder(forKey: .args))
        login = try c.lenient(.login, "")
        status = try c.decode(CloudCommandStatus.self, forKey: .status)
        message = try c.lenient(.message, "")
        workID = try c.lenient(.workID, "")
        createdAt = try c.time(.createdAt)
        updatedAt = try c.time(.updatedAt)
    }
}

extension DecodingError {
    /// What went wrong and where, in one line, such as "title: Expected to decode String but found a number instead."
    var reason: String {
        let context: Context
        switch self {
        case .typeMismatch(_, let c), .valueNotFound(_, let c), .keyNotFound(_, let c), .dataCorrupted(let c): context = c
        @unknown default: return String(describing: self)
        }
        let path = context.codingPath.map { $0.intValue.map(String.init) ?? $0.stringValue }.joined(separator: ".")
        var detail = context.debugDescription
        if case .keyNotFound(let key, _) = self { detail = "\(key.stringValue) is missing." }
        return path.isEmpty ? detail : "\(path): \(detail)"
    }
}

/// The body of an error response.
struct CloudErrorBody: Decodable {
    var error: String?
    var code: String?
}
