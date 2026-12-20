import Foundation

// The pull request page of a commission: what GET /v1/work/{id}/pr says, and what the owner may do about it.
// Pure logic only; the views are in Sources/Guild (WorkPullRequestPage.swift).

/// A merge the owner asked for that GitHub still holds back.
public struct PullRequestMerge: Equatable, Sendable {
    /// GitHub's own words for why it holds the merge back; empty before the daemon has read one.
    public let reason: String

    init(_ j: JSON) { reason = j.str("reason") }

    /// "Waiting to merge. <reason>", or the plain fallback when GitHub gave no reason yet.
    public var line: String {
        reason.isEmpty ? "Waiting to merge. Guild merges it as soon as GitHub allows." : "Waiting to merge: \(reason)"
    }
}

/// One Mend run on the commission's pull request.
public struct PullRequestMendRun: Identifiable, Equatable, Sendable {
    public let session: String
    /// Failing checks started it; otherwise the owner did.
    public let automatic: Bool
    public let fix: MendFix
    public let note: String
    public let startedAt: String
    public let finishedAt: String

    public var id: String { session }
    public var running: Bool { finishedAt.isEmpty }

    init(_ j: JSON) {
        session = j.str("session")
        automatic = j.bool("auto")
        fix = MendFix(rawValue: j.str("fix")) ?? .both
        note = j.str("note")
        startedAt = j.str("started_at")
        finishedAt = j.str("finished_at")
    }

    /// "Automatic · Failing CI · running".
    public var summary: String {
        [automatic ? "Automatic" : "Started by you", fix.label, running ? "running" : "finished"].joined(separator: " · ")
    }
}

/// The commission's pull request as the page shows it.
public struct PullRequestPage: @unchecked Sendable {
    public let number: Int
    public let url: String
    public let title: String
    public let body: String
    /// open, merged or closed, in any case.
    public let state: String
    public let draft: Bool
    /// passing, failing, pending, none or empty.
    public let ci: String
    /// The commission's phase.
    public let phase: String
    public let labels: [String]
    public let commentCount: Int
    /// The waiting merge, if there is one.
    public let merge: PullRequestMerge?
    /// Oldest first.
    public let mendRuns: [PullRequestMendRun]
    /// Why the last read of GitHub failed; what is shown is then the read before.
    public let readError: String
    /// The reply itself, for the pull request row the session overview shares.
    public let json: JSON

    /// Nil when the reply names no pull request.
    public init?(_ j: JSON) {
        let n = Int(j.int("number") ?? 0)
        guard n > 0 else { return nil }
        number = n
        url = j.str("url")
        title = j.str("title")
        body = j.str("body")
        state = j.str("state")
        draft = j.bool("draft")
        ci = j.str("ci")
        phase = j.str("phase")
        labels = j.strings("labels")
        commentCount = j.list("comments").count
        merge = (j["merge"] as? JSON).map(PullRequestMerge.init)
        mendRuns = j.list("mend_runs").map(PullRequestMendRun.init)
        readError = j.str("error")
        json = j
    }

    private var isOpen: Bool { state.uppercased() == "OPEN" || state.isEmpty }

    /// "Draft", "Ready for review", "Merged" or "Closed".
    public var stateWords: String {
        switch state.uppercased() {
        case "MERGED": return "Merged"
        case "CLOSED": return "Closed"
        default: return draft ? "Draft" : "Ready for review"
        }
    }

    // MARK: Ready for review

    /// The draft can be marked ready while the commission waits on the owner.
    public var canMarkReady: Bool {
        isOpen && draft && (phase == WorkPhase.prOpen.rawValue || phase == WorkPhase.draftReady.rawValue)
    }

    /// What to say before marking it ready when its checks are not green; nil when there is nothing to warn about.
    public var readyWarning: String? {
        switch ci {
        case "failing": return "Its checks are failing. Mark it ready for review anyway?"
        case "pending": return "Its checks are still running. Mark it ready for review anyway?"
        default: return nil
        }
    }

    // MARK: Merge

    /// Merge is offered once the pull request is in review and no merge is waiting.
    public var canMerge: Bool { isOpen && phase == WorkPhase.inReview.rawValue && merge == nil }

    public var canCancelMerge: Bool { merge != nil }

    // MARK: Mend

    /// The run still working, if any: only one runs at a time.
    public var openMendRun: PullRequestMendRun? { mendRuns.first { $0.running } }

    public var canMend: Bool { isOpen && openMendRun == nil }

    /// Why Mend cannot start now; nil when it can.
    public var mendBlockedText: String? {
        if !isOpen { return "The pull request is no longer open." }
        if openMendRun != nil { return "A Mend run is already working on it." }
        return nil
    }

    // MARK: Notes

    /// A quiet line for a failed refresh; nil when the last read worked.
    public var refreshNote: String? {
        readError.isEmpty ? nil : "Couldn't refresh from GitHub. This is what was read earlier."
    }

    // MARK: Requests

    /// The body of POST /v1/work/{id}/mend, or of POST /v1/mend when `repo` and `pr` are given. A blank note and model are left out.
    public static func mendBody(repo: String? = nil, pr: Int? = nil, model: String, fix: MendFix, note: String, confirmBudget: Bool = false) -> JSON {
        var body: JSON = ["fix": fix.rawValue]
        if let repo { body["repo"] = repo }
        if let pr { body["pr"] = pr }
        if !model.isEmpty { body["model"] = model }
        let trimmed = note.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { body["note"] = trimmed }
        if confirmBudget { body["confirm_budget"] = true }
        return body
    }
}
