import Foundation
import Testing
@testable import AgentKit

@MainActor
private final class Clock {
    var date = Date(timeIntervalSince1970: 1_000_000)
    func advance(_ s: TimeInterval) { date = date.addingTimeInterval(s) }
}

@MainActor
private final class Fetcher {
    var calls: [String] = []
    var fail = false
    var gate: CheckedContinuation<Void, Never>?
    var hold = false

    func fetch(_ path: String) async throws -> JSON {
        calls.append(path)
        if hold { await withCheckedContinuation { gate = $0 } }
        if fail { throw URLError(.badServerResponse) }
        return ["path": path, "n": calls.count]
    }
    func release() { gate?.resume(); gate = nil; hold = false }
}

@MainActor
private func cache(_ clock: Clock, capacity: Int = 256) -> AnalyticsCache {
    AnalyticsCache(capacity: capacity, freshFor: 60, now: { clock.date })
}

@Suite("Analytics cache")
@MainActor
struct AnalyticsCacheTests {
    @Test func secondCallIsServedFromTheCache() async throws {
        let f = Fetcher(), c = cache(Clock())
        let a = try await c.json("/a", live: false, fetch: f.fetch)
        let b = try await c.json("/a", live: false, fetch: f.fetch)
        #expect(f.calls == ["/a"])
        #expect(a["n"] as? Int == b["n"] as? Int)
        #expect(c.count == 1)
    }

    @Test func liveEntryExpiresAfterSixtySecondsButPastOneStays() async throws {
        let clock = Clock(), f = Fetcher(), c = cache(clock)
        _ = try await c.json("/live", live: true, fetch: f.fetch)
        _ = try await c.json("/past", live: false, fetch: f.fetch)
        clock.advance(59)
        _ = try await c.json("/live", live: true, fetch: f.fetch)
        #expect(f.calls == ["/live", "/past"])
        clock.advance(2)
        _ = try await c.json("/live", live: true, fetch: f.fetch)
        _ = try await c.json("/past", live: false, fetch: f.fetch)
        #expect(f.calls == ["/live", "/past", "/live"])
        clock.advance(100_000)
        _ = try await c.json("/past", live: false, fetch: f.fetch)
        #expect(f.calls.count == 3)
    }

    @Test func fullCacheEvictsTheLeastRecentlyUsedAndAHitCountsAsUse() async throws {
        let f = Fetcher(), c = cache(Clock(), capacity: 2)
        _ = try await c.json("/a", live: false, fetch: f.fetch)
        _ = try await c.json("/b", live: false, fetch: f.fetch)
        _ = try await c.json("/a", live: false, fetch: f.fetch)  // /b is now the oldest
        _ = try await c.json("/c", live: false, fetch: f.fetch)  // evicts /b
        #expect(c.count == 2)
        _ = try await c.json("/a", live: false, fetch: f.fetch)
        #expect(f.calls == ["/a", "/b", "/c"])
        _ = try await c.json("/b", live: false, fetch: f.fetch)
        #expect(f.calls == ["/a", "/b", "/c", "/b"])
    }

    @Test func concurrentCallsForOnePathFetchOnce() async throws {
        let f = Fetcher(), c = cache(Clock())
        f.hold = true
        let one = Task { @MainActor () async throws -> String in
            try await c.json("/a", live: false, fetch: f.fetch)["path"] as? String ?? ""
        }
        let two = Task { @MainActor () async throws -> String in
            try await c.json("/a", live: false, fetch: f.fetch)["path"] as? String ?? ""
        }
        while f.gate == nil { await Task.yield() }
        f.release()
        #expect(try await one.value == "/a")
        #expect(try await two.value == "/a")
        #expect(f.calls == ["/a"])
    }

    @Test func failedFetchThrowsAndIsNotCached() async throws {
        let f = Fetcher(), c = cache(Clock())
        f.fail = true
        await #expect(throws: URLError.self) { _ = try await c.json("/a", live: false, fetch: f.fetch) }
        #expect(c.count == 0)
        f.fail = false
        let v = try await c.json("/a", live: false, fetch: f.fetch)
        #expect(v["path"] as? String == "/a")
        #expect(f.calls == ["/a", "/a"])
    }

    @Test func cancelledCallerThrowsButTheFetchStillFillsTheCache() async throws {
        let f = Fetcher(), c = cache(Clock())
        f.hold = true
        let caller = Task { @MainActor () async throws -> Int in
            try await c.json("/a", live: false, fetch: f.fetch).count
        }
        while f.gate == nil { await Task.yield() }
        caller.cancel()
        f.release()
        await #expect(throws: CancellationError.self) { try await caller.value }
        while c.count == 0 { await Task.yield() }
        _ = try await c.json("/a", live: false, fetch: f.fetch)
        #expect(f.calls == ["/a"])
    }

    @Test func removeAllEmptiesTheCache() async throws {
        let f = Fetcher(), c = cache(Clock())
        _ = try await c.json("/a", live: false, fetch: f.fetch)
        _ = try await c.json("/b", live: false, fetch: f.fetch)
        c.removeAll()
        #expect(c.count == 0)
        _ = try await c.json("/a", live: false, fetch: f.fetch)
        #expect(f.calls == ["/a", "/b", "/a"])
    }

    @Test func rowWindowPagesInFifties() {
        var w = RowWindow()
        #expect(RowWindow.step == 50)
        #expect([0, 49, 50, 51, 120].map { w.shown($0) } == [0, 49, 50, 50, 50])
        #expect([0, 49, 50, 51, 120].map { w.remaining($0) } == [0, 0, 0, 1, 70])
        w.showMore()
        #expect([0, 49, 50, 51, 120].map { w.shown($0) } == [0, 49, 50, 51, 100])
        #expect(w.remaining(120) == 20)
        w.showMore()
        #expect(w.shown(120) == 120)
        #expect(w.remaining(120) == 0)
    }

    @Test func onlyThePresentPeriodAndQuestionsAreLive() {
        #expect(AnalyticsPaths.isLive(path: AnalyticsPaths.report(.month, page: 0)))
        #expect(AnalyticsPaths.isLive(path: ExploreQuery(by: ["day"]).path(.week, page: 0)))
        #expect(!AnalyticsPaths.isLive(path: AnalyticsPaths.report(.month, page: 3)))
        #expect(!AnalyticsPaths.isLive(path: AnalyticsPaths.business(.year, page: 10)))
        #expect(AnalyticsPaths.isLive(path: AnalyticsPaths.questions))
        #expect(!AnalyticsPaths.isLive(path: AnalyticsPaths.schema))
    }
}
