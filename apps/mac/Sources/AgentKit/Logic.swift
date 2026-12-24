import Foundation

/// Pure helpers that the app and its tests share.

/// Whether two decoded JSON objects hold the same values, so a reload that brings nothing new publishes nothing.
public func sameJSON(_ a: JSON, _ b: JSON) -> Bool { NSDictionary(dictionary: a).isEqual(to: b) }

/// Reads a keymap setting (decoded by JSONSerialization, so values are NSArray) into [String: [String]].
public func parseKeymap(_ raw: Any?) -> [String: [String]] {
    guard let dict = raw as? [String: Any] else { return [:] }
    var out: [String: [String]] = [:]
    for (action, value) in dict {
        if let list = value as? [Any] {
            let keys = list.compactMap { $0 as? String }.filter { !$0.isEmpty }
            if !keys.isEmpty { out[action] = keys }
        } else if let one = value as? String, !one.isEmpty {
            out[action] = [one]
        }
    }
    return out
}

/// Defaults overlaid with the user's bindings.
public func mergeKeymap(_ defaults: [String: [String]], _ custom: [String: [String]]) -> [String: [String]] {
    var map = defaults
    for (k, v) in custom { map[k] = v }
    return map
}

/// Splits "n, cmd+n" into ["n", "cmd+n"].
public func splitBindings(_ text: String) -> [String] {
    text.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
}

/// Compare mode: one session per tool, with a model that fits the tool.
public enum Compare {
    public static let tools = ["claude", "grok"]

    /// The tool a model name belongs to, or "" when it doesn't say (mirrors the CLI).
    public static func modelTool(_ model: String) -> String {
        let m = model.lowercased()
        if m.contains("claude") || m.hasPrefix("opus") || m.hasPrefix("sonnet")
            || m.hasPrefix("haiku") || m.hasPrefix("fable") {
            return "claude"
        }
        if m.contains("grok") { return "grok" }
        return ""
    }

    /// The model to send for a tool: cleared when it belongs to the other tool.
    public static func model(_ model: String, for tool: String) -> String {
        let owner = modelTool(model)
        return !owner.isEmpty && owner != tool ? "" : model
    }

    /// "fix bug" becomes "fix bug (claude)". An empty name stays empty so the daemon names it.
    public static func name(_ name: String, tool: String) -> String {
        name.isEmpty ? "" : "\(name) (\(tool))"
    }
}

/// Number text for a settings field: whole numbers without ".0", nil when unset.
public func numberText(_ n: NSNumber?) -> String {
    guard let n else { return "" }
    let d = n.doubleValue
    return d == d.rounded() && abs(d) < 1e15 ? String(n.int64Value) : String(d)
}

/// Parses a non-negative number from a text field. Empty means "unset" (nil, valid).
public func parseAmount(_ text: String) -> (value: Double?, valid: Bool) {
    let t = text.trimmingCharacters(in: .whitespaces)
    if t.isEmpty { return (nil, true) }
    guard let d = Double(t), d >= 0, d.isFinite else { return (nil, false) }
    return (d, true)
}

/// Dollar text that never invents a zero: missing or "unavailable" stays unavailable.
public func spendText(_ raw: String) -> String {
    raw.isEmpty || raw == "unavailable" ? "unavailable" : raw
}

public func formatSeconds(_ s: Int64) -> String {
    let h = s / 3600, m = (s % 3600) / 60
    return h > 0 ? "\(h)h \(m)m" : "\(m)m"
}

/// How a status or budget reads: maps to a theme colour in the app.
public enum Tone: String, Sendable {
    case good, wait, bad, quiet
}

/// One tool's line in the budget bar, from one entry of GET /v1/budget "tools".
public struct BudgetLine: Sendable {
    public let name: String
    public let ratio: Double?
    public let tone: Tone
    public let spendLabel: String
    public let tokens: Int64
    public let spendBudget: Double?
    public let tokenBudget: Int64?
    /// The periods this tool's limit is counted over: Claude's 5 hour and weekly windows, a month for the rest.
    public let windows: [BudgetWindow]

    public init(_ tool: JSON) {
        let raw = tool.str("tool")
        name = raw.prefix(1).uppercased() + raw.dropFirst()
        ratio = tool.double("spend_ratio") ?? tool.double("token_ratio")
        switch tool.str("level") {
        case "over": tone = .bad
        case "warn": tone = .wait
        default: tone = .good
        }
        spendLabel = spendText(tool.str("spend"))
        tokens = tool.int("total_tokens") ?? 0
        spendBudget = tool.double("spend_budget")
        tokenBudget = tool.int("token_budget")
        windows = tool.list("windows").map(BudgetWindow.init)
    }

    public var hasBudget: Bool { ratio != nil }

    public var percentText: String {
        guard let ratio else { return "" }
        return "\(Int((ratio * 100).rounded()))%"
    }

    /// Spend text for a line without a budget; never "$0.00" for missing spend.
    public var spendDisplay: String { spendLabel == "unavailable" ? "spend unavailable" : spendLabel }
}

/// One limit window of a tool (GET /v1/budget tools[].windows[]), measured either in dollars or in tokens.
public struct BudgetWindow: Sendable {
    public let id: String
    public let label: String
    public let spendLabel: String
    public let tokens: Int64
    public let spendBudget: Double?
    public let tokenBudget: Int64?
    public let spendRatio: Double?
    public let tokenRatio: Double?
    public let resetsAt: String
    /// Share of the provider's own limit used (0-100), as Claude itself reports it.
    public let usedPercent: Double?

    public init(_ w: JSON) {
        id = w.str("id")
        label = w.str("label")
        spendLabel = spendText(w.str("spend"))
        tokens = w.int("total_tokens") ?? 0
        spendBudget = w.double("spend_budget")
        tokenBudget = w.int("token_budget")
        spendRatio = w.double("spend_ratio")
        tokenRatio = w.double("token_ratio")
        resetsAt = w.str("resets_at")
        usedPercent = w.double("used_percent")
    }

    /// Whole percent of the provider's limit still left; nil until it has been reported.
    public var percentLeft: Int? { usedPercent.map { max(0, min(100, Int((100 - $0).rounded()))) } }

    /// Fraction of the limit used in the chosen mode; nil without a limit (or, for cost, without a price).
    /// In token mode a configured token budget wins; otherwise the provider's own reported percentage stands in.
    public func ratio(tokenMode: Bool) -> Double? {
        tokenMode ? (tokenRatio ?? usedPercent.map { $0 / 100 }) : spendRatio
    }

    public func tone(tokenMode: Bool) -> Tone {
        guard let r = ratio(tokenMode: tokenMode) else { return .good }
        return r >= 1 ? .bad : r >= 0.8 ? .wait : .good
    }
}

/// "resets Jan 1": when the month ends. The daemon's `to` is the first instant
/// of the next month (exclusive), so a date on the 1st is the reset day itself;
/// any other date (a month's last-second timestamp, a day inside the month) maps
/// to the first of the month after. Only the calendar date as written is used, so
/// a local offset in the timestamp cannot shift the month.
public func resetsText(to iso: String) -> String {
    let parts = iso.prefix(10).split(separator: "-").compactMap { Int($0) }
    guard parts.count == 3, (1...12).contains(parts[1]), (1...31).contains(parts[2]) else { return "" }
    var month = parts[1]
    if parts[2] != 1 { month = month % 12 + 1 }
    let months = ["Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"]
    return "resets \(months[month - 1]) 1"
}

/// The glyph, words and tone of a session status.
public enum StatusGlyph {
    public static func symbol(_ status: String) -> String {
        switch status {
        case "working": return "●"
        case "waiting": return "◐"
        case "approval": return "!"
        case "finished": return "✓"
        case "stopped": return "■"
        default: return "○"
        }
    }

    public static func words(_ status: String) -> String {
        switch status {
        case "working": return "Working"
        case "waiting": return "Waiting for you"
        case "approval": return "Needs approval"
        case "finished": return "Finished"
        case "stopped": return "Stopped"
        default: return status.prefix(1).uppercased() + status.dropFirst()
        }
    }

    public static func tone(_ status: String) -> Tone {
        switch status {
        case "working", "finished": return .good
        case "waiting": return .wait
        case "approval": return .bad
        default: return .quiet
        }
    }
}

/// What the quit prompt says and which sessions count as busy. The daemon applies
/// the same rule when it waits for sessions to finish.
public enum QuitPolicy {
    /// A live session mid-turn or waiting on an approval.
    public static func isBusy(status: String, exited: Bool) -> Bool {
        !exited && (status == "working" || status == "approval")
    }

    /// Whether quitting this app should also stop the daemon: only when no other Guild app is running,
    /// since a second copy (a build under test, say) shares the daemon and would close the first one.
    public static func stopsDaemon(otherGuildApps: Int) -> Bool { otherGuildApps == 0 }

    public static func title(names: [String]) -> String {
        names.count == 1 ? "\u{2018}\(names[0])\u{2019} is still working" : "\(names.count) errands are still running"
    }

    public static func detail(items: [(name: String, status: String)]) -> String {
        var lines = items.prefix(3).map { "\($0.name) (\($0.status == "approval" ? "needs approval" : "working"))" }
        if items.count > 3 { lines.append("and \(items.count - 3) more") }
        var text = lines.joined(separator: "\n")
        text += "\n\nQuit When Finished closes the window now and stops guild once every errand is done or waiting for you. "
        text += "Quit Now stops them; guild reopens them next time, but the step in progress is interrupted."
        if items.contains(where: { $0.status == "approval" }) {
            text += "\n\nAn errand waiting for approval keeps guild running until you answer it."
        }
        return text
    }
}

/// How the session list is ordered (the daemon uses the same rule): pinned first,
/// then sessions that need the user (approval "!", waiting, working), then the
/// rest, each group by the last time a prompt was sent, newest first.
public enum SessionOrder {
    public static func rank(_ status: String) -> Int {
        switch status {
        case "approval": return 0
        case "waiting": return 1
        case "working": return 2
        default: return 3
        }
    }

    /// Parses the daemon's RFC 3339 timestamps, with or without fractional seconds.
    public static func date(_ iso: String) -> Date? {
        if iso.isEmpty { return nil }
        return fractionalFormatter.date(from: iso) ?? plainFormatter.date(from: iso)
    }

    // Built once, as list builds call `date` per item; unsafe only to the checker: ISO8601DateFormatter is thread-safe and these are never mutated.
    nonisolated(unsafe) private static let fractionalFormatter: ISO8601DateFormatter = {
        let f = ISO8601DateFormatter()
        f.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return f
    }()
    nonisolated(unsafe) private static let plainFormatter = ISO8601DateFormatter()

    public static func sorted<T>(_ items: [T], pinned: (T) -> Bool, status: (T) -> String, prompted: (T) -> Date?) -> [T] {
        items.enumerated().sorted { a, b in
            let (x, y) = (a.element, b.element)
            if pinned(x) != pinned(y) { return pinned(x) }
            let (rx, ry) = (rank(status(x)), rank(status(y)))
            if rx != ry { return rx < ry }
            let (px, py) = (prompted(x) ?? .distantPast, prompted(y) ?? .distantPast)
            if px != py { return px > py }
            return a.offset < b.offset
        }.map(\.element)
    }
}

/// How a to-do reads in the list.
public enum TodoStyle {
    public static let priorities = ["None", "Low", "Medium", "High"]

    /// Whether a to-do's description can be saved: it needs one, unless it was already empty and
    /// is unchanged (an old to-do that only ever had a title).
    public static func canSave(original: String, description: String) -> Bool {
        !trimmed(description).isEmpty || trimmed(original) == trimmed(description)
    }

    /// The text fields an edit sends. A changed description clears the title, so the daemon names
    /// the to-do again from it, and clears any old prompt, so Run sends what the owner sees.
    public static func editFields(original: String, description: String) -> [String: String] {
        if trimmed(original) == trimmed(description) { return ["notes": description] }
        return ["notes": description, "title": "", "prompt": ""]
    }

    private static func trimmed(_ s: String) -> String { s.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// "!", "!!" or "!!!" for priority 1-3; empty for none.
    public static func marks(_ priority: Int) -> String {
        String(repeating: "!", count: max(0, min(priority, 3)))
    }

    /// One line about a to-do's linked session: its pull request, else its last commit, else its status.
    public static func linkSummary(name: String, status: String, prNumber: Int64, prState: String, commit: String, commitSubject: String) -> String {
        var parts = [name]
        if prNumber > 0 {
            parts.append("PR #\(prNumber) \(prState.lowercased())")
        } else if !commit.isEmpty {
            parts.append("\(commit) \(commitSubject)")
        } else {
            parts.append(StatusGlyph.words(status).lowercased())
        }
        return parts.joined(separator: " · ")
    }

    /// What "Plan as work" starts the Plan Work sheet with, from a to-do.
    public struct WorkPrefill: Equatable, Sendable {
        public var title: String
        public var objective: String
        public var repo: String
    }

    /// The Plan Work objective for a to-do: its prompt (or its notes) under the title, and the
    /// issue it came from, so the manager knows what success refers to.
    public static func workPrefill(title: String, notes: String, prompt: String, repo: String,
                                   issueNumber: Int64 = 0, issueURL: String = "") -> WorkPrefill {
        let title = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let prompt = prompt.trimmingCharacters(in: .whitespacesAndNewlines)
        let notes = notes.trimmingCharacters(in: .whitespacesAndNewlines)
        var parts = [title]
        let body = prompt.isEmpty ? notes : prompt
        if !body.isEmpty { parts.append(body) }
        if issueNumber > 0 { parts.append("This is GitHub issue #\(issueNumber)" + (issueURL.isEmpty ? "." : " (\(issueURL)).")) }
        return WorkPrefill(title: title, objective: parts.filter { !$0.isEmpty }.joined(separator: "\n\n"), repo: repo)
    }

    /// One line about the work item a to-do was planned as: its title and where it stands.
    public static func workLinkSummary(title: String, phase: String, closed: Bool) -> String {
        let state = (closed && !WorkPhase.isEnded(phase, closed: closed)) ? "closed" : WorkPhase.label(phase, closed: closed).lowercased()
        return "Commission: \(title) · \(state)"
    }

    /// Whether a to-do can still be planned as work: open, and not already linked to a work item.
    public static func canPlanAsWork(done: Bool, workID: String) -> Bool { !done && workID.isEmpty }

    /// Whether a to-do can be run as a task: open, and no open task already works on it.
    public static func canRun(done: Bool, linkedTaskOpen: Bool) -> Bool { !done && !linkedTaskOpen }

    /// The two ways to start work from a to-do.
    public enum Action: String, CaseIterable, Sendable {
        /// An agent works on it in the background, as a task; the list stays open.
        case runAsTask
        /// The new job wizard, filled in from it; a planner plans it first.
        case planAsJob

        public var title: String { self == .runAsTask ? "Run as errand" : "Plan as commission…" }
        public var symbol: String { self == .runAsTask ? "bolt" : "list.bullet.clipboard" }
        /// The key in the to-do list: Return runs it, w plans it.
        public var key: String { self == .runAsTask ? "⏎" : "w" }
        public var help: String {
            self == .runAsTask ? "Run as errand: an agent works on it in the background" : "Plan as commission: a master plans it, then it is built and reviewed"
        }
    }

    /// What a to-do offers, in order: Run as task and Plan as job, each while it still applies. A done to-do offers neither.
    public static func actions(done: Bool, workID: String, linkedTaskOpen: Bool) -> [Action] {
        var out: [Action] = []
        if canRun(done: done, linkedTaskOpen: linkedTaskOpen) { out.append(.runAsTask) }
        if canPlanAsWork(done: done, workID: workID) { out.append(.planAsJob) }
        return out
    }

    /// The buttons at the end of a to-do row, in the order of their fixed slots.
    public enum RowButton: CaseIterable, Sendable {
        case run, plan, createIssue, edit, delete
    }

    /// The slots of a row that hold a button. A row always reserves every `RowButton`, so the filled ones never move.
    public static func filledSlots(done: Bool, workID: String, linkedTaskOpen: Bool, repo: String, issueNumber: Int64) -> Set<RowButton> {
        let offered = actions(done: done, workID: workID, linkedTaskOpen: linkedTaskOpen)
        var out: Set<RowButton> = [.edit, .delete]
        if offered.contains(.runAsTask) { out.insert(.run) }
        if offered.contains(.planAsJob) { out.insert(.plan) }
        if canCreateIssue(done: done, repo: repo, issueNumber: issueNumber) { out.insert(.createIssue) }
        return out
    }

    /// The body of POST /v1/todos/{id}/run: model and tool only when a model is chosen, confirm_budget only when confirmed.
    public static func runBody(model: String, tool: String, confirm: Bool) -> JSON {
        var body: JSON = [:]
        if !model.isEmpty {
            body["model"] = model
            if !tool.isEmpty { body["tool"] = tool }
        }
        if confirm { body["confirm_budget"] = true }
        return body
    }

    /// The to-do list's subtitle: both ways, in plain words.
    public static let subtitle = "Run one as an errand and an agent works on it; merging its pull request finishes it. Or plan it as a commission: "
        + "a master plans it and delivering the commission finishes it. To-dos stay local until you pull GitHub issues or create one from a to-do; finishing a to-do closes its issue."

    /// Whether a to-do can get a GitHub issue: it is open, belongs to a repo and has no issue yet.
    public static func canCreateIssue(done: Bool, repo: String, issueNumber: Int64) -> Bool {
        !done && !repo.isEmpty && issueNumber <= 0
    }
}

/// A one-shot request to a view that may not be on screen yet (the Quick task panel under the New menu): the view takes it
/// when it appears or sees it change, and a request nobody took expires, so it never fires later by surprise.
public struct PendingRequest: Equatable, Sendable {
    public private(set) var token = 0
    public private(set) var isPending = false

    public init() {}

    /// Asks; returns the token to expire it with.
    @discardableResult
    public mutating func request() -> Int {
        token += 1
        isPending = true
        return token
    }

    /// Takes the request if there is one: true once per request.
    public mutating func take() -> Bool {
        guard isPending else { return false }
        isPending = false
        return true
    }

    /// Drops the request `token` names if it is still waiting; a newer request is left alone.
    public mutating func expire(_ token: Int) {
        if token == self.token { isPending = false }
    }
}
