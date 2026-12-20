import Foundation

/// How the app reads the payloads of work supervision (docs/work.md, "Hardening"): the loop guard, the
/// cost cap, mirrored owner messages, and the orchestrator's health. Every field is optional and read
/// leniently, so an older daemon that sends none of them draws exactly what it drew before.
public enum WorkSupervision {
    // MARK: Loop guard

    /// A stalled entry whose cause is the loop guard: the manager and the worker went back and forth
    /// without the worker's branch changing. Other causes are `send` and `panic`.
    public static func isLoop(_ e: WorkEntry) -> Bool { e.kind == "stalled" && e.data.str("cause") == "loop" }

    /// One round of a loop, from `data.last[]`: `{entry, kind, at, summary}`.
    public struct LoopRound: Equatable, Sendable {
        public let entry: Int64
        public let kind: String
        public let at: String
        public let summary: String

        init(_ j: JSON) {
            entry = j.int("entry") ?? 0
            kind = j.str("kind")
            at = j.str("at")
            summary = j.str("summary").trimmingCharacters(in: .whitespacesAndNewlines)
        }

        /// What ended the round.
        public var label: String {
            switch kind {
            case "consult_answer": return "Master answered the journeyman"
            case "worker_idle": return "Journeyman stopped without reporting"
            case "worker_done": return "Journeyman reported done"
            case "": return "Round"
            default: return kind.prefix(1).uppercased() + kind.dropFirst().replacingOccurrences(of: "_", with: " ")
            }
        }

        public var line: String { summary.isEmpty ? label : label + ": " + summary }
    }

    /// The rounds the daemon listed (up to 8, oldest first), unchanged.
    public static func loopLast(_ e: WorkEntry) -> [LoopRound] {
        guard isLoop(e) else { return [] }
        return e.data.list("last").map(LoopRound.init)
    }

    /// The most recent rounds of a loop, oldest first, each as one line.
    public static func loopRounds(_ e: WorkEntry, limit: Int = 5) -> [String] {
        Array(loopLast(e).suffix(max(0, limit)).map(\.line))
    }

    /// How many rounds the guard counted (`data.rounds`, a number), else the length of the list.
    public static func loopRoundCount(_ e: WorkEntry) -> Int? {
        guard isLoop(e) else { return nil }
        if let n = e.data.int("rounds"), n > 0 { return Int(n) }
        let list = e.data.list("last").count
        return list > 0 ? list : nil
    }

    /// The text of the answer that continues the work. The daemon resumes on a reply starting "Continue".
    public static let continueAnswer = "Continue"

    // MARK: Cost cap

    /// "Cap $5.00 · spent $5.12" from a cost cap request or checkpoint (`cap_usd`, `cost_usd`,
    /// `lower_bound`); either figure may be missing. A lower bound reads "spent at least".
    public static func capText(_ e: WorkEntry) -> String? {
        let cap = e.data.double("cap_usd"), spent = e.data.double("cost_usd")
        let least = e.data.bool("lower_bound") ? "at least " : ""
        switch (cap, spent) {
        case (nil, nil): return nil
        case (let c?, nil): return "Cap " + Money.usd(c)
        case (nil, let s?): return "Spent " + least + Money.usd(s)
        case (let c?, let s?): return "Cap " + Money.usd(c) + " · spent " + least + Money.usd(s)
        }
    }

    // MARK: Health

    /// GET /v1/work/{id} `health`: how the orchestrator has been treating the item. Always present from
    /// a daemon that has it; the counters other than `rounds` count since the daemon started.
    public struct Health: Equatable, Sendable {
        public let rounds: Int
        public let restarts: Int
        public let sendFailures: Int
        public let panics: Int
        public let lastReconcileAt: String

        public init?(_ j: JSON) {
            guard !j.isEmpty else { return nil }
            rounds = Int(j.int("rounds") ?? 0)
            restarts = Int(j.int("restarts") ?? 0)
            sendFailures = Int(j.int("send_failures") ?? 0)
            panics = Int(j.int("panics") ?? 0)
            lastReconcileAt = j.str("last_reconcile_at")
        }

        /// The lines of the Details disclosure.
        public func lines(now: Date = Date()) -> [(label: String, value: String)] {
            var out = [("Rounds without a change", String(rounds)), ("Agent restarts", String(restarts)),
                       ("Send failures", String(sendFailures)), ("Panics", String(panics))]
            out.append(("Last checked", lastReconcileAt.isEmpty ? "not yet" : RelativeTime.text(lastReconcileAt, now: now)))
            return out
        }
    }
}

// MARK: - Cost cap on the detail

/// The cost cap in force and what the work has cost against it.
public enum WorkCostCap {
    /// "$1.20 of $5.00 (24%)" for the agents card; nil when there is no cap.
    public static func line(cost: String, cap: String, percent: Int?) -> String? {
        guard !cap.isEmpty else { return nil }
        return cost + " of " + cap + (percent.map { " (\($0)%)" } ?? "")
    }

    /// The share of the cap spent for a progress bar, 0 to 1.
    public static func fraction(percent: Int?) -> Double { min(1, max(0, Double(percent ?? 0) / 100)) }

    /// A raise the owner may approve: half again on the cap, to the cent ("7.50" for a $5 cap).
    public static func suggestedRaise(cap: Double) -> Double { (cap * 1.5 * 100).rounded() / 100 }

    public static func raiseText(_ usd: Double) -> String { String(format: "%.2f", usd) }

    public enum Raise: Equatable, Sendable {
        /// Nothing typed: the daemon raises the cap by half.
        case unchanged
        case to(Double)
        case invalid(String)
    }

    /// The "Raise cap to $" field: empty means the daemon's default, otherwise a number above the cap.
    public static func parseRaise(_ text: String, cap: Double?) -> Raise {
        let r = parseAmount(text)
        guard r.valid else { return .invalid("Use a number of dollars.") }
        guard let v = r.value else { return .unchanged }
        if let cap, v <= cap { return .invalid("Must be above the current cap of \(Money.usd(cap)).") }
        if v <= 0 { return .invalid("Must be above zero.") }
        return .to(v)
    }

    /// The "Cost cap" field: dollars, 0 removes the item's own cap. nil for text that is not a number of 0 or more.
    public static func parseCap(_ text: String) -> Double? {
        let r = parseAmount(text)
        return r.valid ? r.value : nil
    }
}
