import Foundation

/// Spots one key (a view and the kind of layout work it asked for) being marked dirty far more often than any
/// healthy view is, so a layout loop can be named before AppKit gives up on the window.
///
/// Pure state: the caller says what was marked and when (any increasing clock, in seconds). Counts start over every
/// `window` seconds. `note` returns the count when a key reaches `threshold` within one window, at most once per
/// `cooldown` per key, and nil otherwise.
public struct LayoutBurst<Key: Hashable & Sendable>: Sendable {
    public let window: Double
    public let threshold: Int
    public let cooldown: Double

    private var windowStart: Double?
    private var counts: [Key: Int] = [:]
    private var reportedAt: [Key: Double] = [:]

    public init(window: Double = 1, threshold: Int = 250, cooldown: Double = 60) {
        self.window = window
        self.threshold = threshold
        self.cooldown = cooldown
    }

    public mutating func note(_ key: Key, at now: Double) -> Int? {
        if let start = windowStart, now - start < window {
            // Same window: keep counting.
        } else {
            windowStart = now
            counts.removeAll(keepingCapacity: true)
            reportedAt = reportedAt.filter { now - $0.value < cooldown }
        }
        let n = (counts[key] ?? 0) + 1
        counts[key] = n
        guard n == threshold else { return nil }
        if let last = reportedAt[key], now - last < cooldown { return nil }
        reportedAt[key] = now
        return n
    }

    /// How many times `key` was marked in the current window.
    public func count(_ key: Key) -> Int { counts[key] ?? 0 }
}
