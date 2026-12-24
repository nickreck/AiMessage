import Foundation

/// What `make` gives for a markdown text, kept for the texts used most recently so a redraw does not parse
/// the same text again. Holds at most `limit` values: two generations of half the limit each, where a hit in
/// the older one moves the value to the newer, and a full newer generation pushes the older one out. Every
/// call is O(1).
@MainActor
public final class MarkdownCache<Value> {
    public let limit: Int
    private let make: (String) -> Value
    private var current: [String: Value] = [:]
    private var previous: [String: Value] = [:]

    public init(limit: Int, make: @escaping (String) -> Value) {
        self.limit = max(2, limit)
        self.make = make
    }

    /// How many values are held.
    public var count: Int { current.count + previous.count }

    public subscript(text: String) -> Value {
        if let hit = current[text] { return hit }
        let value = previous.removeValue(forKey: text) ?? make(text)
        if current.count >= limit / 2 {
            previous = current
            current = [:]
        }
        current[text] = value
        return value
    }

    /// Drops every value held.
    public func removeAll() {
        current = [:]
        previous = [:]
    }
}
