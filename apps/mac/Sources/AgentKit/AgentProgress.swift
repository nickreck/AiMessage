import Foundation

/// How far an agent is through its own task list: steps done, steps in all, and what it is doing now.
public struct AgentProgress: Hashable, Sendable {
    public let done: Int
    public let total: Int
    public let current: String

    /// Nil when the row carries no progress or its list is empty.
    public init?(_ j: JSON) {
        let total = Int(j.int("total") ?? 0)
        guard total > 0 else { return nil }
        self.total = total
        done = min(max(Int(j.int("done") ?? 0), 0), total)
        current = j.str("current")
    }

    /// Done over total, 0...1.
    public var fraction: Double { Double(done) / Double(total) }

    /// "3 of 7 steps done · Writing tests", or "All 7 steps done" once the list is finished.
    public var words: String {
        let steps = total == 1 ? "step" : "steps"
        if done == total { return total == 1 ? "All 1 step done" : "All \(total) steps done" }
        let count = "\(done) of \(total) \(steps) done"
        return current.isEmpty ? count : "\(count) · \(current)"
    }
}
