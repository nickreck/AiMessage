import Foundation

/// What one of the message's parts is drawn as: a single words-or-picture part, or a group of tool calls.
public enum MessageBlock: Identifiable, Equatable, Sendable {
    /// A part drawn on its own, by its index in the message.
    case part(Int)
    case group(ToolGroup)

    public var id: String {
        switch self {
        case .part(let i): return "p\(i)"
        case .group(let g): return "g\(g.id)"
        }
    }

    /// The message's parts as the thread draws them. Consecutive tool calls form one group. Reasoning
    /// and empty text are not drawn, so they do not break a run; any other visible part does.
    public static func blocks(in parts: [ChatPart]) -> [MessageBlock] {
        var out: [MessageBlock] = []
        var calls: [ChatPart] = []
        var start = 0
        func flush() {
            guard !calls.isEmpty else { return }
            out.append(.group(ToolGroup(calls: calls, firstIndex: start)))
            calls = []
        }
        for (i, p) in parts.enumerated() {
            switch p.kind {
            case .thinking:
                continue
            case .text where p.text.isEmpty:
                continue
            case .tool:
                if calls.isEmpty { start = i }
                calls.append(p)
            default:
                flush()
                out.append(.part(i))
            }
        }
        flush()
        return out
    }
}

extension MessageBlock {
    /// Every message's blocks, with the tool calls the agent made across several messages in a row joined into one
    /// group. The agent sends each step as a message of its own, so a run of calls between two replies would
    /// otherwise be a stack of one-call groups. A group joins the run before it when no visible message, text,
    /// picture or file sits between them; the run keeps its first call's id, so it is one group however it grows.
    /// The result has one entry per message: a message whose calls all joined an earlier group has none left.
    public static func thread(_ messages: [ChatMessage]) -> [[MessageBlock]] {
        var out = messages.map { blocks(in: $0.parts) }
        /// Where the group a following call would join sits: its message and its position in that message.
        var open: (message: Int, block: Int)?
        for (i, m) in messages.enumerated() {
            guard m.role == .assistant else {
                // A message from you, or a notice, ends the run. One that draws nothing is no message at all.
                if !out[i].isEmpty || m.role != .assistant { open = nil }
                continue
            }
            if out[i].isEmpty { continue }
            if let o = open, case .group(let joining) = out[i][0], case .group(let run) = out[o.message][o.block] {
                out[o.message][o.block] = .group(run.joined(by: joining))
                out[i].removeFirst()
                if out[i].isEmpty { continue }
            }
            if case .group = out[i][out[i].count - 1] { open = (i, out[i].count - 1) } else { open = nil }
        }
        return out
    }

    /// What a message animates on: which blocks it draws and which text has words. A call joining an
    /// existing group changes neither, so the rows do not spring while the thread scrolls to fit them.
    public static func animationKey(in parts: [ChatPart]) -> [String] {
        animationKey(blocks: blocks(in: parts), parts: parts)
    }

    /// The same, for blocks the thread has already worked out (see `thread`).
    public static func animationKey(blocks: [MessageBlock], parts: [ChatPart]) -> [String] {
        let ids = blocks.map(\.id)
        let words = parts.filter { $0.kind == .text }.map { $0.text.isEmpty ? "0" : "1" }
        return ids + words
    }
}

/// Tool calls the agent made one after another with nothing said in between. Drawn as one
/// collapsible group, so a burst of work reads as one thing instead of a row per call.
public struct ToolGroup: Identifiable, Equatable, Sendable {
    /// Where a call stands: still going, or finished with or without an error. The data has no
    /// queued or cancelled state, so none is shown.
    public enum State: Equatable, Sendable { case running, completed, failed }

    /// The calls, in the order the agent made them.
    public let calls: [ChatPart]
    /// The first call's id. Calls are only ever added to the end of a group, so the id stays put
    /// while the group grows and streams in; the part index stands in when a call has no id.
    public let id: String

    init(calls: [ChatPart], firstIndex: Int) {
        self.calls = calls
        self.id = calls.first.map { $0.toolID.isEmpty ? "#\(firstIndex)" : $0.toolID } ?? "#\(firstIndex)"
    }

    private init(calls: [ChatPart], id: String) {
        self.calls = calls
        self.id = id
    }

    /// This group followed by the calls of `later`, under this group's id.
    func joined(by later: ToolGroup) -> ToolGroup { ToolGroup(calls: calls + later.calls, id: id) }

    /// The group's overall state: running while any call is, else failed if any failed, else completed.
    public var state: State {
        if calls.contains(where: { !$0.done }) { return .running }
        if calls.contains(where: \.isError) { return .failed }
        return .completed
    }

    public static func state(of call: ChatPart) -> State {
        if !call.done { return .running }
        return call.isError ? .failed : .completed
    }

    /// "1 call" or "5 calls", for the group's header.
    public var countLabel: String { "\(calls.count) \(calls.count == 1 ? "call" : "calls")" }

    public var failedCount: Int { calls.filter { $0.done && $0.isError }.count }
    public var runningCount: Int { calls.filter { !$0.done }.count }

    /// The kind of work a tool does, from its name. Anything unknown keeps its own name.
    public enum Kind: Hashable, Sendable {
        case command, read, search, edit, subagent, web
        case other(String)

        public init(tool: String) {
            switch tool {
            case "Bash": self = .command
            case "Read", "NotebookRead": self = .read
            case "Grep", "Glob", "LS": self = .search
            case "Edit", "MultiEdit", "Write", "NotebookEdit": self = .edit
            case "Agent", "Task": self = .subagent
            case "WebFetch", "WebSearch": self = .web
            default: self = .other(tool)
            }
        }
    }

    /// One phrase per kind of work, in the order it first appears: "Ran 3 commands, read 2 files".
    public var summary: String {
        var order: [Kind] = []
        var counts: [Kind: Int] = [:]
        for call in calls {
            let k = Kind(tool: call.tool)
            if counts[k] == nil { order.append(k) }
            counts[k, default: 0] += 1
        }
        let phrases = order.map { k -> String in
            let n = counts[k] ?? 0
            func count(_ one: String, _ many: String) -> String { "\(n) \(n == 1 ? one : many)" }
            switch k {
            case .command: return "ran " + count("command", "commands")
            case .read: return "read " + count("file", "files")
            case .search: return "ran " + count("search", "searches")
            case .edit: return "made " + count("edit", "edits")
            case .subagent: return "started " + count("subagent", "subagents")
            case .web: return "made " + count("web request", "web requests")
            case .other(let name): return "\(name) × \(n)"
            }
        }
        guard let first = phrases.first else { return "" }
        return ([first.prefix(1).uppercased() + first.dropFirst()] + phrases.dropFirst()).joined(separator: ", ")
    }
}
