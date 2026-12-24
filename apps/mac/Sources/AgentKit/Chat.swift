import Foundation

/// Tokens by kind.
public struct ChatUsage: Equatable, Sendable {
    public var input: Int64 = 0
    public var output: Int64 = 0
    public var cacheRead: Int64 = 0
    public var cacheCreate: Int64 = 0

    public init() {}

    init(_ j: JSON) {
        input = j.int("input") ?? 0
        output = j.int("output") ?? 0
        cacheRead = j.int("cache_read") ?? 0
        cacheCreate = j.int("cache_create") ?? 0
    }

    public var total: Int64 { input + output + cacheRead + cacheCreate }
}

/// One block of a chat message: words, hidden reasoning, or a tool call with its result.
public struct ChatPart: Equatable, Sendable {
    public enum Kind: String, Sendable { case text, thinking, tool, image, file }
    public var kind: Kind
    public var text: String
    public var toolID: String
    public var tool: String
    public var summary: String
    public var input: String
    public var result: String
    public var done: Bool
    public var isError: Bool
    /// A background command the agent has been told ended.
    public var finished: Bool
    /// An attachment: what it is called, where the daemon keeps it and its type.
    public var name: String
    public var path: String
    public var mime: String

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
        finished = j.bool("finished")
        name = j.str("name")
        path = j.str("path")
        mime = j.str("mime")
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
    /// Who a user message came from when it was not the owner: "manager", "worker" or "system".
    /// Empty for the owner.
    public var source: String
    public var at: Date?

    init?(_ j: JSON) {
        let id = j.str("id")
        guard !id.isEmpty else { return nil }
        self.id = id
        role = Role(rawValue: j.str("role")) ?? .system
        parts = j.list("parts").map(ChatPart.init)
        streaming = j.bool("streaming")
        delivered = j.bool("delivered")
        source = j.str("source")
        at = SessionOrder.date(j.str("at"))
    }

    /// The words of the message, ignoring tool calls and reasoning.
    public var text: String {
        parts.filter { $0.kind == .text }.map(\.text).joined(separator: "\n\n")
    }

    /// True once there is something to show besides an empty reasoning block.
    public var hasContent: Bool {
        parts.contains { ($0.kind == .text && !$0.text.isEmpty) || $0.kind != .thinking }
    }
}

/// One choice of a question an agent asks.
public struct ChatOption: Equatable, Sendable {
    public var label: String
    public var detail: String

    init(_ j: JSON) {
        label = j.str("label")
        detail = j.str("description")
    }
}

/// One question an agent asks the user, with options to pick from.
public struct ChatQuestion: Equatable, Sendable {
    public var question: String
    public var header: String
    public var options: [ChatOption]
    public var multiSelect: Bool

    init(_ j: JSON) {
        question = j.str("question")
        header = j.str("header")
        options = j.list("options").map(ChatOption.init)
        multiSelect = j.bool("multi_select")
    }
}

/// A tool call waiting for the user to allow or deny it, or, when `questions` is not empty,
/// an agent asking the user something and waiting for the answers.
public struct ChatPermission: Identifiable, Equatable, Sendable {
    public let id: String
    public var tool: String
    public var summary: String
    public var questions: [ChatQuestion]

    init?(_ j: JSON) {
        let id = j.str("id")
        guard !id.isEmpty else { return nil }
        self.id = id
        tool = j.str("tool")
        summary = j.str("summary")
        questions = j.list("questions").map(ChatQuestion.init)
    }

    public var isQuestion: Bool { !questions.isEmpty }
}

/// What the user has picked so far for a set of questions, and when it can be sent.
public struct ChatAnswers: Equatable, Sendable {
    public private(set) var picked: [String: [String]] = [:]
    public private(set) var other: [String: String] = [:]

    public init() {}

    /// Chooses an option. A single-choice question keeps one; a multi-choice one toggles.
    public mutating func pick(_ q: ChatQuestion, _ label: String) {
        var now = picked[q.question] ?? []
        if q.multiSelect {
            if let i = now.firstIndex(of: label) { now.remove(at: i) } else { now.append(label) }
        } else {
            now = now == [label] ? [] : [label]
            other[q.question] = nil // choosing an option replaces typing your own
        }
        picked[q.question] = now
    }

    /// Types an answer of one's own, which stands in for the options on a single-choice question.
    public mutating func write(_ q: ChatQuestion, _ text: String) {
        other[q.question] = text
        if !q.multiSelect, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty { picked[q.question] = [] }
    }

    public func isPicked(_ q: ChatQuestion, _ label: String) -> Bool { picked[q.question]?.contains(label) == true }

    /// The answer to one question: the chosen labels joined by commas, plus anything typed.
    public func answer(_ q: ChatQuestion) -> String {
        var parts = picked[q.question] ?? []
        let typed = (other[q.question] ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
        if !typed.isEmpty { parts.append(typed) }
        return parts.joined(separator: ", ")
    }

    public func complete(for questions: [ChatQuestion]) -> Bool {
        !questions.isEmpty && questions.allSatisfy { !answer($0).isEmpty }
    }

    /// The reply the daemon expects: the answer to each question, keyed by the question's text.
    public func reply(for questions: [ChatQuestion]) -> [String: String] {
        Dictionary(uniqueKeysWithValues: questions.map { ($0.question, answer($0)) })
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
    /// Tokens used so far, by kind, over the whole conversation.
    public private(set) var usage = ChatUsage()
    /// Tokens the latest request carried, and how many the model can take: how full the conversation is.
    public private(set) var context: Int64 = 0
    public private(set) var contextWindow: Int64 = 0
    /// How the agent decides whether to ask before a tool runs (default, acceptEdits, plan, ...).
    public private(set) var permissionMode = ""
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

    /// The most messages the thread holds at once. Scrolling loads more at one end and drops
    /// the same number from the other, so a very long conversation stays light to draw.
    public static let windowCap = 150
    /// How many messages the first snapshot asks for.
    public static let initialLimit = 60
    /// How many messages one page of scrolling asks for. `initialLimit` plus a page fits the cap.
    public static let pageSize = 50

    /// Messages exist before the first one held.
    public private(set) var hasOlder = false
    /// Messages exist after the last one held: the window has been scrolled away from the live end.
    public private(set) var hasNewer = false
    /// The slash commands the agent offers, as it last told the daemon.
    public private(set) var commands: [ChatCommand] = []
    /// Messages dropped from the window that the running-work strip still needs (see `needsActivity`).
    public private(set) var active: [ChatMessage] = []

    /// What `ChatActivity.running` should scan: the window plus what fell out of it but is still running.
    public var activityMessages: [ChatMessage] { active.isEmpty ? messages : active + messages }

    public init() {}

    /// The same rule as the daemon's `NeedsActivity`: a tool call without a result, a command
    /// started in the background that has not finished, or a call that stops one.
    public static func needsActivity(_ m: ChatMessage) -> Bool {
        m.parts.contains { p in
            guard p.kind == .tool else { return false }
            if !p.done || p.tool == "KillShell" || p.tool == "TaskStop" { return true }
            guard p.tool == "Bash", !p.finished, let data = p.input.data(using: .utf8),
                  let args = try? JSONSerialization.jsonObject(with: data) as? [String: Any] else { return false }
            return (args["run_in_background"] as? Bool) == true
        }
    }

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
        hasOlder = snap.bool("has_older")
        active = snap.list("active").compactMap(ChatMessage.init)
        permissions = snap.list("permissions").compactMap(ChatPermission.init)
        working = snap.str("status") == "working"
        costUSD = snap.double("cost_usd") ?? 0
        usage = ChatUsage(snap.obj("usage"))
        context = snap.int("context") ?? 0
        contextWindow = snap.int("context_window") ?? 0
        permissionMode = snap.str("permission_mode")
        model = snap.str("model")
        commands = snap.list("commands").compactMap(ChatCommand.init)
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
        // The daemon starts a new agent in place of the one being followed: fetch its thread.
        if event.str("type") == "reset" { return .gap }
        if event.str("epoch") != epoch { return .gap }
        let n = Int(event.int("seq") ?? 0)
        if n <= seq { return .skipped }
        if n != seq + 1 { return .gap }
        seq = n
        switch event.str("type") {
        case "message":
            if let m = ChatMessage(event.obj("message")) { live(m) }
        case ChatCoalescer.superseded:
            break
        case "status":
            working = event.str("status") == "working"
            // The daemon sends the running totals with the change that ends a turn.
            if let totals = event["totals"] as? JSON { applyTotals(totals) }
        case "totals":
            // Sent while a turn runs, so the cost moves before the turn ends.
            if let totals = event["totals"] as? JSON { applyTotals(totals) }
        case "info":
            if !event.str("model").isEmpty { model = event.str("model") }
            if !event.str("permission_mode").isEmpty { permissionMode = event.str("permission_mode") }
        case "commands":
            // The whole list: it replaces what was held, and none means the agent offers none.
            commands = event.list("commands").compactMap(ChatCommand.init)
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

    private mutating func applyTotals(_ totals: JSON) {
        costUSD = totals.double("cost_usd") ?? costUSD
        usage = ChatUsage(totals.obj("usage"))
        context = totals.int("context") ?? context
        contextWindow = totals.int("context_window") ?? contextWindow
    }

    /// Forgets the thread, for a session that is about to be reloaded.
    public mutating func reset() { self = ChatState() }

    /// A message from the event stream: updates it where it is held, adds a new one only at the
    /// live end of the thread.
    private mutating func live(_ m: ChatMessage) {
        if index[m.id] != nil {
            put(m)
        } else if let i = active.firstIndex(where: { $0.id == m.id }) {
            if ChatState.needsActivity(m) { active[i] = m } else { active.remove(at: i) }
        } else if !hasNewer {
            put(m)
            if messages.count > ChatState.windowCap { dropFront(messages.count - ChatState.windowCap) }
        }
    }

    /// Adds an older page at the front. Returns false when it held nothing new.
    @discardableResult
    public mutating func prepend(_ page: JSON) -> Bool {
        let fresh = page.list("messages").compactMap(ChatMessage.init).filter { index[$0.id] == nil }
        hasOlder = page.bool("has_older")
        guard !fresh.isEmpty else { return false }
        active.removeAll { a in fresh.contains { $0.id == a.id } }
        messages = fresh + messages
        reindex()
        if messages.count > ChatState.windowCap { dropEnd(messages.count - ChatState.windowCap) }
        return true
    }

    /// Adds a newer page at the end. Returns true when the window now reaches the live end but the
    /// page is older than changes already applied, so the caller should fetch the thread again.
    @discardableResult
    public mutating func appendNewer(_ page: JSON) -> Bool {
        let fresh = page.list("messages").compactMap(ChatMessage.init).filter { index[$0.id] == nil }
        hasNewer = page.bool("has_newer")
        active.removeAll { a in fresh.contains { $0.id == a.id } }
        messages += fresh
        reindex()
        if messages.count > ChatState.windowCap { dropFront(messages.count - ChatState.windowCap) }
        return !hasNewer && Int(page.int("seq") ?? 0) < seq
    }

    private mutating func dropFront(_ n: Int) {
        keepActive(messages.prefix(n))
        messages.removeFirst(n)
        hasOlder = true
        reindex()
    }

    private mutating func dropEnd(_ n: Int) {
        keepActive(messages.suffix(n))
        messages.removeLast(n)
        hasNewer = true
        reindex()
    }

    private mutating func keepActive(_ dropped: ArraySlice<ChatMessage>) {
        active += dropped.filter { m in ChatState.needsActivity(m) && !active.contains { $0.id == m.id } }
    }

    private mutating func reindex() {
        index = Dictionary(uniqueKeysWithValues: messages.enumerated().map { ($1.id, $0) })
    }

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
        guard !hasNewer, let last = messages.last(where: { $0.role != .system }), last.role == .user, last.delivered else { return nil }
        return last.id
    }

    /// Whether to show the typing dots: the agent is working but has not written anything visible yet.
    public var typing: Bool {
        guard working, !hasNewer else { return false }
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

/// Block-level markdown for prose (fenced code is split off first by `ChatText.segments`).
public enum MarkdownBlock: Equatable, Sendable {
    case paragraph(String)
    case heading(level: Int, text: String)
    case item(marker: String, indent: Int, text: String)
    case quote(String)
    case rule
    case table(header: [String], rows: [[String]])

    /// Reads headings, bullet and numbered lists, block quotes and rules; other lines gather into paragraphs.
    public static func parse(_ text: String) -> [MarkdownBlock] {
        var out: [MarkdownBlock] = []
        var para: [String] = []
        var quote: [String] = []
        func flushPara() {
            if !para.isEmpty { out.append(.paragraph(para.joined(separator: "\n"))); para = [] }
        }
        func flushQuote() {
            if !quote.isEmpty { out.append(.quote(quote.joined(separator: "\n"))); quote = [] }
        }
        let lines = text.split(separator: "\n", omittingEmptySubsequences: false).map(String.init)
        var idx = 0
        while idx < lines.count {
            let line = lines[idx]
            idx += 1
            let t = line.trimmingCharacters(in: .whitespaces)
            if t.isEmpty { flushPara(); flushQuote(); continue }
            if t.contains("|"), idx < lines.count, isTableSeparator(lines[idx]) {
                let header = cells(t)
                if header.count >= 2 {
                    flushPara(); flushQuote()
                    idx += 1
                    var rows: [[String]] = []
                    while idx < lines.count {
                        let r = lines[idx].trimmingCharacters(in: .whitespaces)
                        if r.isEmpty || !r.contains("|") { break }
                        var c = cells(r)
                        if c.count < header.count { c += Array(repeating: "", count: header.count - c.count) }
                        rows.append(Array(c.prefix(header.count)))
                        idx += 1
                    }
                    out.append(.table(header: header, rows: rows))
                    continue
                }
            }
            if t.hasPrefix(">") {
                flushPara()
                quote.append(String(t.dropFirst()).trimmingCharacters(in: .whitespaces))
                continue
            }
            flushQuote()
            if let h = heading(t) { flushPara(); out.append(h); continue }
            if t.count >= 3, t.allSatisfy({ $0 == "-" || $0 == "*" || $0 == "_" }), Set(t).count == 1 {
                flushPara(); out.append(.rule); continue
            }
            if let i = item(line) { flushPara(); out.append(i); continue }
            para.append(line)
        }
        flushPara(); flushQuote()
        return out
    }

    private static func cells(_ line: String) -> [String] {
        var t = line.trimmingCharacters(in: .whitespaces)
        if t.hasPrefix("|") { t.removeFirst() }
        if t.hasSuffix("|") && !t.hasSuffix("\\|") { t.removeLast() }
        var out: [String] = [], cur = ""
        var prev: Character = " "
        for ch in t {
            if ch == "|" && prev != "\\" { out.append(cur.trimmingCharacters(in: .whitespaces)); cur = "" }
            else if ch == "|" { cur.removeLast(); cur.append(ch) }
            else { cur.append(ch) }
            prev = ch
        }
        out.append(cur.trimmingCharacters(in: .whitespaces))
        return out
    }

    private static func isTableSeparator(_ line: String) -> Bool {
        let t = line.trimmingCharacters(in: .whitespaces)
        guard t.contains("-"), t.contains("|") else { return false }
        let c = cells(t)
        return c.count >= 2 && c.allSatisfy { !$0.isEmpty && $0.allSatisfy { "-: ".contains($0) } && $0.contains("-") }
    }

    private static func heading(_ t: String) -> MarkdownBlock? {
        let hashes = t.prefix { $0 == "#" }.count
        guard (1...6).contains(hashes), t.dropFirst(hashes).first == " " else { return nil }
        return .heading(level: hashes, text: t.dropFirst(hashes).trimmingCharacters(in: .whitespaces))
    }

    private static func item(_ line: String) -> MarkdownBlock? {
        let lead = line.prefix { $0 == " " || $0 == "\t" }
        let indent = lead.reduce(0) { $0 + ($1 == "\t" ? 4 : 1) } / 2
        let rest = line.dropFirst(lead.count)
        if let f = rest.first, "-*+".contains(f), rest.dropFirst().first == " " {
            return .item(marker: "\u{2022}", indent: indent, text: rest.dropFirst(2).trimmingCharacters(in: .whitespaces))
        }
        let digits = rest.prefix { $0.isNumber }
        if !digits.isEmpty, digits.count <= 9 {
            let after = rest.dropFirst(digits.count)
            if let d = after.first, d == "." || d == ")", after.dropFirst().first == " " {
                return .item(marker: "\(digits).", indent: indent, text: after.dropFirst(2).trimmingCharacters(in: .whitespaces))
            }
        }
        return nil
    }
}

/// Dollar text with thousands commas, e.g. "$1,234.50".
public enum Money {
    public static func usd(_ value: Double, digits: Int = 2) -> String {
        let fixed = String(format: "%.\(digits)f", abs(value))
        let parts = fixed.split(separator: ".", maxSplits: 1, omittingEmptySubsequences: false)
        var whole = ""
        for (i, c) in String(parts[0]).enumerated() {
            if i > 0, (parts[0].count - i) % 3 == 0 { whole.append(",") }
            whole.append(c)
        }
        var out = (value < 0 ? "-$" : "$") + whole
        if parts.count > 1 { out += "." + parts[1] }
        return out
    }
}

/// How the status strip words things, kept apart from the view so it can be tested.
public enum ChatFormat {
    /// A real small cost never shows as $0.00.
    public static func cost(_ usd: Double) -> String {
        if usd <= 0 { return "$0.00" }
        if usd < 0.005 { return "<$0.01" }
        return Money.usd(usd)
    }

    /// 950 -> "950", 12_400 -> "12.4k", 1_250_000 -> "1.3M".
    public static func tokens(_ n: Int64) -> String {
        let v = Double(n)
        if n < 1_000 { return "\(n)" }
        if n < 100_000 { return String(format: "%.1fk", v / 1_000).replacingOccurrences(of: ".0k", with: "k") }
        if n < 1_000_000 { return "\(Int((v / 1_000).rounded()))k" }
        return String(format: "%.1fM", v / 1_000_000).replacingOccurrences(of: ".0M", with: "M")
    }

    /// The share of the model's context window in use, 0 to 1, or nil when the window is not known.
    public static func contextFraction(used: Int64, window: Int64) -> Double? {
        window > 0 ? min(1, max(0, Double(used) / Double(window))) : nil
    }

    /// The agent's permission mode as a person would say it.
    /// The modes a person can switch a conversation between, with what each one means.
    public static let modes: [(id: String, detail: String)] = [
        ("default", "Asks before edits and commands"),
        ("acceptEdits", "Edits files without asking"),
        ("plan", "Plans only, changes nothing"),
        ("auto", "Your auto-mode rules decide"),
    ]

    public static func mode(_ raw: String) -> String {
        switch raw {
        case "": return ""
        case "default": return "Asks first"
        case "acceptEdits": return "Auto-edits"
        case "plan": return "Plan only"
        case "bypassPermissions": return "No prompts"
        case "dontAsk": return "Never asks"
        case "auto": return "Auto"
        default: return raw
        }
    }
}

/// A slash command an agent offers. `name` has no leading slash.
public struct ChatCommand: Equatable, Sendable, Identifiable {
    public let name: String
    public let description: String
    public let hint: String
    public var id: String { name }

    public init(name: String, description: String = "", hint: String = "") {
        self.name = name
        self.description = description
        self.hint = hint
    }

    init?(_ j: JSON) {
        let n = j.str("name")
        guard !n.isEmpty else { return nil }
        self.init(name: n, description: j.str("description"), hint: j.str("hint"))
    }

    /// The commands to suggest for what is typed in the composer: none unless the text starts with
    /// a slash and is still on the command's name (no space yet). Names starting with the typed
    /// letters come first, then names that merely contain them.
    public static func suggestions(_ commands: [ChatCommand], for text: String) -> [ChatCommand] {
        guard text.hasPrefix("/"), !text.contains(where: { $0.isWhitespace }) else { return [] }
        let q = text.dropFirst().lowercased()
        if q.isEmpty { return commands }
        let starts = commands.filter { $0.name.lowercased().hasPrefix(q) }
        let inside = commands.filter { !$0.name.lowercased().hasPrefix(q) && $0.name.lowercased().contains(q) }
        return starts + inside
    }
}

/// Which suggested command is highlighted in the composer, and whether the list was dismissed.
public struct CommandPicker: Equatable, Sendable {
    public private(set) var index = 0
    private var dismissedAt: String?

    public init() {}

    /// The list shows when there are suggestions and it was not dismissed for this very text.
    public func showing(_ text: String, count: Int) -> Bool { count > 0 && dismissedAt != text }

    /// The text changed: the first row is highlighted again and a dismissed list may come back.
    public mutating func textChanged() {
        index = 0
        dismissedAt = nil
    }

    /// Moves the highlight up (-1) or down (1), staying within the list.
    public mutating func move(_ delta: Int, count: Int) {
        guard count > 0 else { index = 0; return }
        index = min(max(index + delta, 0), count - 1)
    }

    /// Hides the list until the text changes.
    public mutating func dismiss(_ text: String) { dismissedAt = text }

    /// The highlighted command, clamped in case the list shrank.
    public func highlighted(in list: [ChatCommand]) -> ChatCommand? {
        list.isEmpty ? nil : list[min(index, list.count - 1)]
    }
}
