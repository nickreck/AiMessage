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

    /// One running fetch. Its identity lets a finishing fetch clear only its own entry.
    private final class Flight {
        var task: Task<Answer, Error>?
    }

    /// Resumes one waiting caller exactly once: with the fetch's result, or with `CancellationError` if the caller is cancelled first.
    private final class Waiter: @unchecked Sendable {
        private let lock = NSLock()
        private var continuation: CheckedContinuation<Answer, Error>?
        private var finished = false
        private var cancelled = false

        func install(_ c: CheckedContinuation<Answer, Error>) {
            lock.lock()
            if cancelled {
                finished = true
                lock.unlock()
                c.resume(throwing: CancellationError())
            } else {
                continuation = c
                lock.unlock()
            }
        }

        func finish(_ result: Result<Answer, Error>) {
            lock.lock()
            guard !finished, let c = continuation else { lock.unlock(); return }
            finished = true
            continuation = nil
            lock.unlock()
            c.resume(with: result)
        }

        func cancel() {
            lock.lock()
            cancelled = true
            guard !finished, let c = continuation else { lock.unlock(); return }
            finished = true
            continuation = nil
            lock.unlock()
            c.resume(throwing: CancellationError())
        }
    }

    private let capacity: Int
    private let freshFor: TimeInterval
    private let now: @MainActor () -> Date
    private var entries: [String: Entry] = [:]
    private var inFlight: [String: Flight] = [:]
    private var generation = 0
    private var tick = 0

    public init(capacity: Int = 256, freshFor: TimeInterval = 60, now: @escaping @MainActor () -> Date = { Date() }) {
        self.capacity = max(1, capacity)
        self.freshFor = freshFor
        self.now = now
    }

    public var count: Int { entries.count }

    /// Forgets every answer and every running fetch; a fetch that finishes afterwards stores nothing.
    public func removeAll() {
        generation += 1
        entries.removeAll()
        inFlight.removeAll()
    }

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
        let flight: Flight
        if let running = inFlight[path] {
            flight = running
        } else {
            let started = generation
            let fresh = Flight()
            fresh.task = Task { @MainActor in
                defer { if self.inFlight[path] === fresh { self.inFlight[path] = nil } }
                let value = try await fetch(path)
                if self.generation == started { self.store(path, value, live: live) }
                return Answer(json: value)
            }
            inFlight[path] = fresh
            flight = fresh
        }
        guard let task = flight.task else { throw CancellationError() }
        return try await wait(for: task).json
    }

    private func wait(for task: Task<Answer, Error>) async throws -> Answer {
        let waiter = Waiter()
        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { (c: CheckedContinuation<Answer, Error>) in
                waiter.install(c)
                Task { waiter.finish(await task.result) }
            }
        } onCancel: {
            waiter.cancel()
        }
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
