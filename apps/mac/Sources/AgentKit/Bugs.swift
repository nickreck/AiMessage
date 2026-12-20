import Foundation

// Bugs: what GET /v1/work/{id}/bugs and GET /v1/bugs send and the bodies the Bugs page and the Attach bug button post.
// Pure logic only; the views are in Sources/Guild (WorkBugs.swift, BugsSheet.swift, AttachBug.swift).

/// How bad a bug is. The daemon's own words, lowest first.
public enum BugSeverity: String, CaseIterable, Identifiable, Sendable {
    case low, medium, high, critical

    public var id: String { rawValue }

    public var label: String {
        switch self {
        case .low: return "Low"
        case .medium: return "Medium"
        case .high: return "High"
        case .critical: return "Critical"
        }
    }

    /// What the severity means, for a tooltip.
    public var meaning: String {
        switch self {
        case .low: return "A small annoyance; nothing is blocked."
        case .medium: return "Something does not work as it should, but there is a way around it."
        case .high: return "An important thing is broken."
        case .critical: return "Users are blocked or data is at risk."
        }
    }
}

/// Where a bug stands.
public enum BugStatus: String, CaseIterable, Sendable {
    case open, fixing, fixed
    case wontFix = "wont_fix"
    case duplicate

    public var label: String {
        switch self {
        case .open: return "Open"
        case .fixing: return "Being fixed"
        case .fixed: return "Fixed"
        case .wontFix: return "Won't fix"
        case .duplicate: return "Duplicate"
        }
    }
}

/// How a bug is fixed: a quick errand, or a commission of its own.
public enum BugFixKind: String, CaseIterable, Identifiable, Sendable {
    case errand, commission

    public var id: String { rawValue }

    public var title: String { self == .errand ? "errand" : "commission" }

    /// "an errand", "a commission".
    public var withArticle: String { self == .errand ? "an errand" : "a commission" }

    /// "Start as errand" / "Start as commission".
    public var startLabel: String { "Start as \(title)" }

    public var other: BugFixKind { self == .errand ? .commission : .errand }
}

/// What the bug's fix is, so the page can link to it.
public enum BugFix: Equatable, Sendable {
    /// An errand: the session that works on it.
    case errand(session: String)
    /// A commission of its own.
    case commission(work: String)

    /// How it is being fixed.
    public var kind: BugFixKind {
        switch self {
        case .errand: return .errand
        case .commission: return .commission
        }
    }
}

/// The cheap model's suggestion for a bug.
public struct BugSuggestion: Equatable, Sendable {
    public let kind: BugFixKind
    public let reason: String

    /// "Suggested: an errand. One file, clear fix."
    public var line: String { "Suggested: \(kind.withArticle). \(reason)".trimmingCharacters(in: .whitespaces) }
}

/// One bug as the daemon sends it.
public struct BugItem: Identifiable, Equatable, Sendable {
    public let id: String
    public let title: String
    public let description: String
    public let status: BugStatus
    /// nil until triage (or the owner) has set one.
    public let severity: BugSeverity?
    /// "haiku" or "owner": who chose the severity.
    public let severitySource: String
    public let suggestedSeverity: BugSeverity?
    public let issueNumber: Int?
    public let issueURL: String
    public let reopenCount: Int
    public let duplicateOf: String
    /// "pending", "done" or "failed".
    public let triageState: String
    public let triageKind: BugFixKind?
    public let triageReason: String
    public let fixKind: BugFixKind?
    public let fixSession: String
    public let fixWork: String
    public let fixPRNumber: Int?
    public let fixPRURL: String
    public let foundAt: String
    public let featurePRNumber: Int?
    /// The commission the bug was found in; empty when it is not linked to one.
    public let workID: String
    /// The errand the bug was found in; empty when it is not linked to one.
    public let sessionID: String
    /// "" (filed in a commission), "pending", "linked", "none" or "failed".
    public let linkState: String
    /// Why the assistant linked it where it did.
    public let linkReason: String

    public init?(_ j: JSON) {
        guard let status = BugStatus(rawValue: j.str("status")), !j.str("id").isEmpty else { return nil }
        id = j.str("id")
        title = j.str("title")
        description = j.str("description")
        self.status = status
        severity = BugSeverity(rawValue: j.str("severity"))
        severitySource = j.str("severity_source")
        suggestedSeverity = BugSeverity(rawValue: j.str("suggested_severity"))
        issueNumber = j.int("issue_number").map(Int.init).flatMap { $0 > 0 ? $0 : nil }
        issueURL = j.str("issue_url")
        reopenCount = Int(j.int("reopen_count") ?? 0)
        duplicateOf = j.str("duplicate_of")
        triageState = j.str("triage_state")
        triageKind = BugFixKind(rawValue: j.str("triage_kind"))
        triageReason = j.str("triage_reason")
        fixKind = BugFixKind(rawValue: j.str("fix_kind"))
        fixSession = j.str("fix_session_id")
        fixWork = j.str("fix_work_id")
        fixPRNumber = j.int("fix_pr_number").map(Int.init).flatMap { $0 > 0 ? $0 : nil }
        fixPRURL = j.str("fix_pr_url")
        foundAt = j.str("found_at")
        featurePRNumber = j.int("feature_pr_number").map(Int.init).flatMap { $0 > 0 ? $0 : nil }
        workID = j.str("work_id")
        sessionID = j.str("session_id")
        linkState = j.str("link_state")
        linkReason = j.str("link_reason")
    }

    // MARK: Where it came from

    /// The assistant is still looking for the commission or errand it came from.
    public var isLinking: Bool { linkState == "pending" }

    /// Not part of any commission or errand.
    public var isUnlinked: Bool { workID.isEmpty && sessionID.isEmpty }

    /// One plain line about the link; empty for a bug filed inside a commission.
    public var linkText: String {
        switch linkState {
        case "pending": return "Looking for where it came from…"
        case "linked":
            let reason = linkReason.trimmingCharacters(in: .whitespacesAndNewlines)
            return reason.isEmpty ? "The assistant linked it to where it came from." : reason
        case "none": return "Not linked. No commission or errand looked like the cause."
        case "failed": return "Not linked. Couldn't check where it came from."
        default: return ""
        }
    }

    // MARK: Triage

    /// The cheap model is still sorting it.
    public var isSorting: Bool { triageState == "pending" }

    /// Triage gave nothing usable: no suggestion, the owner chooses.
    public var triageFailed: Bool { triageState == "failed" }

    /// The way to fix it the cheap model suggests, with its reason; nil while sorting, after a failure, and once a fix is under way.
    public var suggestion: BugSuggestion? {
        guard status == .open, triageState == "done", let kind = triageKind else { return nil }
        return BugSuggestion(kind: kind, reason: triageReason)
    }

    // MARK: Words

    /// The title, or the first words of the description until the cheap model has named it.
    public var displayTitle: String {
        if !title.trimmingCharacters(in: .whitespaces).isEmpty { return title }
        let words = description.split(whereSeparator: \.isWhitespace).prefix(8).joined(separator: " ")
        return words.isEmpty ? "Untitled bug" : words
    }

    /// "Medium", or "Not rated yet" while triage has not rated it.
    public var severityText: String { severity?.label ?? (isSorting ? "Rating…" : "Not rated") }

    /// "Set by you" or "Suggested by the assistant"; empty when there is no severity.
    public var severityNote: String {
        guard severity != nil else { return "" }
        return severitySource == "owner" ? "Set by you" : "Suggested by the assistant"
    }

    public var statusText: String { status.label }

    /// Where the bug came from: "Described by you" or "GitHub issue #12".
    public var sourceText: String { issueNumber.map { "GitHub issue #\($0)" } ?? "Described by you" }

    /// "Reopened once", "Reopened 3 times"; empty when it never was.
    public var reopenText: String {
        switch reopenCount {
        case ...0: return ""
        case 1: return "Reopened once"
        default: return "Reopened \(reopenCount) times"
        }
    }

    // MARK: The fix

    /// What fixes it, or nil when no fix has started.
    public var fix: BugFix? {
        if !fixWork.isEmpty { return .commission(work: fixWork) }
        if !fixSession.isEmpty { return .errand(session: fixSession) }
        return nil
    }

    /// "Fixed by an errand", "Being fixed by a commission"; empty when no fix has started.
    public var fixText: String {
        guard let fix else { return "" }
        return (status == .fixed ? "Fixed by " : "Being fixed by ") + fix.kind.withArticle
    }

    // MARK: What the owner may do

    /// Start a fix: only while open.
    public var canStart: Bool { status == .open }
    public var canChangeSeverity: Bool { status != .duplicate }
    /// Won't fix and Duplicate of…: while open or being fixed (the daemon ends either).
    public var canClose: Bool { status == .open || status == .fixing }
    public var canReopen: Bool { status == .fixed || status == .wontFix || status == .duplicate }
}

/// The bugs of a commission, newest first as the daemon sends them.
public struct BugList: Equatable, Sendable {
    public let bugs: [BugItem]

    public init(_ j: JSON) { bugs = j.list("bugs").compactMap(BugItem.init) }

    public init(bugs: [BugItem] = []) { self.bugs = bugs }

    public var isEmpty: Bool { bugs.isEmpty }

    /// How many are not settled: open or being fixed.
    public var unsettled: Int { bugs.filter { $0.status == .open || $0.status == .fixing }.count }

    /// "2 to fix, 1 fixed" for the strip and the section; empty without bugs.
    public var summary: String {
        guard !bugs.isEmpty else { return "" }
        let fixed = bugs.filter { $0.status == .fixed }.count
        let closed = bugs.count - unsettled - fixed
        var parts: [String] = []
        if unsettled > 0 { parts.append("\(unsettled) to fix") }
        if fixed > 0 { parts.append("\(fixed) fixed") }
        if closed > 0 { parts.append("\(closed) closed without a fix") }
        return parts.joined(separator: ", ")
    }

    /// The bugs a bug may be marked a duplicate of: the others that are not duplicates themselves.
    public func duplicateCandidates(of bug: BugItem) -> [BugItem] {
        bugs.filter { $0.id != bug.id && $0.status != .duplicate }
    }
}

/// One part of the all-bugs list: the bugs linked to nothing, to one commission or to one errand.
public struct BugGroup: Identifiable, Equatable, Sendable {
    public enum Home: Hashable, Sendable {
        case unlinked
        case commission(String)
        case errand(String)
    }

    public let home: Home
    public let title: String
    public let bugs: [BugItem]

    /// An id → name map from (id, name) pairs; when an id comes twice the first name wins, so list the open ones first.
    public static func names(_ pairs: [(id: String, name: String)]) -> [String: String] {
        Dictionary(pairs.map { ($0.id, $0.name) }, uniquingKeysWith: { first, _ in first })
    }

    public var id: String {
        switch home {
        case .unlinked: return "unlinked"
        case .commission(let id): return "work-" + id
        case .errand(let id): return "errand-" + id
        }
    }
}

public extension BugList {
    /// The bugs grouped for the all-bugs sheet: "Not linked to anything" first, then one group per commission, then one per
    /// errand, each in the order the bugs came (newest first). `commissions` and `errands` map an id to its title or name;
    /// one that is not in the map (an errand that was forgotten) still gets a group under a plain title.
    func groups(commissions: [String: String], errands: [String: String]) -> [BugGroup] {
        var unlinked: [BugItem] = []
        var work: [String: [BugItem]] = [:], workOrder: [String] = []
        var errand: [String: [BugItem]] = [:], errandOrder: [String] = []
        for bug in bugs {
            if !bug.workID.isEmpty {
                if work[bug.workID] == nil { workOrder.append(bug.workID) }
                work[bug.workID, default: []].append(bug)
            } else if !bug.sessionID.isEmpty {
                if errand[bug.sessionID] == nil { errandOrder.append(bug.sessionID) }
                errand[bug.sessionID, default: []].append(bug)
            } else {
                unlinked.append(bug)
            }
        }
        var out: [BugGroup] = []
        if !unlinked.isEmpty { out.append(BugGroup(home: .unlinked, title: "Not linked to anything", bugs: unlinked)) }
        for id in workOrder {
            let name = commissions[id]?.trimmingCharacters(in: .whitespaces) ?? ""
            out.append(BugGroup(home: .commission(id), title: name.isEmpty ? "Found in a commission" : "Found in commission \(name)", bugs: work[id] ?? []))
        }
        for id in errandOrder {
            let name = errands[id]?.trimmingCharacters(in: .whitespaces) ?? ""
            out.append(BugGroup(home: .errand(id), title: name.isEmpty ? "Found in an errand" : "Found in errand \(name)", bugs: errand[id] ?? []))
        }
        return out
    }
}

/// The requests of the Bugs page.
public enum BugRequests {
    /// Every bug of every project.
    public static let all = "/v1/bugs"
    public static func list(work: String) -> String { "/v1/work/\(work)/bugs" }
    public static func patch(_ bug: String) -> String { "/v1/bugs/\(bug)" }
    public static func start(_ bug: String) -> String { "/v1/bugs/\(bug)/start" }
    public static func reopen(_ bug: String) -> String { "/v1/bugs/\(bug)/reopen" }

    /// Files a bug from the owner's description; nil when it is empty.
    public static func file(description: String) -> JSON? {
        let text = description.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.isEmpty ? nil : ["description": text]
    }

    /// Files a bug on its own (the assistant then looks for the commission or errand it came from); nil when the
    /// description or the project is empty.
    public static func report(description: String, repo: String) -> JSON? {
        let text = description.trimmingCharacters(in: .whitespacesAndNewlines)
        let project = repo.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !text.isEmpty, !project.isEmpty else { return nil }
        return ["description": text, "repo": project]
    }

    /// Files a bug from a GitHub issue of the repository; nil unless `number` reads as a positive whole number
    /// ("12" or "#12").
    public static func file(issue number: String) -> JSON? {
        guard let n = issueNumber(number) else { return nil }
        return ["issue_number": n]
    }

    /// The issue number a field holds, nil when it is not a positive whole number.
    public static func issueNumber(_ text: String) -> Int? {
        var t = text.trimmingCharacters(in: .whitespaces)
        if t.hasPrefix("#") { t.removeFirst() }
        guard let n = Int(t), n > 0 else { return nil }
        return n
    }

    public static func start(as kind: BugFixKind, model: String, confirmBudget: Bool = false) -> JSON {
        var body: JSON = ["as": kind.rawValue]
        if !model.isEmpty { body["model"] = model }
        if confirmBudget { body["confirm_budget"] = true }
        return body
    }

    public static func severity(_ s: BugSeverity) -> JSON { ["severity": s.rawValue] }
    public static var wontFix: JSON { ["status": "wont_fix"] }
    public static func duplicate(of id: String) -> JSON { ["status": "duplicate", "duplicate_of": id] }
}
