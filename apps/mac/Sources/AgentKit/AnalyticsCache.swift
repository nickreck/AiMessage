import Foundation

/// Answers of the Analytics window, kept for as long as the window is open. Bounded: the least recently used entry goes first.
/// A live answer (the current period) is refetched once it is older than `freshFor`; a past one is kept.
@MainActor public final class AnalyticsCache {
    private struct Entry {
        var value: JSON
        var storedAt: Date
        var live: Bool
        var used: Int
    }

    /// A JSON answer crossing the task boundary. It is only ever created, stored and read on the main actor.
    private struct Answer: @unchecked Sendable { let json: JSON }

    private let capacity: Int
    private let freshFor: TimeInterval
    private let now: @MainActor () -> Date
    private var entries: [String: Entry] = [:]
    private var inFlight: [String: Task<Answer, Error>] = [:]
    private var tick = 0

    public init(capacity: Int = 256, freshFor: TimeInterval = 60, now: @escaping @MainActor () -> Date = { Date() }) {
        self.capacity = max(1, capacity)
        self.freshFor = freshFor
        self.now = now
    }

    public var count: Int { entries.count }

    public func removeAll() { entries.removeAll() }

    /// The cached answer for `path`, or the result of `fetch` (shared by every caller asking for the same path while it runs).
    /// A cancelled caller throws `CancellationError`; the shared fetch keeps running and still fills the cache.
    public func json(_ path: String, live: Bool, fetch: @escaping @MainActor (String) async throws -> JSON) async throws -> JSON {
        if var hit = entries[path] {
            if hit.live && now().timeIntervalSince(hit.storedAt) >= freshFor {
                entries[path] = nil
            } else {
                tick += 1
                hit.used = tick
                entries[path] = hit
                return hit.value
            }
        }
        let task: Task<Answer, Error>
        if let running = inFlight[path] {
            task = running
        } else {
            task = Task { @MainActor in
                defer { self.inFlight[path] = nil }
                let value = try await fetch(path)
                self.store(path, value, live: live)
                return Answer(json: value)
            }
            inFlight[path] = task
        }
        let answer = try await task.value
        try Task.checkCancellation()
        return answer.json
    }

    private func store(_ path: String, _ value: JSON, live: Bool) {
        tick += 1
        entries[path] = Entry(value: value, storedAt: now(), live: live, used: tick)
        while entries.count > capacity, let oldest = entries.min(by: { $0.value.used < $1.value.used })?.key {
            entries[oldest] = nil
        }
    }
}

/// How many rows of a long table show: 50 at first, 50 more each time the reader asks.
public struct RowWindow: Equatable, Sendable {
    public static let step = 50
    public private(set) var limit: Int = RowWindow.step

    public init() {}

    public func shown(_ total: Int) -> Int { min(total, limit) }
    public func remaining(_ total: Int) -> Int { max(0, total - limit) }
    public mutating func showMore() { limit += RowWindow.step }
}
