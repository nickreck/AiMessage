import Foundation

/// How the app reads the payloads of work supervision (loop guard, cost cap, health). Every field is
/// optional and read leniently: an older daemon sends none of them, and the daemon that adds them may
/// shape a list of rounds as plain lines or as objects. Anything unrecognised is left out, never an error.
public enum WorkSupervision {
    /// A stalled entry whose cause is the loop guard: the manager and the worker went back and forth
    /// without the worker's branch changing.
    public static func isLoop(_ e: WorkEntry) -> Bool { e.kind == "stalled" && e.data.str("cause") == "loop" }

    /// The most recent rounds of a loop, oldest first, each as one line. Rounds may be strings or objects.
    public static func loopRounds(_ e: WorkEntry, limit: Int = 5) -> [String] {
        guard isLoop(e) else { return [] }
        var lines: [String] = []
        if let raw = e.data["rounds"] as? [Any] {
            for (i, item) in raw.enumerated() {
                if let s = item as? String {
                    let t = s.trimmingCharacters(in: .whitespacesAndNewlines)
                    if !t.isEmpty { lines.append(t) }
                } else if let o = item as? JSON {
                    if let line = roundLine(o, index: i + 1) { lines.append(line) }
                }
            }
        }
        return Array(lines.suffix(max(0, limit)))
    }

    private static func roundLine(_ o: JSON, index: Int) -> String? {
        let who = ["from", "role", "from_role"].map { o.str($0) }.first { !$0.isEmpty } ?? ""
        let text = ["summary", "text", "body", "question", "note", "title"].map { o.str($0) }
            .first { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty } ?? ""
        if text.isEmpty && who.isEmpty { return nil }
        let n = Int(o.int("round") ?? Int64(index))
        return (who.isEmpty ? "Round \(n)" : "Round \(n), \(who)") + (text.isEmpty ? "" : ": " + text.trimmingCharacters(in: .whitespacesAndNewlines))
    }

    /// How many rounds the guard counted, when it says so (`data.round_count`, else the list length).
    public static func loopRoundCount(_ e: WorkEntry) -> Int? {
        if let n = e.data.int("round_count") { return Int(n) }
        if let n = e.data.int("rounds") { return Int(n) }
        let list = (e.data["rounds"] as? [Any])?.count ?? 0
        return list > 0 ? list : nil
    }

    // MARK: Cost cap

    /// "Cap $5.00 · spent $5.12" from an approval request's `cap_usd` and `spent_usd`; either may be missing.
    public static func capText(_ e: WorkEntry) -> String? {
        let cap = e.data.double("cap_usd"), spent = e.data.double("spent_usd")
        switch (cap, spent) {
        case (nil, nil): return nil
        case (let c?, nil): return "Cap " + Money.usd(c)
        case (nil, let s?): return "Spent " + Money.usd(s)
        case (let c?, let s?): return "Cap " + Money.usd(c) + " · spent " + Money.usd(s)
        }
    }

    // MARK: Health

    /// GET /v1/work/{id} `health`: how the orchestrator has been treating the item.
    public struct Health: Equatable, Sendable {
        public let rounds: Int
        public let restarts: Int
        public let lastReconcileAt: String

        public init?(_ j: JSON) {
            guard !j.isEmpty else { return nil }
            rounds = Int(j.int("rounds") ?? 0)
            restarts = Int(j.int("restarts") ?? 0)
            lastReconcileAt = j.str("last_reconcile_at")
        }

        /// The lines of the Details disclosure.
        public func lines(now: Date = Date()) -> [(label: String, value: String)] {
            var out = [("Manager and worker rounds", String(rounds)), ("Agent restarts", String(restarts))]
            if !lastReconcileAt.isEmpty {
                out.append(("Last checked", RelativeTime.text(lastReconcileAt, now: now)))
            }
            return out
        }
    }
}
