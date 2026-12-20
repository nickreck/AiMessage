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

    var coversCI: Bool { self != .comments }
    var coversComments: Bool { self != .ci }
}

/// The pure parts of Mend a PR: the status line, the default focus, the session name and the prompt.
public enum MendPrompt {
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

    /// The session's name: "Mend PR #N: title", shortened like a fast start title.
    public static func name(number: Int, title: String) -> String {
        let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
        return FastStart.title(t.isEmpty ? "Mend PR #\(number)" : "Mend PR #\(number): \(t)")
    }

    /// The prompt the agent works from. Only the parts the focus covers are in it; a blank note is left out.
    public static func build(number: Int, title: String, url: String, head: String, base: String, fix: MendFix, note: String) -> String {
        let what: String
        switch fix {
        case .both: what = "make its failing CI checks pass and address its open review comments"
        case .ci: what = "make its failing CI checks pass"
        case .comments: what = "address its open review comments"
        }
        var lines: [String] = []
        let named = title.trimmingCharacters(in: .whitespacesAndNewlines)
        lines.append("Mend pull request #\(number)\(named.isEmpty ? "" : " \"\(named)\""): \(what).")
        lines.append("")
        var place = "You are on its branch \(head) (base \(base))."
        if !url.isEmpty { place += " \(url)" }
        lines.append(place)
        lines.append("")
        lines.append("1. Read the current state yourself:")
        if fix.coversCI {
            lines.append("   - `gh pr checks \(number)` for the checks, and `gh run view <run-id> --log-failed` for the logs of each failing run.")
        }
        if fix.coversComments {
            lines.append("   - `gh pr view \(number) --comments` for the conversation.")
            lines.append("   - The unresolved review threads with their ids: `gh api graphql` on pullRequest(number: \(number)).reviewThreads (id, isResolved, comments { body path line author { login } }).")
        }
        switch fix {
        case .both: lines.append("2. Fix only the failing checks and the unresolved review comments. Leave everything else as it is.")
        case .ci: lines.append("2. Fix only the failing checks. Leave review comments and everything else as they are.")
        case .comments: lines.append("2. Fix only the unresolved review comments. Leave CI and everything else as they are.")
        }
        lines.append("3. Run the relevant tests until they pass.")
        lines.append("4. Commit and push to \(head). Never force-push, never open a new pull request, never merge, and never change the base branch.")
        var step = 5
        if fix.coversComments {
            lines.append("\(step). After the push, for each review thread you actually fixed: reply on that thread in one or two lines saying what changed and the commit sha (`gh api graphql` addPullRequestReviewThreadReply, or the REST replies endpoint), then resolve it (resolveReviewThread). Don't reply to or resolve threads you didn't fix or disagree with. Don't post a general comment on the pull request.")
            step += 1
        }
        var items: [String] = []
        if fix.coversCI { items.append("each failing check") }
        if fix.coversComments { items.append("each review comment or thread") }
        lines.append("\(step). Finish with a report listing \(items.joined(separator: " and ")) and what you did: fixed\(fix.coversComments ? " and resolved" : ""), or not fixed and why.")
        let trimmed = note.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty {
            lines.append("")
            lines.append("Note from the owner:")
            lines.append(trimmed)
        }
        return lines.joined(separator: "\n")
    }
}
