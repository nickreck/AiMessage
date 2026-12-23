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

    /// The value as JSONSerialization reads one, for the Mac's JSON readers: null is NSNull.
    public var any: Any {
        switch self {
        case .null: return NSNull()
        case .bool(let b): return b
        case .number(let n): return n
        case .string(let s): return s
        case .array(let a): return a.map(\.any)
        case .object(let o): return o.mapValues(\.any)
        }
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

/// A commission, as the Mac running it last saw it, with what the Mac's commission page shows.
public struct CloudWork: Decodable, Equatable, Sendable {
    public let id: String
    public let title: String
    public let objective: String
    public let repoSlug: String
    /// "commission"; errands are session records of no work item.
    public let kind: String
    public let phase: String
    /// open, paused or closed.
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
    /// Set while the commission is paused, closed or not.
    public let paused: Bool
    /// The pieces of the newest plan, in its order, at most 50.
    public let pieces: [CloudPiece]
    /// The pieces merged or skipped, and all the pieces being built.
    public let piecesDone: Int
    public let piecesTotal: Int
    /// The cost cap in force; 0 is no cap.
    public let capUSD: Double
    /// The commission's pull request; nil until one is opened.
    public let pullRequest: CloudPullRequest?
    /// Other open work of the repo that changes the same files.
    public let overlaps: [CloudOverlap]
    /// The builders' questions the master has not answered.
    public let consults: [CloudConsult]
    /// How the Mac's orchestrator has been treating it, for Details; nil from a Mac that does not say.
    public let health: WorkSupervision.Health?
    /// The plan version waiting for approval (what work.approve names), 0 for none.
    public let planWaitingVersion: Int
    /// The budget approval waiting, nil for none.
    public let budgetWaiting: CloudBudgetWaiting?
    /// The master's closing report, nil until the commission is delivered.
    public let finalReport: CloudFinalReport?
    /// The commission's sessions: the master, its builders and reviewers.
    public let agents: [CloudAgent]
    /// The bugs found in it, newest first, at most 50.
    public let bugs: [CloudBug]
    /// The eight dials it runs on, as the Mac's commission page reads them; nil from a Mac too old to say, or unless all
    /// eight are sent.
    public let dials: WorkDials?

    enum CodingKeys: String, CodingKey, CaseIterable {
        case id, title, objective, kind, phase, status, autonomy, plan, questions, entries, paused, pieces, overlaps, consults,
             health, agents, bugs, dials
        case repoSlug = "repo_slug"
        case spendUSD = "spend_usd"
        case updatedAt = "updated_at"
        case piecesDone = "pieces_done"
        case piecesTotal = "pieces_total"
        case capUSD = "cap_usd"
        case pullRequest = "pull_request"
        case planWaitingVersion = "plan_waiting"
        case budgetWaiting = "budget_waiting"
        case finalReport = "final_report"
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
        paused = try c.lenient(.paused, false)
        pieces = try c.lenient(.pieces, [])
        piecesDone = try c.lenient(.piecesDone, 0)
        piecesTotal = try c.lenient(.piecesTotal, 0)
        capUSD = try c.lenient(.capUSD, 0)
        pullRequest = try c.decodeIfPresent(CloudPullRequest.self, forKey: .pullRequest)
        overlaps = try c.lenient(.overlaps, [])
        consults = try c.lenient(.consults, [])
        health = WorkSupervision.Health(try c.lenient(.health, [String: JSONValue]()).mapValues(\.any))
        planWaitingVersion = try c.lenient(.planWaitingVersion, 0)
        budgetWaiting = try c.decodeIfPresent(CloudBudgetWaiting.self, forKey: .budgetWaiting)
        finalReport = try c.decodeIfPresent(CloudFinalReport.self, forKey: .finalReport)
        agents = try c.lenient(.agents, [])
        bugs = try c.lenient(.bugs, [])
        dials = try c.decodeIfPresent([String: JSONValue].self, forKey: .dials).flatMap { WorkDials($0.mapValues(\.any)) }
    }
}

/// A bug found in a commission. Severity (low to critical) and impact, who it hits (one, some or everyone), are empty
/// until triage or the owner sets them.
public struct CloudBug: Decodable, Equatable, Sendable, Identifiable {
    public let id: String
    public let title: String
    public let description: String
    /// open, fixing, awaiting_deploy, fixed, wont_fix or duplicate.
    public let state: String
    public let severity: String
    public let impact: String
    /// How triage suggests fixing it; nil for no suggestion.
    public let fixKindSuggested: CloudWorkKind?
    public let createdAt: Date?
    /// When its fix deployed; nil until then.
    public let deployedAt: Date?

    enum CodingKeys: String, CodingKey, CaseIterable {
        case id, title, description, state, severity, impact
        case fixKindSuggested = "fix_kind_suggested"
        case createdAt = "created_at"
        case deployedAt = "deployed_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.lenient(.title, "")
        description = try c.lenient(.description, "")
        state = try c.lenient(.state, "")
        severity = try c.lenient(.severity, "")
        impact = try c.lenient(.impact, "")
        fixKindSuggested = CloudWorkKind(rawValue: try c.lenient(.fixKindSuggested, ""))
        createdAt = try c.time(.createdAt)
        deployedAt = try c.time(.deployedAt)
    }
}

/// One piece of a commission's plan: where it stands (planned, building, merged...), the model its
/// builder runs on and what it has cost.
public struct CloudPiece: Decodable, Equatable, Sendable, Identifiable {
    public let id: String
    public let title: String
    public let state: String
    public let model: String
    public let costUSD: Double
    /// The ids of the pieces it waits for; empty when it waits for none, or from a Mac too old to say.
    public let dependsOn: [String]

    enum CodingKeys: String, CodingKey, CaseIterable {
        case id, title, state, model
        case costUSD = "cost_usd"
        case dependsOn = "depends_on"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        title = try c.lenient(.title, "")
        state = try c.lenient(.state, "")
        model = try c.lenient(.model, "")
        costUSD = try c.lenient(.costUSD, 0)
        dependsOn = try c.lenient(.dependsOn, [])
    }
}

/// A commission's pull request. Checks is its CI as the Mac last read it (passing, failing,
/// pending or none), empty before the first read.
public struct CloudPullRequest: Decodable, Equatable, Sendable {
    public let url: String
    public let number: Int
    public let state: String
    public let checks: String
    /// It is a draft on GitHub, as the Mac last read it; nil from a Mac too old to say.
    public let draft: Bool?
    /// A merge was asked for, from any device, and waits on GitHub; nil from a Mac too old to say.
    public let mergeWaiting: Bool?
    /// A Mend run is working on it; nil from a Mac too old to say.
    public let mendRunning: Bool?

    enum CodingKeys: String, CodingKey, CaseIterable {
        case url, number, state, checks, draft
        case mergeWaiting = "merge_waiting"
        case mendRunning = "mend_running"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        url = try c.lenient(.url, "")
        number = try c.lenient(.number, 0)
        state = try c.lenient(.state, "")
        checks = try c.lenient(.checks, "")
        draft = try c.decodeIfPresent(Bool.self, forKey: .draft)
        mergeWaiting = try c.decodeIfPresent(Bool.self, forKey: .mergeWaiting)
        mendRunning = try c.decodeIfPresent(Bool.self, forKey: .mendRunning)
    }
}

/// Other work of the repo that changes the same files as a commission.
public struct CloudOverlap: Decodable, Equatable, Sendable {
    /// Its title.
    public let name: String
    /// commission or errand.
    public let kind: String
    public let files: [String]

    enum CodingKeys: String, CodingKey, CaseIterable { case name, kind, files }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        name = try c.lenient(.name, "")
        kind = try c.lenient(.kind, "")
        files = try c.lenient(.files, [])
    }
}

/// A builder's question the master has not answered; kind is what it is about (ambiguity,
/// blocker...).
public struct CloudConsult: Decodable, Equatable, Sendable, Identifiable {
    public let entry: Int64
    public let kind: String
    public let question: String

    public var id: Int64 { entry }

    enum CodingKeys: String, CodingKey, CaseIterable { case entry, kind, question }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        entry = try c.decode(Int64.self, forKey: .entry)
        kind = try c.lenient(.kind, "")
        question = try c.lenient(.question, "")
    }
}

/// A budget approval waiting for the owner, which work.approve and work.reject answer by its
/// version as they answer a plan.
public struct CloudBudgetWaiting: Decodable, Equatable, Sendable {
    public enum Kind: String, Decodable, Sendable {
        /// Starting the builder would go over the budget warning.
        case start
        /// The cost cap was reached.
        case cap
    }

    public let version: Int
    public let kind: Kind
    /// The cap reached; 0 for a start.
    public let capUSD: Double

    enum CodingKeys: String, CodingKey, CaseIterable {
        case version, kind
        case capUSD = "cap_usd"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        version = try c.decode(Int.self, forKey: .version)
        kind = Kind(rawValue: try c.lenient(.kind, "")) ?? .start
        capUSD = try c.lenient(.capUSD, 0)
    }
}

/// The master's closing report of a delivered commission.
public struct CloudFinalReport: Decodable, Equatable, Sendable {
    public let title: String
    public let body: String

    enum CodingKeys: String, CodingKey, CaseIterable { case title, body }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        title = try c.lenient(.title, "")
        body = try c.lenient(.body, "")
    }
}

/// One session of a commission: its master, a builder or a reviewer. A teammate's private
/// session is never synced, so its chat may not be there.
public struct CloudAgent: Decodable, Equatable, Sendable, Identifiable {
    public let sessionID: String
    public let role: String
    public let name: String
    public let model: String

    public var id: String { sessionID }

    enum CodingKeys: String, CodingKey, CaseIterable {
        case role, name, model
        case sessionID = "session_id"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        sessionID = try c.decode(String.self, forKey: .sessionID)
        role = try c.lenient(.role, "")
        name = try c.lenient(.name, "")
        model = try c.lenient(.model, "")
    }
}

/// A version of a work item's plan.
public struct CloudPlan: Decodable, Equatable, Sendable {
    public let version: Int
    public let body: String

    enum CodingKeys: String, CodingKey, CaseIterable { case version, body }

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

    enum CodingKeys: String, CodingKey, CaseIterable {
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
    /// The part of the entry's structured data the Mac words it by (approved, paused, its
    /// checkpoint kind...); never text.
    public let data: [String: JSONValue]

    enum CodingKeys: String, CodingKey, CaseIterable {
        case id, at, kind, title, body, data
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
        data = try c.lenient(.data, [:])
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
    /// What the session has cost at list prices.
    public let costUSD: Double
    /// How much of the context window is left, 0 to 100; nil when the agent has not said.
    public let contextLeftPct: Int?
    /// The branch it works on, empty for none.
    public let branch: String
    /// Its pull request, empty before it opens one.
    public let prURL: String
    public let prState: String
    /// Closed: it stays synced, read-only.
    public let closed: Bool
    /// How the running agent decides whether to ask before a tool runs; empty when not running.
    public let permissionMode: String

    enum CodingKeys: String, CodingKey, CaseIterable {
        case id, name, status, agent, model, branch, closed
        case workID = "work_id"
        case updatedAt = "updated_at"
        case pendingPermissions = "pending_permissions"
        case costUSD = "cost_usd"
        case contextLeftPct = "context_left_pct"
        case prURL = "pr_url"
        case prState = "pr_state"
        case permissionMode = "permission_mode"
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
        costUSD = try c.lenient(.costUSD, 0)
        contextLeftPct = try c.decodeIfPresent(Int.self, forKey: .contextLeftPct)
        branch = try c.lenient(.branch, "")
        prURL = try c.lenient(.prURL, "")
        prState = try c.lenient(.prState, "")
        closed = try c.lenient(.closed, false)
        permissionMode = try c.lenient(.permissionMode, "")
    }
}

/// A tool call a session waits on: which tool, and what it would do, cleaned of secrets and
/// local folders on the Mac that sent it. Its input is never sent.
public struct CloudPermission: Decodable, Equatable, Sendable, Identifiable {
    /// What a chat.permission command names.
    public let id: String
    public let tool: String
    public let summary: String

    enum CodingKeys: String, CodingKey, CaseIterable { case id, tool, summary }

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

    enum CodingKeys: String, CodingKey, CaseIterable {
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

/// A model and an effort chosen for one tool; an empty value takes the tool's default.
public struct CloudModelChoice: Equatable, Sendable {
    /// The model's name, or empty for the tool's default.
    public var model: String
    /// The effort, or empty for the default effort.
    public var effort: String

    /// A choice of model and effort; both default to the tool's own.
    public init(model: String = "", effort: String = "") {
        self.model = model
        self.effort = effort
    }
}

/// What a command asks the Mac that owns its target to do. The target is a record of the
/// action's kind, or, for a machine action such as work.create, one of the person's own Macs.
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
    /// Starts a commission or an errand on the target Mac. Options are the errand's choices and are refused on a
    /// commission.
    case workCreate(kind: CloudWorkKind, objective: String, title: String = "", options: CloudErrandOptions = .init())
    case workPause
    case workResume
    case workCancel
    case workClose
    /// Sets the work item's budget, in US dollars above 0.
    case workCap(usd: Double)
    /// Resets the work item's involvement to a preset level, 1 to 9, or with dials fine-tunes it; level 0 with dials
    /// keeps the work item's level.
    case workAutonomy(level: Int, dials: WorkDials? = nil)
    /// Stops the session's turn.
    case chatInterrupt
    case sessionClose
    /// Adds a todo to the target Mac's list for the repo.
    case todoCreate(title: String, notes: String = "")
    /// Starts work on a todo, as an errand or as a commission.
    case todoRun(as: CloudWorkKind)
    /// Asks the target Mac for one of its Analytics answers, which comes back as a reply. Page counts back from the
    /// current period (0 is this one); explore is the explore view's question.
    case analyticsReport(view: CloudAnalyticsView, period: AnalyticsPeriod? = nil, page: Int = 0, explore: ExploreQuery? = nil)
    /// Commits, pushes and opens a pull request for the session's changes.
    case sessionShip(CloudShip)
    /// Asks for a commit message and pull request text for the session's changes, which come back as a reply.
    case sessionShipText
    /// Merges the session's pull request.
    case sessionMerge
    /// Opens a closed session again.
    case sessionReopen
    /// Marks the work item's draft pull request ready for review.
    case workPRReady
    /// Merges the work item's pull request once its checks pass.
    case workPRMerge
    /// Stops a merge that is waiting for the checks.
    case workPRMergeCancel
    /// Tries the pull request's failed step again.
    case workPRRetry
    /// Starts a Mend run on the work item's pull request; an empty model takes the Mac's default.
    case workMend(fix: MendFix = .both, note: String = "", model: String = "")
    /// Starts a Mend run on pull request pr of the command's repo, on the target Mac; an empty model takes the Mac's
    /// default.
    case mendStart(pr: Int, fix: MendFix = .both, note: String = "", model: String = "")
    /// Reports a bug against the work item in the owner's words; the Mac titles it.
    case bugFile(description: String)
    /// Starts fixing one of the work item's bugs; nil takes triage's suggestion, else an errand.
    case bugStart(bugID: String, as: CloudWorkKind? = nil)
    /// Opens a fixed or set-aside bug again.
    case bugReopen(bugID: String)
    /// Marks a bug's fix as deployed.
    case bugDeployed(bugID: String)
    /// Starts the same errand twice on the target Mac, once with Claude and once with Grok, each in chat on its own
    /// branch from branch (empty for the Mac's default). Each side takes its own model and effort; an empty choice keeps
    /// that tool's default. The command's comparedSessions names the two errands.
    case workCompare(objective: String, title: String = "", branch: String = "",
                     claude: CloudModelChoice = CloudModelChoice(), grok: CloudModelChoice = CloudModelChoice())
    /// Moves a piece of the work item to another model, and another effort unless effort is empty.
    case workPieceRoute(piece: String, model: String, effort: String = "")
    /// Builds a failed or blocked piece again.
    case workPieceRetry(piece: String)
    /// Skips a piece; only the commission's owner may.
    case workPieceSkip(piece: String)
    /// Restarts the work item's master or one of its builders.
    case workRestart(CloudRestart)
    /// Forgets a finished session, which leaves History on every device.
    case sessionForget
    /// Asks the target Mac for the choices of its new-errand form, and the local branches of repo when one is given;
    /// they come back as a reply that CloudMachineOptions reads.
    case machineOptions(repo: CloudRepo? = nil)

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
        case .workPause: return "work.pause"
        case .workResume: return "work.resume"
        case .workCancel: return "work.cancel"
        case .workClose: return "work.close"
        case .workCap: return "work.cap"
        case .workAutonomy: return "work.autonomy"
        case .chatInterrupt: return "chat.interrupt"
        case .sessionClose: return "session.close"
        case .todoCreate: return "todo.create"
        case .todoRun: return "todo.run"
        case .analyticsReport: return "analytics.report"
        case .sessionShip: return "session.ship"
        case .sessionShipText: return "session.ship_text"
        case .sessionMerge: return "session.merge"
        case .sessionReopen: return "session.reopen"
        case .workPRReady: return "work.pr.ready"
        case .workPRMerge: return "work.pr.merge"
        case .workPRMergeCancel: return "work.pr.merge_cancel"
        case .workPRRetry: return "work.pr.retry"
        case .workMend: return "work.mend"
        case .mendStart: return "mend.start"
        case .bugFile: return "bug.file"
        case .bugStart: return "bug.start"
        case .bugReopen: return "bug.reopen"
        case .bugDeployed: return "bug.deployed"
        case .workCompare: return "work.compare"
        case .workPieceRoute: return "work.piece.route"
        case .workPieceRetry: return "work.piece.retry"
        case .workPieceSkip: return "work.piece.skip"
        case .workRestart: return "work.restart"
        case .sessionForget: return "session.forget"
        case .machineOptions: return "machine.options"
        }
    }

    /// The kind of target the action acts on.
    public var targetKind: String {
        switch self {
        case .workAnswer, .workApprove, .workReject, .workMessage, .workPause, .workResume, .workCancel, .workClose, .workCap,
             .workAutonomy, .workPRReady, .workPRMerge, .workPRMergeCancel, .workPRRetry, .workMend, .bugFile, .bugStart,
             .bugReopen, .bugDeployed, .workPieceRoute, .workPieceRetry, .workPieceSkip, .workRestart: return CloudKind.work
        case .chatSend, .chatPermission, .chatInterrupt, .sessionClose, .sessionShip, .sessionShipText, .sessionMerge,
             .sessionReopen, .sessionForget: return CloudKind.session
        case .todoUpdate, .todoRun: return CloudKind.todo
        case .workCreate, .todoCreate, .analyticsReport, .mendStart, .workCompare, .machineOptions: return CloudKind.machine
        }
    }

    /// The arguments as the service checks them and every command carries them: no unknown keys, and empty ones left
    /// out.
    public func encodedArgs() throws -> Data {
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
        case let .workCreate(kind, objective, title, options):
            return try encoder.encode(CreateArgs(kind: kind, objective: objective, title: title.isEmpty ? nil : title, options: options))
        case .workPause, .workResume, .workCancel, .workClose, .chatInterrupt, .sessionClose, .sessionShipText, .sessionMerge,
             .sessionReopen, .workPRReady, .workPRMerge, .workPRMergeCancel, .workPRRetry, .sessionForget:
            return try encoder.encode([String: String]())
        case let .workCap(usd):
            return try encoder.encode(CapArgs(usd: usd))
        case let .workAutonomy(level, dials):
            let values = dials.map { d in Dictionary(uniqueKeysWithValues: WorkDials.ids.map { ($0, d[$0]) }) }
            return try encoder.encode(AutonomyArgs(level: level, dials: values))
        case let .todoCreate(title, notes):
            return try encoder.encode(TodoCreateArgs(title: title, notes: notes.isEmpty ? nil : notes))
        case let .todoRun(kind):
            return try encoder.encode(TodoRunArgs(as: kind))
        case let .analyticsReport(view, period, page, explore):
            return try encoder.encode(AnalyticsArgs(view: view, period: period, page: page != 0 ? page : nil, explore: explore))
        case let .sessionShip(ship):
            return try encoder.encode(ship)
        case let .workMend(fix, note, model):
            return try encoder.encode(MendArgs(fix: fix, note: note.isEmpty ? nil : note, model: model.isEmpty ? nil : model))
        case let .mendStart(pr, fix, note, model):
            return try encoder.encode(MendStartArgs(pr: pr, fix: fix, note: note.isEmpty ? nil : note, model: model.isEmpty ? nil : model))
        case let .bugFile(description):
            return try encoder.encode(BugFileArgs(description: description))
        case let .bugStart(bugID, kind):
            return try encoder.encode(BugStartArgs(bugID: bugID, as: kind))
        case let .bugReopen(bugID), let .bugDeployed(bugID):
            return try encoder.encode(BugArgs(bugID: bugID))
        case let .workCompare(objective, title, branch, claude, grok):
            return try encoder.encode(CompareArgs(objective: objective, title: title.isEmpty ? nil : title,
                                                  branch: branch.isEmpty ? nil : branch,
                                                  claudeModel: claude.model.isEmpty ? nil : claude.model,
                                                  claudeEffort: claude.effort.isEmpty ? nil : claude.effort,
                                                  grokModel: grok.model.isEmpty ? nil : grok.model,
                                                  grokEffort: grok.effort.isEmpty ? nil : grok.effort))
        case let .workPieceRoute(piece, model, effort):
            return try encoder.encode(PieceRouteArgs(piece: piece, model: model, effort: effort.isEmpty ? nil : effort))
        case let .workPieceRetry(piece), let .workPieceSkip(piece):
            return try encoder.encode(PieceArgs(piece: piece))
        case let .workRestart(restart):
            return try encoder.encode(RestartArgs(restart))
        case let .machineOptions(repo):
            return try encoder.encode(MachineOptionsArgs(repo: repo))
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
            self = .workCreate(kind: a.kind, objective: a.objective, title: a.title ?? "", options: a.options)
        case "work.pause": self = .workPause
        case "work.resume": self = .workResume
        case "work.cancel": self = .workCancel
        case "work.close": self = .workClose
        case "work.cap": self = .workCap(usd: try CapArgs(from: decoder).usd)
        case "work.autonomy":
            let a = try AutonomyArgs(from: decoder)
            self = .workAutonomy(level: a.level, dials: a.dials.map { WorkDials(values: $0) })
        case "chat.interrupt": self = .chatInterrupt
        case "session.close": self = .sessionClose
        case "todo.create":
            let a = try TodoCreateArgs(from: decoder)
            self = .todoCreate(title: a.title, notes: a.notes ?? "")
        case "todo.run": self = .todoRun(as: try TodoRunArgs(from: decoder).as)
        case "analytics.report":
            let a = try AnalyticsArgs(from: decoder)
            self = .analyticsReport(view: a.view, period: a.period, page: a.page ?? 0, explore: a.explore)
        case "session.ship": self = .sessionShip(try CloudShip(from: decoder))
        case "session.ship_text": self = .sessionShipText
        case "session.merge": self = .sessionMerge
        case "session.reopen": self = .sessionReopen
        case "work.pr.ready": self = .workPRReady
        case "work.pr.merge": self = .workPRMerge
        case "work.pr.merge_cancel": self = .workPRMergeCancel
        case "work.pr.retry": self = .workPRRetry
        case "work.mend":
            let a = try MendArgs(from: decoder)
            self = .workMend(fix: a.fix ?? .both, note: a.note ?? "", model: a.model ?? "")
        case "mend.start":
            let a = try MendStartArgs(from: decoder)
            self = .mendStart(pr: a.pr, fix: a.fix ?? .both, note: a.note ?? "", model: a.model ?? "")
        case "bug.file": self = .bugFile(description: try BugFileArgs(from: decoder).description)
        case "bug.start":
            let a = try BugStartArgs(from: decoder)
            self = .bugStart(bugID: a.bugID, as: a.as)
        case "bug.reopen": self = .bugReopen(bugID: try BugArgs(from: decoder).bugID)
        case "bug.deployed": self = .bugDeployed(bugID: try BugArgs(from: decoder).bugID)
        case "work.compare":
            let a = try CompareArgs(from: decoder)
            self = .workCompare(objective: a.objective, title: a.title ?? "", branch: a.branch ?? "",
                                claude: CloudModelChoice(model: a.claudeModel ?? "", effort: a.claudeEffort ?? ""),
                                grok: CloudModelChoice(model: a.grokModel ?? "", effort: a.grokEffort ?? ""))
        case "work.piece.route":
            let a = try PieceRouteArgs(from: decoder)
            self = .workPieceRoute(piece: a.piece, model: a.model, effort: a.effort ?? "")
        case "work.piece.retry": self = .workPieceRetry(piece: try PieceArgs(from: decoder).piece)
        case "work.piece.skip": self = .workPieceSkip(piece: try PieceArgs(from: decoder).piece)
        case "work.restart":
            self = .workRestart(try RestartArgs(from: decoder).restart(decoder))
        case "session.forget": self = .sessionForget
        case "machine.options": self = .machineOptions(repo: try MachineOptionsArgs(from: decoder).repo)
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

    private struct CapArgs: Codable { var usd: Double }

    private struct TodoCreateArgs: Codable {
        var title: String
        var notes: String?
    }

    private struct TodoRunArgs: Codable { var `as`: CloudWorkKind }

    // The M2 and M3 shapes list their keys, so ContractDriftTests holds them to the Go structs.
    struct CreateArgs: Codable {
        var kind: CloudWorkKind
        var objective: String
        var title: String?
        var options: CloudErrandOptions

        enum CodingKeys: String, CodingKey, CaseIterable { case kind, objective, title }

        init(kind: CloudWorkKind, objective: String, title: String?, options: CloudErrandOptions) {
            self.kind = kind
            self.objective = objective
            self.title = title
            self.options = options
        }

        /// The options sit beside kind, objective and title, as Go embeds ErrandOptions.
        init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            kind = try c.decode(CloudWorkKind.self, forKey: .kind)
            objective = try c.decode(String.self, forKey: .objective)
            title = try c.decodeIfPresent(String.self, forKey: .title)
            options = try CloudErrandOptions(from: decoder)
        }

        func encode(to encoder: Encoder) throws {
            var c = encoder.container(keyedBy: CodingKeys.self)
            try c.encode(kind, forKey: .kind)
            try c.encode(objective, forKey: .objective)
            try c.encodeIfPresent(title, forKey: .title)
            try options.encode(to: encoder)
        }
    }

    /// Dials carries all eight, as the Mac's own editor sends them; the Mac keeps code review and test level at the
    /// strictest.
    struct AutonomyArgs: Codable {
        var level: Int
        var dials: [String: Int]?

        enum CodingKeys: String, CodingKey, CaseIterable { case level, dials }
    }

    struct CompareArgs: Codable {
        var objective: String
        var title: String?
        var branch: String?
        var claudeModel: String?
        var claudeEffort: String?
        var grokModel: String?
        var grokEffort: String?

        enum CodingKeys: String, CodingKey, CaseIterable {
            case objective, title, branch
            case claudeModel = "claude_model", claudeEffort = "claude_effort"
            case grokModel = "grok_model", grokEffort = "grok_effort"
        }
    }

    struct PieceArgs: Codable {
        var piece: String

        enum CodingKeys: String, CodingKey, CaseIterable { case piece }
    }

    struct PieceRouteArgs: Codable {
        var piece: String
        var model: String
        var effort: String?

        enum CodingKeys: String, CodingKey, CaseIterable { case piece, model, effort }
    }

    struct RestartArgs: Codable {
        var role: String
        var piece: String?

        enum CodingKeys: String, CodingKey, CaseIterable { case role, piece }

        init(_ restart: CloudRestart) {
            role = restart.role
            if case let .worker(piece) = restart, !piece.isEmpty { self.piece = piece }
        }

        /// The restart these args name; a role the service does not know, or a piece with the manager, fails to decode.
        func restart(_ decoder: Decoder) throws -> CloudRestart {
            switch (role, piece) {
            case (CloudRestart.manager.role, nil): return .manager
            case (CloudRestart.worker().role, let piece): return .worker(piece: piece ?? "")
            default:
                throw DecodingError.dataCorrupted(.init(codingPath: decoder.codingPath,
                                                        debugDescription: "\(role) with piece \(piece ?? "none") is not a restart"))
            }
        }
    }

    struct MachineOptionsArgs: Codable {
        var repo: CloudRepo?

        enum CodingKeys: String, CodingKey, CaseIterable { case repo }
    }

    struct AnalyticsArgs: Codable {
        var view: CloudAnalyticsView
        var period: AnalyticsPeriod?
        var page: Int?
        var explore: ExploreQuery?

        enum CodingKeys: String, CodingKey, CaseIterable { case view, period, page, explore }
    }

    struct MendArgs: Codable {
        var fix: MendFix?
        var note: String?
        var model: String?

        enum CodingKeys: String, CodingKey, CaseIterable { case fix, note, model }
    }

    struct MendStartArgs: Codable {
        var pr: Int
        var fix: MendFix?
        var note: String?
        var model: String?

        enum CodingKeys: String, CodingKey, CaseIterable { case pr, fix, note, model }
    }

    struct BugFileArgs: Codable {
        var description: String

        enum CodingKeys: String, CodingKey, CaseIterable { case description }
    }

    struct BugArgs: Codable {
        var bugID: String

        enum CodingKeys: String, CodingKey, CaseIterable { case bugID = "bug_id" }
    }

    struct BugStartArgs: Codable {
        var bugID: String
        var `as`: CloudWorkKind?

        enum CodingKeys: String, CodingKey, CaseIterable {
            case `as`
            case bugID = "bug_id"
        }
    }
}

/// The Analytics answers an analytics.report may ask a Mac for, one per request of the Mac's Analytics tabs.
public enum CloudAnalyticsView: String, Codable, CaseIterable, Sendable {
    case overview, delivery, quality, business, explore
    /// What Explore can ask about; it takes no period.
    case schema
    /// The builders' and reviewers' latest questions to the master; it takes no period.
    case questions
}

/// What a session.ship does with a session's changes, as the Mac's Ship sheet does it. The pull request goes to the
/// Mac's default base.
public struct CloudShip: Codable, Equatable, Sendable {
    public var commit: Bool
    public var message: String
    public var push: Bool
    public var openPR: Bool
    public var title: String
    public var body: String
    /// Opens the pull request as a draft.
    public var draft: Bool

    enum CodingKeys: String, CodingKey, CaseIterable {
        case commit, message, push, title, body, draft
        case openPR = "open_pr"
    }

    public init(commit: Bool, message: String = "", push: Bool, openPR: Bool, title: String = "", body: String = "",
                draft: Bool = false) {
        self.commit = commit
        self.message = message
        self.push = push
        self.openPR = openPR
        self.title = title
        self.body = body
        self.draft = draft
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        commit = try c.lenient(.commit, false)
        message = try c.lenient(.message, "")
        push = try c.lenient(.push, false)
        openPR = try c.lenient(.openPR, false)
        title = try c.lenient(.title, "")
        body = try c.lenient(.body, "")
        draft = try c.lenient(.draft, false)
    }

    /// The three switches always, the texts and draft only when set.
    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(commit, forKey: .commit)
        try c.encode(push, forKey: .push)
        try c.encode(openPR, forKey: .openPR)
        try c.encodeUnlessEmpty(message, forKey: .message)
        try c.encodeUnlessEmpty(title, forKey: .title)
        try c.encodeUnlessEmpty(body, forKey: .body)
        if draft { try c.encode(draft, forKey: .draft) }
    }
}

extension AnalyticsPeriod: Codable {}

extension MendFix: Codable {}

/// An Explore question as analytics.report carries it, with the empty parts left out.
extension ExploreQuery: Codable {
    enum CodingKeys: String, CodingKey, CaseIterable {
        case dataset, by, measures, sort, limit, facets
        case wheres = "where"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.init(dataset: try c.lenient(.dataset, ""), by: try c.lenient(.by, []), measures: try c.lenient(.measures, []),
                  wheres: try c.lenient(.wheres, []), sort: try c.lenient(.sort, ""), limit: try c.lenient(.limit, 0),
                  facets: try c.lenient(.facets, []))
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encodeUnlessEmpty(dataset, forKey: .dataset)
        try c.encodeUnlessEmpty(by, forKey: .by)
        try c.encodeUnlessEmpty(measures, forKey: .measures)
        try c.encodeUnlessEmpty(wheres, forKey: .wheres)
        try c.encodeUnlessEmpty(sort, forKey: .sort)
        if limit > 0 { try c.encode(limit, forKey: .limit) }
        try c.encodeUnlessEmpty(facets, forKey: .facets)
    }
}

extension ExploreQuery.Clause: Codable {
    enum CodingKeys: String, CodingKey, CaseIterable { case dim, values, not }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        self.init(dim: try c.decode(String.self, forKey: .dim), values: try c.lenient(.values, []), not: try c.lenient(.not, false))
    }

    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encode(dim, forKey: .dim)
        try c.encode(values, forKey: .values)
        if not { try c.encode(not, forKey: .not) }
    }
}

extension KeyedEncodingContainer {
    /// Writes value unless it is empty, as Go's omitempty leaves it out.
    mutating func encodeUnlessEmpty<T: Encodable & Collection>(_ value: T, forKey key: Key) throws {
        if !value.isEmpty { try encode(value, forKey: key) }
    }
}

/// What work.create and todo.run start.
public enum CloudWorkKind: String, Codable, Sendable {
    case commission, errand
}

/// The tool an errand runs; auto lets the Mac choose.
public enum CloudTool: String, Codable, CaseIterable, Sendable {
    case claude, grok, auto
}

/// How an errand runs: in chat, which the phone can follow, or in the agent's own terminal on the Mac, of which the phone
/// shows the status only.
public enum CloudErrandMode: String, Codable, CaseIterable, Sendable {
    case chat, terminal
}

/// The choices of the Mac's new-errand wizard that a work.create of an errand carries. Each one left empty (nil, "" or
/// false) takes the Mac's default.
public struct CloudErrandOptions: Codable, Equatable, Sendable {
    public var tool: CloudTool?
    public var model: String
    public var effort: String
    /// The branch to work on, or with newBranch the name of a new one.
    public var branch: String
    /// Makes branch a new branch, so it needs one.
    public var newBranch: Bool
    public var mode: CloudErrandMode?

    enum CodingKeys: String, CodingKey, CaseIterable {
        case tool, model, effort, branch, mode
        case newBranch = "new_branch"
    }

    public init(tool: CloudTool? = nil, model: String = "", effort: String = "", branch: String = "", newBranch: Bool = false,
                mode: CloudErrandMode? = nil) {
        self.tool = tool
        self.model = model
        self.effort = effort
        self.branch = branch
        self.newBranch = newBranch
        self.mode = mode
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        tool = try c.decodeIfPresent(CloudTool.self, forKey: .tool)
        model = try c.lenient(.model, "")
        effort = try c.lenient(.effort, "")
        branch = try c.lenient(.branch, "")
        newBranch = try c.lenient(.newBranch, false)
        mode = try c.decodeIfPresent(CloudErrandMode.self, forKey: .mode)
    }

    /// Only the options set, as Go's omitempty leaves the others out.
    public func encode(to encoder: Encoder) throws {
        var c = encoder.container(keyedBy: CodingKeys.self)
        try c.encodeIfPresent(tool, forKey: .tool)
        try c.encodeUnlessEmpty(model, forKey: .model)
        try c.encodeUnlessEmpty(effort, forKey: .effort)
        try c.encodeUnlessEmpty(branch, forKey: .branch)
        if newBranch { try c.encode(newBranch, forKey: .newBranch) }
        try c.encodeIfPresent(mode, forKey: .mode)
    }
}

/// Who a work.restart restarts: the master (the work item's manager), or a builder (its worker): the one of piece, or
/// the worker of a work item without pieces when piece is empty. Only a builder names a piece, as the service requires.
public enum CloudRestart: Equatable, Sendable {
    case manager
    case worker(piece: String = "")

    /// The role the service names it by.
    public var role: String {
        switch self {
        case .manager: return "manager"
        case .worker: return "worker"
        }
    }
}

extension WorkDials {
    /// The dials the owner can fine-tune, in display order: every dial but code review and test level, which the Mac keeps
    /// at the strictest. A phone's editor offers these, as the Mac's offers those GET /v1/work/policy describes.
    public static let tunableIDs = ids.filter { !qualityIDs.contains($0) }

    /// The dials always at the strictest.
    static let qualityIDs: Set<String> = ["code_review", "test_level"]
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
    /// The work item a work.create made, or the errands a work.compare started (see comparedSessions).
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

/// GET /v1/me/records/reply/{command id}: a Mac's answer to a command that asks for one (analytics.report,
/// session.ship_text, machine.options). It belongs to whoever sent the command, and the cloud keeps it 7 days after its
/// last write.
public struct CloudReply: Decodable, Equatable, Sendable {
    public enum Kind: String, Decodable, CaseIterable, Sendable {
        case analytics = "analytics.report"
        case shipText = "ship.text"
        /// The answer to a machine.options, which CloudMachineOptions reads.
        case machineOptions = "machine.options"
    }

    public enum Status: String, Decodable, CaseIterable, Sendable { case ok, error }

    public let commandID: String
    public let kind: Kind
    public let status: Status
    /// Why it failed, for an error reply.
    public let error: String
    /// The answer: the Mac's own JSON for the route the command asked, null for an error reply.
    public let body: JSONValue
    /// The Mac that wrote it.
    public let machineID: String
    public let updatedAt: Date?

    enum CodingKeys: String, CodingKey, CaseIterable {
        case kind, status, error, body
        case commandID = "command_id"
        case machineID = "machine_id"
        case updatedAt = "updated_at"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        commandID = try c.decode(String.self, forKey: .commandID)
        kind = try c.decode(Kind.self, forKey: .kind)
        status = try c.decode(Status.self, forKey: .status)
        error = try c.lenient(.error, "")
        body = try c.lenient(.body, .null)
        machineID = try c.lenient(.machineID, "")
        updatedAt = try c.time(.updatedAt)
    }
}

/// The choices of a Mac's new-errand form, as the reply to a machine.options carries them.
public struct CloudMachineOptions: Decodable, Equatable, Sendable {
    /// The tools of the Mac's models, in the order of models.
    public let tools: [String]
    /// Every model of every tool installed on the Mac.
    public let models: [CloudModel]
    /// The efforts each of tools accepts.
    public let efforts: [String: [String]]
    /// The branches of the repo the command named; empty when it named none.
    public let branches: [String]
    /// The Mac's autonomy presets and job dials, as its GET /v1/work/policy gives them; nil from a Mac too old to send
    /// them, or when what it sent is not an object.
    public let policy: WorkPolicySet?

    enum CodingKeys: String, CodingKey, CaseIterable { case tools, models, efforts, branches, policy }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        tools = try c.lenient(.tools, [])
        models = try c.lenient(.models, [])
        efforts = try c.lenient(.efforts, [:])
        branches = try c.lenient(.branches, [])
        policy = (try? c.decodeIfPresent([String: JSONValue].self, forKey: .policy)).map { WorkPolicySet($0.mapValues(\.any)) }
    }

    /// The options an ok machine.options reply carries; nil for an error reply or a reply of another kind. A body that
    /// does not fit throws.
    public init?(_ reply: CloudReply) throws {
        guard reply.kind == .machineOptions, reply.status == .ok else { return nil }
        self = try JSONDecoder().decode(Self.self, from: JSONEncoder().encode(reply.body))
    }
}

/// A model a Mac can run, as its GET /v1/models lists it.
public struct CloudModel: Decodable, Equatable, Sendable, Identifiable {
    /// What a command names the model by.
    public let id: String
    public let name: String
    public let tool: String
    /// It is its tool's default.
    public let isDefault: Bool
    /// The CLI that lists a Grok model ("grok" or "cursor-agent"); empty for the other tools.
    public let source: String

    enum CodingKeys: String, CodingKey, CaseIterable {
        case id, name, tool, source
        case isDefault = "default"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        id = try c.decode(String.self, forKey: .id)
        name = try c.lenient(.name, "")
        tool = try c.lenient(.tool, "")
        isDefault = try c.lenient(.isDefault, false)
        source = try c.lenient(.source, "")
    }
}

/// The errands a work.compare started, as its result names them.
public struct CloudComparedSessions: Equatable, Sendable {
    /// The Claude errand's session id.
    public let claude: String
    /// The Grok errand's session id; nil when Grok could not start.
    public let grok: String?

    /// What joins the two ids in the command's work_id, Claude's first.
    static let separator: Character = ","

    /// The sessions a work_id of "<claude id>,<grok id>" or "<claude id>" names; nil for an empty one.
    public init?(workID: String) {
        let ids = workID.split(separator: Self.separator, maxSplits: 1).map(String.init)
        guard let claude = ids.first else { return nil }
        self.claude = claude
        grok = ids.count > 1 ? ids[1] : nil
    }
}

extension CloudCommand {
    /// The errands a work.compare started; nil for any other command and before the Mac names them.
    public var comparedSessions: CloudComparedSessions? {
        guard case .workCompare = request else { return nil }
        return CloudComparedSessions(workID: workID)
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
