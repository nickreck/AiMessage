import Foundation

/// Whether one table cell reads as a number, an amount, a count or a duration,
/// so its column should be right-aligned.
public func looksNumeric(_ cell: String) -> Bool {
    let s = cell.trimmingCharacters(in: .whitespaces)
    guard let first = s.first, s.contains(where: \.isNumber) else { return false }
    return first.isNumber || "+-−$~#(".contains(first)
}

/// Whether a column should be right-aligned: every filled cell looks numeric.
/// Blanks and dashes (no value) don't count either way.
public func isNumericColumn(_ cells: [String]) -> Bool {
    let filled = cells.filter { !$0.isEmpty && $0 != "-" }
    return !filled.isEmpty && filled.allSatisfy(looksNumeric)
}

/// A pull request's state as a word: Merged, Closed, Draft or Open.
public func pullRequestState(_ raw: String, draft: Bool) -> String {
    switch raw.uppercased() {
    case "MERGED": return "Merged"
    case "CLOSED": return "Closed"
    case "OPEN": return draft ? "Draft" : "Open"
    default: return "-"
    }
}

/// The status colour for a pull request state.
public func pullRequestStateTone(_ raw: String, draft: Bool) -> Tone {
    switch pullRequestState(raw, draft: draft) {
    case "Merged": return .good
    case "Open": return .wait
    case "Closed": return .bad
    default: return .quiet
    }
}

/// A review decision as words, or "-" when there is none yet.
public func pullRequestReview(_ raw: String) -> String {
    switch raw.uppercased() {
    case "APPROVED": return "Approved"
    case "CHANGES_REQUESTED": return "Changes requested"
    case "REVIEW_REQUIRED": return "Review needed"
    default: return "-"
    }
}

/// CI state as a word, or "-" when unknown.
public func pullRequestCI(_ raw: String) -> String {
    switch raw.lowercased() {
    case "passing": return "Passing"
    case "failing": return "Failing"
    case "pending": return "Pending"
    case "none": return "None"
    default: return "-"
    }
}

/// "+120 −30 · 4 files", or "-" when GitHub has not reported the size.
public func pullRequestChanges(additions: Int, deletions: Int, files: Int) -> String {
    guard additions > 0 || deletions > 0 || files > 0 else { return "-" }
    return "+\(additions) −\(deletions) · \(files) \(files == 1 ? "file" : "files")"
}
