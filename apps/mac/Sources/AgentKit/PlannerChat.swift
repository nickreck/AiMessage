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
}
