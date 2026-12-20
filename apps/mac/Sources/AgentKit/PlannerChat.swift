import Foundation

// MARK: - The conversation with the planner

/// One line of the owner's conversation with the planner (GET /v1/work/{id}/chat). Read tolerantly:
/// a kind this app does not know is drawn as a small update line.
public struct PlannerChatItem: Identifiable, Equatable, @unchecked Sendable {
    public enum Kind: String, Sendable { case message, reply, question, answer, update }

    public let id: Int64
    public let at: String
    public let date: Date?
    /// "you" or "planner".
    public let from: String
    public let kind: Kind
    public let title: String
    public let text: String
    public let replyTo: Int64
    /// The planner's question this belongs to (a question or its answer).
    public let questionID: Int64
    public let open: Bool
    /// The questions as the daemon sent them, for the card that answers them.
    public let rawQuestions: [JSON]

    public init?(_ j: JSON) {
        guard let id = j.int("id"), id > 0 else { return nil }
        self.id = id
        at = j.str("at")
        date = SessionOrder.date(j.str("at"))
        from = j.str("from") == "you" ? "you" : "planner"
        kind = Kind(rawValue: j.str("kind")) ?? .update
        title = j.str("title")
        text = j.str("text")
        replyTo = j.int("reply_to") ?? 0
        questionID = j.int("question_id") ?? 0
        open = j.bool("open")
        rawQuestions = j.list("questions")
    }

    public static func == (a: PlannerChatItem, b: PlannerChatItem) -> Bool {
        a.id == b.id && a.text == b.text && a.title == b.title && a.open == b.open && a.kind == b.kind && a.from == b.from
            && a.rawQuestions.count == b.rawQuestions.count
    }

    public var isMine: Bool { from == "you" }
    /// Drawn as a speech bubble (as opposed to a card or a small centred line).
    public var isBubble: Bool { kind == .message || kind == .reply || kind == .answer }
    /// What the question's card answers: the ledger entry the question lives in.
    public var entryID: Int64 { questionID > 0 ? questionID : id }

    /// The question as the ledger entry the app's question card draws and answers.
    public var questionEntry: WorkEntry? {
        guard kind == .question else { return nil }
        let data: JSON = ["questions": rawQuestions, "context": text]
        let entry: JSON = ["id": entryID, "at": at, "kind": "owner_question", "from_role": "manager", "title": title, "body": text,
                           "resolved_at": open ? "" : at, "data": data]
        return WorkEntry(entry)
    }
}

/// The whole conversation, and how much of it the owner has not read.
public struct PlannerChat: Equatable, Sendable {
    public private(set) var items: [PlannerChatItem] = []
    public private(set) var unread = 0
    public private(set) var lastRead: Int64 = 0

    public init() {}

    public init(_ j: JSON) {
        items = j.list("messages").compactMap(PlannerChatItem.init).sorted { $0.id < $1.id }
        unread = Int(j.int("unread") ?? 0)
        lastRead = j.int("last_read") ?? 0
    }

    public var newestID: Int64 { items.last?.id ?? 0 }

    /// The same conversation after the owner has read it all.
    public func markedRead() -> PlannerChat {
        var c = self
        c.unread = 0
        c.lastRead = max(lastRead, newestID)
        return c
    }
    public var isEmpty: Bool { items.isEmpty }

    /// How the thread is laid out: each line with whether it starts or ends a run from one side, and
    /// the time to show above it (Messages shows one only when there is a gap).
    public struct Row: Identifiable, Equatable, Sendable {
        public let item: PlannerChatItem
        public let first: Bool
        public let last: Bool
        public let time: Date?
        public var id: Int64 { item.id }
    }

    public static let timeGap: TimeInterval = 15 * 60

    public func rows() -> [Row] { Self.rows(items) }

    public static func rows(_ items: [PlannerChatItem], gap: TimeInterval = timeGap) -> [Row] {
        // Which lines carry a time above them: the first, and any that follows a gap.
        var times: [Date?] = []
        var previous: Date?
        for item in items {
            var t: Date?
            if let d = item.date {
                if let p = previous { if d.timeIntervalSince(p) >= gap { t = d } } else { t = d }
                previous = d
            }
            times.append(t)
        }
        var out: [Row] = []
        for (i, item) in items.enumerated() {
            let startsRun = times[i] != nil || i == 0 || !sameRun(items[i - 1], item)
            let endsRun = i + 1 >= items.count || times[i + 1] != nil || !sameRun(item, items[i + 1])
            out.append(Row(item: item, first: startsRun, last: endsRun, time: times[i]))
        }
        return out
    }

    /// Two lines share a run when both are bubbles from the same side.
    private static func sameRun(_ a: PlannerChatItem, _ b: PlannerChatItem) -> Bool {
        a.isBubble && b.isBubble && a.from == b.from
    }

    /// The header line of the drawer: the planner and its model, friendly.
    public static func plannerLabel(model: String) -> String {
        model.trimmingCharacters(in: .whitespaces).isEmpty ? "Master" : "Master · " + ModelNames.friendly(model)
    }
}

// MARK: - The live box

/// What an agent is doing, in plain words, from a tool call.
public enum LiveAction {
    /// "Reading internal/store/work.go", "Running go test ./internal/work", "Searching for …", "Asking a helper".
    public static func words(tool: String, input: String, summary: String = "") -> String {
        let args = (try? JSONSerialization.jsonObject(with: Data(input.utf8))) as? [String: Any] ?? [:]
        func s(_ keys: String...) -> String {
            for k in keys {
                if let v = args[k] as? String, !v.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
                    return v.trimmingCharacters(in: .whitespacesAndNewlines)
                }
            }
            return ""
        }
        func with(_ verb: String, _ what: String, _ fallback: String) -> String { what.isEmpty ? fallback : verb + " " + what }
        switch tool {
        case "Read", "NotebookRead": return with("Reading", shortPath(s("file_path", "path", "notebook_path")), "Reading a file")
        case "Edit", "MultiEdit", "NotebookEdit": return with("Editing", shortPath(s("file_path", "path", "notebook_path")), "Editing a file")
        case "Write": return with("Writing", shortPath(s("file_path", "path")), "Writing a file")
        case "Bash":
            let command = firstLine(s("command"))
            if !command.isEmpty { return "Running " + clip(command, 70) }
            let d = s("description")
            return d.isEmpty ? "Running a command" : d
        case "Grep": return with("Searching for", clip(s("pattern", "query"), 60), "Searching the code")
        case "Glob": return with("Looking for files matching", clip(s("pattern"), 60), "Looking for files")
        case "LS": return with("Looking in", shortPath(s("path")), "Looking at a folder")
        case "Agent", "Task": return "Asking a helper"
        case "WebFetch": return "Reading a web page"
        case "WebSearch": return with("Searching the web for", clip(s("query"), 60), "Searching the web")
        case "TodoWrite": return "Updating its to-do list"
        case "BashOutput": return "Checking on a command"
        case "KillShell", "TaskStop": return "Stopping a command"
        default:
            let name = tool.components(separatedBy: "__").last ?? tool
            if let known = tools[name] { return known }
            let spoken = name.replacingOccurrences(of: "_", with: " ").trimmingCharacters(in: .whitespaces)
            if spoken.isEmpty { return summary.isEmpty ? "Working" : clip(summary, 70) }
            return "Using " + spoken
        }
    }

    /// The planner's own tools.
    private static let tools: [String: String] = [
        "get_work_state": "Checking where the commission stands",
        "get_plan": "Reading the plan",
        "submit_plan": "Writing the plan",
        "submit_plan_graph": "Splitting the plan into pieces",
        "update_plan": "Updating the plan",
        "answer_worker": "Answering the journeyman",
        "instruct_worker": "Giving the journeyman instructions",
        "accept_piece": "Accepting a piece",
        "ask_owner": "Asking you a question",
        "reply_owner": "Replying to you",
        "post_checkpoint": "Posting an update",
        "complete_work": "Finishing the commission",
        "refresh_workspace": "Looking at the journeyman's latest work",
        "consult_manager": "Asking the master",
        "report_done": "Reporting the work is finished",
        "report_progress": "Reporting progress",
        "submit_review": "Writing the review",
    ]

    /// The last three parts of a path, so a long absolute path stays readable.
    public static func shortPath(_ path: String) -> String {
        let parts = path.split(separator: "/").map(String.init)
        guard parts.count > 3 else { return path }
        return parts.suffix(3).joined(separator: "/")
    }

    private static func firstLine(_ text: String) -> String {
        text.split(whereSeparator: \.isNewline).first.map(String.init) ?? ""
    }

    private static func clip(_ text: String, _ n: Int) -> String {
        text.count <= n ? text : String(text.prefix(n - 1)) + "…"
    }
}

/// What the live box shows for one agent's conversation.
public struct LiveSnapshot: Equatable, Sendable {
    /// The latest thinking or words, cut to the end of what has streamed.
    public let thinking: String
    /// The tool call that is running now, in plain words; empty when none is.
    public let doing: String
    /// The last finished tool call, in plain words.
    public let last: String
    public let working: Bool

    public static let empty = LiveSnapshot(thinking: "", doing: "", last: "", working: false)

    public init(thinking: String, doing: String, last: String, working: Bool) {
        self.thinking = thinking
        self.doing = doing
        self.last = last
        self.working = working
    }

    /// From a conversation: the latest thinking (or words being written), the tool call running now and the last finished one.
    public init(messages: [ChatMessage], working: Bool, tail: Int = 700) {
        var thinking = ""
        var doing = ""
        var last = ""
        var seen = 0
        scan: for m in messages.reversed() where m.role == .assistant {
            seen += 1
            for p in m.parts.reversed() {
                switch p.kind {
                case .thinking, .text:
                    if thinking.isEmpty, !p.text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { thinking = p.text }
                case .tool:
                    let words = LiveAction.words(tool: p.tool, input: p.input, summary: p.summary)
                    if !p.done { if doing.isEmpty { doing = words } } else if last.isEmpty { last = words }
                default: break
                }
            }
            if (!thinking.isEmpty && !last.isEmpty) || seen >= 6 { break scan }
        }
        let trimmed = thinking.trimmingCharacters(in: .whitespacesAndNewlines)
        self.thinking = trimmed.count > tail ? "…" + String(trimmed.suffix(tail)) : trimmed
        self.doing = working ? doing : ""
        self.last = last
        self.working = working
    }
}

/// The chips above the live box: the planner, and each builder and reviewer that is at work.
public struct LiveAgent: Identifiable, Equatable, Sendable {
    public let id: String
    public let label: String
    /// manager, worker or reviewer.
    public let role: String
    public var isPlanner: Bool { role == "manager" }

    public init(id: String, label: String, role: String) {
        self.id = id
        self.label = label
        self.role = role
    }

    public static func chips(sessions: [WorkDetail.SessionRow], board: PieceBoard?, plannerSession: String) -> [LiveAgent] {
        var out: [LiveAgent] = []
        let planner = sessions.first { $0.role == "manager" }?.id ?? plannerSession
        if !planner.isEmpty { out.append(LiveAgent(id: planner, label: "Master", role: "manager")) }
        for role in ["worker", "reviewer"] {
            for s in sessions where s.role == role && !s.json.bool("exited") {
                let piece = board?.pieces.first { role == "worker" ? $0.builderSession == s.id : $0.reviewerSession == s.id }
                let name = role == "worker" ? "Journeyman" : "Inspector"
                out.append(LiveAgent(id: s.id, label: piece.map { "\(name): \($0.title)" } ?? name, role: role))
            }
        }
        return out
    }
}
