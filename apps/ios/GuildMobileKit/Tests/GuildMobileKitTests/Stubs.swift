import AgentKit
import Foundation
import XCTest
@testable import GuildMobileKit

/// A daemon that answers from a table and records every request. Its event streams are scripted:
/// each events() call takes the next script, and once they run out a stream stays open, like a
/// live connection, until the caller lets go of it.
final class StubTransport: DaemonTransport, @unchecked Sendable {
    struct Request: Equatable, CustomStringConvertible {
        let method: String
        let path: String
        /// The body as sorted-keys JSON text; empty without a body.
        let body: String

        var description: String { "\(method) \(path) \(body)" }
    }

    /// One scripted stream: its events, then whether it ends.
    struct Script {
        var events: [Data]
        var ends = true
    }

    private let lock = NSLock()
    private var answers: [String: Result<Data, Error>] = [:]
    private var log: [Request] = []
    private var scripts: [Script] = []
    private var opened = 0

    init(scripts: [Script] = []) { self.scripts = scripts }

    /// Answers method path (without its query) with json, or with error.
    func answer(_ method: String, _ path: String, _ json: Any) {
        let data = try! JSONSerialization.data(withJSONObject: json)
        lock.withLock { answers["\(method) \(path)"] = .success(data) }
    }

    func fail(_ method: String, _ path: String, _ error: Error) {
        lock.withLock { answers["\(method) \(path)"] = .failure(error) }
    }

    var requests: [Request] { lock.withLock { log } }
    var streamsOpened: Int { lock.withLock { opened } }

    /// The requests other than GETs: what the phone asked the Mac to do.
    var posts: [Request] { requests.filter { $0.method != "GET" } }

    func call(_ method: String, _ path: String, _ body: Any?) async throws -> Data {
        let text = body.map { String(decoding: try! JSONSerialization.data(withJSONObject: $0, options: .sortedKeys), as: UTF8.self) } ?? ""
        let route = path.split(separator: "?", maxSplits: 1).first.map(String.init) ?? path
        let answer = lock.withLock {
            log.append(Request(method: method, path: path, body: text))
            return answers["\(method) \(route)"]
        }
        return try (answer ?? .success(Data("{}".utf8))).get()
    }

    func events() -> AsyncStream<Data> {
        let script = lock.withLock {
            opened += 1
            return scripts.isEmpty ? Script(events: [], ends: false) : scripts.removeFirst()
        }
        return AsyncStream { continuation in
            script.events.forEach { continuation.yield($0) }
            if script.ends { continuation.finish() }
        }
    }
}

/// Events as the daemon and RemoteDaemonClient send them.
enum Events {
    static func event(_ type: String, _ data: JSON = [:]) -> Data {
        try! JSONSerialization.data(withJSONObject: ["type": type, "data": data])
    }

    static let hello = event("hello")
    static let disconnected = event("_disconnected")
    static let githubUnreachable = Data(#"{"error":"github_unreachable","type":"_remote_error"}"#.utf8)

    static func refused(_ part: RemoteAuthPart) -> Data {
        Data(#"{"error":"unauthorized","part":"\#(part.rawValue)","type":"_remote_error"}"#.utf8)
    }
}

/// Records each wait between reconnects and returns at once; the wait numbered stopAt throws,
/// which ends the event loop.
final class WaitRecorder: @unchecked Sendable {
    private let lock = NSLock()
    private var log: [Duration] = []
    private let stopAt: Int

    init(stopAt: Int = .max) { self.stopAt = stopAt }

    var waits: [Duration] { lock.withLock { log } }

    var wait: Wait {
        { duration in
            let count = self.lock.withLock {
                self.log.append(duration)
                return self.log.count
            }
            if count >= self.stopAt { throw CancellationError() }
        }
    }
}

/// The Keychain as a dictionary.
final class MemorySecrets: SecretStore {
    private(set) var values: [SecretKey: String] = [:]

    func secret(_ key: SecretKey) -> String? { values[key] }
    func setSecret(_ value: String, _ key: SecretKey) throws { values[key] = value }
    func removeSecret(_ key: SecretKey) { values[key] = nil }
}

/// GitHub's device flow, answering with a fixed code and then whatever the test resolves.
final class StubDeviceFlow: DeviceSignIn, @unchecked Sendable {
    static let code = GitHubDeviceCode(deviceCode: "device-secret", userCode: "WDJB-MJHT",
                                       verificationURI: URL(string: "https://github.com/login/device")!,
                                       expiresIn: 900, interval: 5)

    private let lock = NSLock()
    private var pending: CheckedContinuation<String, Error>?
    private var early: Result<String, Error>?

    func start() async throws -> GitHubDeviceCode { Self.code }

    func token(for code: GitHubDeviceCode) async throws -> String {
        try await withCheckedThrowingContinuation { continuation in
            let ready: Result<String, Error>? = lock.withLock {
                if let early { return early }
                pending = continuation
                return nil
            }
            if let ready { continuation.resume(with: ready) }
        }
    }

    /// Ends the wait for approval with a token or an error.
    func resolve(_ result: Result<String, Error>) {
        let waiting: CheckedContinuation<String, Error>? = lock.withLock {
            defer { pending = nil }
            if pending == nil { early = result }
            return pending
        }
        waiting?.resume(with: result)
    }
}

/// A fresh, empty UserDefaults suite, removed when the test ends.
@MainActor
func isolatedDefaults(_ test: XCTestCase) -> UserDefaults {
    let name = "GuildMobileKitTests.\(UUID().uuidString)"
    let defaults = UserDefaults(suiteName: name)!
    test.addTeardownBlock { UserDefaults.standard.removePersistentDomain(forName: name) }
    return defaults
}

/// Polls condition until it holds, giving the main actor's other tasks a turn in between.
@MainActor
func eventually(_ what: String, timeout: Duration = .seconds(15), _ condition: () -> Bool,
                file: StaticString = #filePath, line: UInt = #line) async {
    let clock = ContinuousClock()
    let deadline = clock.now + timeout
    while !condition() {
        if clock.now > deadline {
            XCTFail("timed out waiting for \(what)", file: file, line: line)
            return
        }
        await Task.yield()
    }
}

let samplePairingLink = "guild://pair?v=1&code=PAIRCODE123&fp=\(String(repeating: "ab", count: 32))&port=7787&h=mac.local,100.64.0.2"

/// A connection over transport whose events loop never runs unless the test starts it.
@MainActor
func connection(_ transport: StubTransport, wait: WaitRecorder = WaitRecorder()) -> MacConnection {
    MacConnection(transport: transport, wait: wait.wait)
}

/// Pairing as the Mac answers it, recording what the phone sent.
final class StubPairer: @unchecked Sendable {
    struct Call: Equatable {
        let code: String
        let deviceName: String
        let githubToken: String
    }

    private let lock = NSLock()
    private var answer: Result<RemotePairResult, Error> = .success(RemotePairResult(deviceID: "dev1", token: "device-secret", githubLogin: "octocat"))
    private var log: [Call] = []

    var calls: [Call] { lock.withLock { log } }

    func answer(_ result: Result<RemotePairResult, Error>) { lock.withLock { answer = result } }

    var pair: Pairer {
        { link, name, token in
            try self.lock.withLock {
                self.log.append(Call(code: link.code, deviceName: name, githubToken: token))
                return try self.answer.get()
            }
        }
    }
}
