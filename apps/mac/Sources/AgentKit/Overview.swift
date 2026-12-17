import Foundation

/// Text the session overview shows, built from daemon values. Kept free of SwiftUI so it can be tested.
public enum OverviewFormat {
    /// "Dec 16, 2026 · 8:20 PM" in the given time zone, from the daemon's RFC 3339 timestamp.
    /// Nil when the timestamp is empty or unreadable.
    public static func started(_ iso: String, timeZone: TimeZone = .current) -> String? {
        guard let date = SessionOrder.date(iso) else { return nil }
        return started(date, timeZone: timeZone)
    }

    public static func started(_ date: Date, timeZone: TimeZone = .current) -> String {
        let f = DateFormatter()
        f.locale = Locale(identifier: "en_US_POSIX")
        f.timeZone = timeZone
        f.dateFormat = "MMM d, yyyy · h:mm a"
        return f.string(from: date)
    }

    /// "6 commits · 1 PR · 1 comment". Zero counts are left out; "Nothing recorded yet" when all are zero.
    public static func activityCounts(commits: Int, prs: Int, comments: Int) -> String {
        var parts: [String] = []
        if commits > 0 { parts.append("\(commits) commit\(plural(commits))") }
        if prs > 0 { parts.append("\(prs) PR\(plural(prs))") }
        if comments > 0 { parts.append("\(comments) comment\(plural(comments))") }
        return parts.isEmpty ? "Nothing recorded yet" : parts.joined(separator: " · ")
    }

    /// "+12 −3 · 4 files". Nil when no line counts are known (zero additions and deletions).
    public static func changeSize(additions: Int, deletions: Int, files: Int) -> String? {
        guard additions > 0 || deletions > 0 else { return nil }
        var text = "+\(additions) −\(deletions)"
        if files > 0 { text += " · \(files) file\(plural(files))" }
        return text
    }

    /// "3 failing · 1 pending · 4 passing", or nil when there are no checks. Skipped checks are not counted.
    public static func checkTally(states: [String]) -> String? {
        guard !states.isEmpty else { return nil }
        let order = [("failing", "failing"), ("pending", "pending"), ("passing", "passing")]
        let parts = order.compactMap { key, word -> String? in
            let n = states.filter { $0 == key }.count
            return n > 0 ? "\(n) \(word)" : nil
        }
        return parts.isEmpty ? nil : parts.joined(separator: " · ")
    }

    private static func plural(_ n: Int) -> String { n == 1 ? "" : "s" }
}
