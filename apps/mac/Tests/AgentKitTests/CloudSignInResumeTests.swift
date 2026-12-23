import Foundation
import XCTest
@testable import AgentKit

/// A sign-in whose polling stopped because its view went away (the wizard's Cloud step left, Settings closed) finishes
/// when the view comes back and polls again.
@MainActor
final class CloudSignInResumeTests: XCTestCase {
    /// The wait between polls: the first blocks until its task is cancelled, the later ones return at once.
    private final class FirstWaitBlocks: @unchecked Sendable {
        private let lock = NSLock()
        private var started = 0

        var count: Int { lock.withLock { started } }

        func wait(_: Duration) async throws {
            let n = lock.withLock { started += 1; return started }
            if n == 1 { try await Task.sleep(for: .seconds(3600)) } // ends only by cancellation
        }
    }

    func testASignInCancelledMidWaitFinishesWhenPolledAgain() async throws {
        let daemon = StubDaemon()
        daemon.answer("POST", "/v1/cloud/signin", #"{"user_code":"ABCD-1234","verification_uri":"https://github.com/login/device","interval":5}"#)
        daemon.answer("POST", "/v1/cloud/signin/poll", #"{"status":"signed_in","login":"octo"}"#)
        daemon.answer("GET", "/v1/cloud", #"{"url":"https://d1.cloudfront.net","signed_in":true,"login":"octo","repos":[]}"#)
        let waits = FirstWaitBlocks()
        let model = CloudSyncModel(daemon: daemon, wait: waits.wait)

        let left = Task { await model.startSignIn() }
        let deadline = Date().addingTimeInterval(15)
        while waits.count == 0, Date() < deadline { try await Task.sleep(for: .milliseconds(10)) }
        XCTAssertEqual(waits.count, 1, "the sign-in started and waits before its first poll")
        left.cancel()
        await left.value

        XCTAssertEqual(model.signIn?.userCode, "ABCD-1234", "leaving keeps the code on screen")
        XCTAssertFalse(daemon.calls.contains { $0.path == "/v1/cloud/signin/poll" }, "nothing polled once it was left")

        await model.pollSignIn()

        XCTAssertNil(model.signIn)
        XCTAssertEqual(model.status?.signedIn, true)
        XCTAssertEqual(model.status?.login, "octo")
        XCTAssertEqual(model.error, "")
        XCTAssertEqual(daemon.calls.filter { $0.path == "/v1/cloud/signin/poll" }.count, 1)
    }
}
