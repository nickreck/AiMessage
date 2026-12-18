import Foundation

// The independent review of a piece (docs/factory.md, "Review"): the verdict, the findings by severity and
// the planner's choice to accept anyway. Pure logic only.

/// One finding of a review.
public struct ReviewFinding: Identifiable, Equatable, Sendable {
    public let id: Int
    public let severity: String
    public let file: String
    public let line: Int
    public let what: String
    public let fix: String

    public init(_ j: JSON, index: Int) {
        id = index
        severity = j.str("severity")
        file = j.str("file")
        line = Int(j.int("line") ?? 0)
        what = j.str("what")
        fix = j.str("fix")
    }

    /// "internal/work/pieces.go:612", the file alone without a line, or "" without a file.
    public var place: String { file.isEmpty ? "" : (line > 0 ? "\(file):\(line)" : file) }
}

public enum ReviewText {
    /// The order findings are shown in, worst first.
    public static let severities = ["blocker", "major", "minor"]

    public static func severity(_ raw: String) -> String {
        switch raw {
        case "blocker": return "Must fix"
        case "major": return "Should fix"
        case "minor": return "Small things"
        default: return RubricText.sentence(raw)
        }
    }

    public static func verdict(_ raw: String) -> String {
        switch raw {
        case "approved": return "Approved"
        case "changes_requested": return "Changes asked"
        default: return raw.isEmpty ? "" : RubricText.sentence(raw)
        }
    }

    public static func tone(_ raw: String) -> Tone {
        switch raw {
        case "approved": return .good
        case "changes_requested": return .wait
        default: return .quiet
        }
    }

    /// "Review round 2 of 3".
    public static func round(_ n: Int, of limit: Int) -> String { limit > 0 ? "Review round \(n) of \(limit)" : "Review round \(n)" }
}

/// One submitted review: of a piece, or of the whole change when `integration` is set.
public struct PieceReview: Identifiable, Equatable, Sendable {
    public let id: Int64
    public let piece: String
    public let integration: Bool
    public let round: Int
    public let verdict: String
    public let summary: String
    public let model: String
    public let passed: Int
    public let failed: [String]
    public let findings: [ReviewFinding]
    /// The items the reviewer could not check: what the item asks, and what was tried.
    public let unchecked: [UncheckedItem]

    public struct UncheckedItem: Equatable, Sendable {
        public let what: String
        public let evidence: String
    }

    public init?(_ j: JSON) {
        let verdict = j.str("verdict")
        guard !verdict.isEmpty else { return nil }
        self.verdict = verdict
        id = j.int("entry") ?? j.int("id") ?? 0
        piece = j.str("piece")
        integration = j.bool("integration")
        round = Int(j.int("round") ?? 0)
        summary = j.str("summary")
        model = j.str("model")
        let items = j.list("items")
        passed = items.filter { $0.str("result") == "pass" }.count
        failed = items.filter { $0.str("result") == "fail" }.map { RubricText.sentence($0.str("id")) }
        findings = j.list("findings").enumerated().map { ReviewFinding($1, index: $0) }
        unchecked = items.filter { $0.str("result") == "unverified" }.map { UncheckedItem(what: RubricText.sentence($0.str("id")), evidence: $0.str("evidence")) }
    }

    /// A review as the ledger carries it (a `review` entry).
    public init?(entry e: WorkEntry) {
        guard e.kind == "review" else { return nil }
        var d = e.data
        d["entry"] = e.id
        self.init(d)
    }

    public var verdictText: String { ReviewText.verdict(verdict) }
    public var approved: Bool { verdict == "approved" }

    /// The findings of one severity, in the order the reviewer gave them.
    public func findings(_ severity: String) -> [ReviewFinding] { findings.filter { $0.severity == severity } }

    /// The severities that have findings, worst first.
    public var severitiesPresent: [String] { ReviewText.severities.filter { !findings($0).isEmpty } }

    /// "8 checks passed, 1 failed", or "" when the review carries no checks.
    public var checksText: String {
        guard passed + failed.count + unchecked.count > 0 else { return "" }
        var p = "\(passed) check\(passed == 1 ? "" : "s") passed"
        if !failed.isEmpty { p += ", \(failed.count) failed" }
        if !unchecked.isEmpty { p += ", \(unchecked.count) could not be checked" }
        return p
    }

    /// The reviews of a `GET .../reviews` reply, oldest first.
    public static func list(_ j: JSON) -> [PieceReview] { j.list("reviews").compactMap(PieceReview.init) }

    /// The newest review of the whole change in the ledger, nil when there is none.
    public static func wholeChange(_ entries: [WorkEntry]) -> PieceReview? {
        entries.last { $0.kind == "review" && $0.data.bool("integration") }.flatMap(PieceReview.init(entry:))
    }
}

/// The planner's note on how it covered the items the reviewer could not check, from a `piece_accepted` entry.
public enum ReviewCoverNote {
    public static func of(piece: String, in entries: [WorkEntry]) -> String? {
        guard let e = entries.last(where: { $0.kind == "piece_accepted" && $0.data.str("piece") == piece }) else { return nil }
        let note = e.data.str("unverified_note")
        return note.isEmpty ? nil : note
    }

    /// The same for the completion of the whole request.
    public static func wholeChange(in entries: [WorkEntry]) -> String? {
        guard let e = entries.last(where: { $0.kind == "checkpoint" && $0.data.bool("completion") }) else { return nil }
        let note = e.data.str("unverified_note")
        return note.isEmpty ? nil : note
    }
}

/// The planner accepting a piece over a review that asked for changes, from a `piece_accepted` entry.
public struct ReviewWaiver: Equatable, Sendable {
    public let piece: String
    public let round: Int
    public let reason: String

    /// The newest waiver for `piece` in the ledger; nil when it was accepted on a clean review or not yet.
    public static func of(piece: String, in entries: [WorkEntry]) -> ReviewWaiver? {
        guard let e = entries.last(where: { $0.kind == "piece_accepted" && $0.data.str("piece") == piece && $0.data.bool("waived") }) else { return nil }
        let reason = e.data.str("waive_reason")
        return ReviewWaiver(piece: piece, round: Int(e.data.int("review_round") ?? 0), reason: reason.isEmpty ? e.body : reason)
    }

    /// The reason the planner finished the whole request although the whole-change review asked for changes.
    public static func wholeChange(in entries: [WorkEntry]) -> String? {
        guard let e = entries.last(where: { $0.kind == "checkpoint" && $0.data.bool("completion") && $0.data.bool("waived") }) else { return nil }
        let reason = e.data.str("waive_reason")
        return reason.isEmpty ? nil : reason
    }
}
