import Foundation
import XCTest
@testable import AgentKit

/// One poll of a sign-in at a time, whoever asks (a button press, a view coming back, two views at once), and a sign-in
/// whose poll stopped because its view went away finishes when a view resumes it.
@MainActor
final class CloudSignInResumeTests: XCTestCase {
    /// The wait between polls: the first is held until released or until its task is cancelled; later ones return at once.
    private final class HeldFirstWait: @unchecked Sendable {
        private let lock = NSLock()
        private var started = 0
        private var released = false
        private var cancelled = false
        private var held: CheckedContinuation<Void, Error>?

        /// How many waits began.
        var count: Int { lock.withLock { started } }

        func wait(_: Duration) async throws {
            guard lock.withLock({ started += 1; return started == 1 }) else { return }
            try await withTaskCancellationHandler {
                try await withCheckedThrowingContinuation { (c: CheckedContinuation<Void, Error>) in
                    let outcome: Result<Void, Error>? = lock.withLock {
                        if cancelled { return .failure(CancellationError()) }
                        if released { return .success(()) }
                        held = c
                        return nil
                    }
                    if let outcome { c.resume(with: outcome) }
                }
            } onCancel: {
                lock.withLock { () -> CheckedContinuation<Void, Error>? in
                    cancelled = true
                    defer { held = nil }
                    return held
                }?.resume(throwing: CancellationError())
            }
        }

        func release() {
            lock.withLock { () -> CheckedContinuation<Void, Error>? in
                released = true
                defer { held = nil }
                return held
            }?.resume()
        }
    }

    private var daemon: StubDaemon!
    private var waits: HeldFirstWait!
    private var model: CloudSyncModel!
    /// How many tasks started by `begin` have returned.
    private var ended = 0

    override func setUp() async throws {
        daemon = StubDaemon()
        daemon.answer("POST", "/v1/cloud/signin", #"{"user_code":"ABCD-1234","verification_uri":"https://github.com/login/device","interval":5}"#)
        daemon.answer("POST", "/v1/cloud/signin/poll", #"{"status":"signed_in","login":"octo"}"#)
        daemon.answer("GET", "/v1/cloud", #"{"url":"https://d1.cloudfront.net","signed_in":true,"login":"octo","repos":[]}"#)
        waits = HeldFirstWait()
        model = CloudSyncModel(daemon: daemon, wait: waits.wait)
    }

    private func count(_ path: String) -> Int { daemon.calls.filter { $0.path == path }.count }

    /// Polls a condition for up to 15 seconds.
    private func eventually(_ condition: () -> Bool) async throws -> Bool {
        let deadline = Date().addingTimeInterval(15)
        while !condition(), Date() < deadline { try await Task.sleep(for: .milliseconds(10)) }
        return condition()
    }

    /// Runs body as a view's task would, counting it in `ended` when it returns: a test waits for that with a deadline,
    /// since awaiting a task that never returns would hang the run.
    private func begin(_ body: @escaping @MainActor () async -> Void) -> Task<Void, Never> {
        Task {
            await body()
            ended += 1
        }
    }

    /// A sign-in started by the button, held in its first wait before any poll.
    private func startedAndWaiting() async throws -> Task<Void, Never> {
        let task = begin { await self.model.startSignIn() }
        let waiting = try await eventually { waits.count == 1 }
        XCTAssertTrue(waiting, "the sign-in started and waits before its first poll")
        return task
    }

    private func assertSignedInOnce(file: StaticString = #filePath, line: UInt = #line) {
        XCTAssertNil(model.signIn, file: file, line: line)
        XCTAssertEqual(model.status?.login, "octo", file: file, line: line)
        XCTAssertEqual(model.error, "", file: file, line: line)
        XCTAssertEqual(count("/v1/cloud/signin"), 1, "one sign-in started", file: file, line: line)
        XCTAssertEqual(count("/v1/cloud/signin/poll"), 1, "one poll", file: file, line: line)
    }

    func testResumeWithNoCodePendingPollsNothing() async {
        await model.resumeSignIn()
        XCTAssertTrue(daemon.calls.isEmpty, "\(daemon.calls.map(\.path))")
        XCTAssertEqual(waits.count, 0)
    }

    func testASignInCancelledMidWaitFinishesWhenResumed() async throws {
        let left = try await startedAndWaiting()
        left.cancel()
        let stopped = try await eventually { ended == 1 }
        XCTAssertTrue(stopped, "the cancelled poll returned")
        XCTAssertEqual(model.signIn?.userCode, "ABCD-1234", "leaving keeps the code on screen")
        XCTAssertEqual(count("/v1/cloud/signin/poll"), 0, "nothing polled once it was left")

        _ = begin { await self.model.resumeSignIn() }
        let resumed = try await eventually { ended == 2 }
        XCTAssertTrue(resumed, "the cancelled poll let go of the guard, so the resume polled and returned")

        assertSignedInOnce()
    }

    func testWhileAPollRunsNoOtherStarts() async throws {
        _ = try await startedAndWaiting()
        _ = begin { await self.model.resumeSignIn() }
        await model.startSignIn() // another view's button: returns at once
        try await Task.sleep(for: .milliseconds(200)) // a window in which no second poll may start
        XCTAssertEqual(waits.count, 1, "no second poll loop waits")
        XCTAssertEqual(count("/v1/cloud/signin"), 1, "no second sign-in started")
        XCTAssertEqual(count("/v1/cloud/signin/poll"), 0)

        XCTAssertEqual(ended, 0, "the resume waits for the poll in progress")

        waits.release()
        let bothReturned = try await eventually { ended == 2 }
        XCTAssertTrue(bothReturned, "the poll ended and the waiting resume returned")

        assertSignedInOnce()
        XCTAssertEqual(waits.count, 1, "the resume found nothing left to poll")
    }

    func testAResumeWaitingOnACancelledPollTakesOver() async throws {
        let leaving = try await startedAndWaiting()
        _ = begin { await self.model.resumeSignIn() } // the view that replaces it appears first
        try await Task.sleep(for: .milliseconds(200)) // a window in which it must not poll alongside
        XCTAssertEqual(waits.count, 1)

        leaving.cancel()
        let bothReturned = try await eventually { ended == 2 }
        XCTAssertTrue(bothReturned, "the waiting resume polled once the cancelled one let go, and returned")

        assertSignedInOnce()
        XCTAssertEqual(waits.count, 2, "the resume waited its own interval before polling")
    }
}
