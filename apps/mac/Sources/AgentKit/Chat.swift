import Foundation

/// One block of a chat message: words, hidden reasoning, or a tool call with its result.
public struct ChatPart: Equatable, Sendable {
    public enum Kind: String, Sendable { case text, thinking, tool }
    public var kind: Kind
    public var text: String
    public var toolID: String
    public var tool: String
    public var summary: String
    public var input: String
    public var result: String
    public var done: Bool
    public var isError: Bool

    init(_ j: JSON) {
        kind = Kind(rawValue: j.str("type")) ?? .text
        text = j.str("text")
        toolID = j.str("tool_id")
        tool = j.str("tool")
        summary = j.str("summary")
        input = j.str("input")
        result = j.str("result")
        done = j.bool("done")
        isError = j.bool("is_error")
    }
}

/// One bubble in the thread.
public struct ChatMessage: Identifiable, Equatable, Sendable {
    public enum Role: String, Sendable { case user, assistant, system }
    public let id: String
    public var role: Role
    public var parts: [ChatPart]
    public var streaming: Bool
    /// Set on a user message once the agent has started answering it.
    public var delivered: Bool
    public var at: Date?

    init?(_ j: JSON) {
        let id = j.str("id")
        guard !id.isEmpty else { return nil }
        self.id = id
        role = Role(rawValue: j.str("role")) ?? .system
        parts = j.list("parts").map(ChatPart.init)
        streaming = j.bool("streaming")
        delivered = j.bool("delivered")
        at = SessionOrder.date(j.str("at"))
    }

    /// The words of the message, ignoring tool calls and reasoning.
    public var text: String {
        parts.filter { $0.kind == .text }.map(\.text).joined(separator: "\n\n")
    }

    /// True once there is something to show besides an empty reasoning block.
    public var hasContent: Bool {
        parts.contains { ($0.kind == .text && !$0.text.isEmpty) || $0.kind == .tool }
    }
}

/// A tool call waiting for the user to allow or deny it.
public struct ChatPermission: Identifiable, Equatable, Sendable {
    public let id: String
    public var tool: String
    public var summary: String

    init?(_ j: JSON) {
        let id = j.str("id")
        guard !id.isEmpty else { return nil }
        self.id = id
        tool = j.str("tool")
        summary = j.str("summary")
    }
}

/// A conversation as the daemon describes it: a snapshot, then numbered changes.
///
/// Changes that arrive before the snapshot are held and applied after it, those already
/// inside the snapshot are skipped, and a change that skips a number reports a gap so the
/// caller fetches a fresh snapshot instead of drawing a thread with a hole in it.
public struct ChatState: Equatable, Sendable {
    public private(set) var messages: [ChatMessage] = []
    public private(set) var working = false
    public private(set) var permissions: [ChatPermission] = []
    public private(set) var costUSD = 0.0
    public private(set) var model = ""
    public private(set) var exited = false
    public private(set) var exitCode = 0
    public private(set) var seq = 0
    /// Names the agent process the thread comes from; a restarted agent has a new one.
    public private(set) var epoch = ""
    public private(set) var loaded = false
    /// Changes that arrived before the snapshot, kept as JSON text so the state stays a plain value.
    private var queued: [Data] = []
    private var index: [String: Int] = [:]

    public init() {}

    public enum Applied: Equatable, Sendable {
        case applied
        /// Already known, or held until the snapshot arrives.
        case skipped
        /// A change was missed: fetch the snapshot again.
        case gap
    }

    /// Replaces everything with a snapshot, then replays what arrived while it was on its way.
    @discardableResult
    public mutating func load(_ snap: JSON) -> Applied {
        let held = queued.compactMap { try? JSONSerialization.jsonObject(with: $0) as? JSON }
        self = ChatState()
        for m in snap.list("messages").compactMap(ChatMessage.init) { put(m) }
        permissions = snap.list("permissions").compactMap(ChatPermission.init)
        working = snap.str("status") == "working"
        costUSD = snap.double("cost_usd") ?? 0
        model = snap.str("model")
        exited = snap.bool("exited")
        exitCode = Int(snap.int("code") ?? 0)
        seq = Int(snap.int("seq") ?? 0)
        epoch = snap.str("epoch")
        loaded = true
        var result = Applied.applied
        for e in held where apply(e) == .gap { result = .gap }
        return result
    }

    /// Applies one change from the event stream.
    @discardableResult
    public mutating func apply(_ event: JSON) -> Applied {
        guard loaded else {
            if let data = try? JSONSerialization.data(withJSONObject: event) { queued.append(data) }
            if queued.count > 2000 { queued.removeFirst(queued.count - 2000) }
            return .skipped
        }
        if event.str("epoch") != epoch { return .gap }
        let n = Int(event.int("seq") ?? 0)
        if n <= seq { return .skipped }
        if n != seq + 1 { return .gap }
        seq = n
        switch event.str("type") {
        case "message":
            if let m = ChatMessage(event.obj("message")) { put(m) }
        case "status":
            working = event.str("status") == "working"
            costUSD += event.obj("result").double("cost_usd") ?? 0
        case "permission":
            if let p = ChatPermission(event.obj("permission")), !permissions.contains(where: { $0.id == p.id }) {
                permissions.append(p)
            }
        case "resolved":
            permissions.removeAll { $0.id == event.str("id") }
        case "exit":
            exited = true
            exitCode = Int(event.int("code") ?? 0)
            working = false
            permissions = []
        default:
            break
        }
        return .applied
    }

    /// Forgets the thread, for a session that is about to be reloaded.
    public mutating func reset() { self = ChatState() }

    private mutating func put(_ m: ChatMessage) {
        if let i = index[m.id] {
            messages[i] = m
        } else {
            index[m.id] = messages.count
            messages.append(m)
        }
    }

    /// The user message the "Delivered" caption belongs under: the last one, once the
    /// agent has taken it, and only while nothing has been said back since.
    public var deliveredID: String? {
        guard let last = messages.last(where: { $0.role != .system }), last.role == .user, last.delivered else { return nil }
        return last.id
    }

    /// Whether to show the typing dots: the agent is working but has not written anything visible yet.
    public var typing: Bool {
        guard working else { return false }
        guard let last = messages.last(where: { $0.role != .system }) else { return true }
        return last.role == .user || (last.role == .assistant && last.streaming && !last.hasContent)
    }
}

/// Splits a message into prose and fenced code, so code can be drawn in its own box.
public enum ChatText {
    public struct Segment: Equatable, Sendable {
        public let code: Bool
        public let text: String
        public let language: String
    }

    /// An unclosed fence (the reply is still streaming) counts as code to the end.
    public static func segments(_ text: String) -> [Segment] {
        var out: [Segment] = []
        var buffer: [Substring] = []
        var inFence = false
        var language = ""
        func flush() {
            let body = buffer.joined(separator: "\n")
            buffer = []
            let trimmed = inFence ? body : body.trimmingCharacters(in: .whitespacesAndNewlines)
            if inFence || !trimmed.isEmpty { out.append(Segment(code: inFence, text: trimmed, language: language)) }
        }
        for line in text.split(separator: "\n", omittingEmptySubsequences: false) {
            let t = line.trimmingCharacters(in: .whitespaces)
            if t.hasPrefix("```") {
                flush()
                inFence.toggle()
                language = inFence ? String(t.dropFirst(3)).trimmingCharacters(in: .whitespaces) : ""
            } else {
                buffer.append(line)
            }
        }
        flush()
        return out
    }
}
