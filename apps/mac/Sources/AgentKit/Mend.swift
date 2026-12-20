import Foundation

// MARK: Mend a PR

/// One open pull request as GET /v1/repos/{name}/prs lists it, with its CI and review state.
public struct MendPR: Identifiable, Equatable, Sendable {
    public let number: Int
    public let title: String
    public let url: String
    public let head: String
    public let base: String
    /// failing, pending, passing or none.
    public let ci: String
    /// gh's reviewDecision: CHANGES_REQUESTED, APPROVED, REVIEW_REQUIRED or "".
    public let review: String
    public let draft: Bool

    public var id: Int { number }

    public init(number: Int, title: String, url: String = "", head: String, base: String,
                ci: String = "", review: String = "", draft: Bool = false) {
        self.number = number
        self.title = title
        self.url = url
        self.head = head
        self.base = base
        self.ci = ci
        self.review = review
        self.draft = draft
    }

    /// Nil when the entry has no number or no head branch: there is nothing to check out.
    public init?(_ j: JSON) {
        guard let n = j.int("number"), n > 0, !j.str("head").isEmpty else { return nil }
        self.init(number: Int(n), title: j.str("title"), url: j.str("url"), head: j.str("head"), base: j.str("base"),
                  ci: j.str("ci"), review: j.str("review"), draft: j.bool("draft"))
    }

    /// The reply's PRs, skipping entries that can't be mended.
    public static func list(_ j: JSON) -> [MendPR] { j.list("prs").compactMap(MendPR.init) }

    /// The search box's filter: every word must appear in the number, title or branch. A blank query keeps everything.
    public func matches(_ query: String) -> Bool {
        let words = query.lowercased().split(whereSeparator: \.isWhitespace)
        let hay = "#\(number) \(title) \(head)".lowercased()
        return words.allSatisfy { hay.contains($0) }
    }
}

/// What a Mend run fixes.
public enum MendFix: String, CaseIterable, Identifiable, Sendable {
    case both, ci, comments

    public var id: String { rawValue }

    public var label: String {
        switch self {
        case .both: return "CI and comments"
        case .ci: return "Failing CI"
        case .comments: return "Review comments"
        }
    }
}

/// The pure parts of Mend a PR: the status line and the default focus. The daemon builds the prompt and names the session.
public enum MendStatus {
    /// A short status line: "CI failing · Changes requested", "Checks running", "All green", "Draft".
    public static func status(ci: String, review: String, draft: Bool) -> String {
        var parts: [String] = []
        if draft { parts.append("Draft") }
        switch ci {
        case "failing": parts.append("CI failing")
        case "pending": parts.append("Checks running")
        case "passing": parts.append(review == "CHANGES_REQUESTED" ? "Checks pass" : "All green")
        default: break
        }
        switch review {
        case "CHANGES_REQUESTED": parts.append("Changes requested")
        case "APPROVED": parts.append("Approved")
        case "REVIEW_REQUIRED": parts.append("Waiting for review")
        default: break
        }
        return parts.isEmpty ? "No checks" : parts.joined(separator: " · ")
    }

    /// Only CI failing gives Failing CI; only changes requested gives Review comments; anything else both.
    public static func defaultFix(ci: String, review: String) -> MendFix {
        let failing = ci == "failing"
        let changes = review == "CHANGES_REQUESTED"
        if failing && !changes { return .ci }
        if changes && !failing { return .comments }
        return .both
    }
}
