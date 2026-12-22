import Foundation
@testable import AgentKit

/// A daemon that answers from a script: each "METHOD path" has a queue of answers, served in order, the last of which
/// repeats until another is queued. It records
/// every call. A call with no answer fails with a 404, so a test notices a call it did not expect.
final class StubDaemon: DaemonTransport, @unchecked Sendable {
    struct Call {
        let method: String
        let path: String
        let body: Any?

        /// The body as JSON text with sorted keys, to compare.
        var bodyText: String {
            guard let body, let data = try? JSONSerialization.data(withJSONObject: body, options: [.sortedKeys, .fragmentsAllowed, .withoutEscapingSlashes]) else { return "" }
            return String(decoding: data, as: UTF8.self)
        }
    }

    private let lock = NSLock()
    private var answers: [String: [Result<Data, DaemonError>]] = [:]
    /// How many answers of each queue were served.
    private var served: [String: Int] = [:]
    private var log: [Call] = []

    var calls: [Call] { lock.withLock { log } }

    /// Answers the call with this JSON, after the answers already queued for it.
    func answer(_ method: String, _ path: String, _ json: String) {
        lock.withLock { answers[method + " " + path, default: []].append(.success(Data(json.utf8))) }
    }

    /// Answers the call with an error status and the daemon's error body.
    func fail(_ method: String, _ path: String, status: Int, error: String, code: String = "") {
        let body = Data(#"{"error":"\#(error)","code":"\#(code)"}"#.utf8)
        lock.withLock { answers[method + " " + path, default: []].append(.failure(.http(status, error, body))) }
    }

    func call(_ method: String, _ path: String, _ body: Any?) async throws -> Data {
        let next: Result<Data, DaemonError>? = lock.withLock {
            log.append(Call(method: method, path: path, body: body))
            let key = method + " " + path
            guard let queue = answers[key], !queue.isEmpty else { return nil }
            let n = served[key, default: 0]
            served[key] = n + 1
            return queue[min(n, queue.count - 1)]
        }
        guard let next else { throw DaemonError.http(404, "no answer for \(method) \(path)", Data()) }
        return try next.get()
    }

    func events() -> AsyncStream<Data> { AsyncStream { $0.finish() } }
}
