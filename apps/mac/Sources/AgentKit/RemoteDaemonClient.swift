import Foundation
import Synchronization

/// Talks to a Mac's daemon from a paired phone, over the daemon's TLS listener. Every request
/// carries the device token from pairing and the person's GitHub token; the connection is
/// trusted only when the Mac shows the certificate it showed at pairing.
public final class RemoteDaemonClient: DaemonTransport {
    /// The Mac's addresses, tried in order starting with the one that answered last.
    public let hosts: [String]
    public let port: Int
    /// The pinned certificate's SHA-256, as 64 lowercase hex characters.
    public let fingerprint: String

    private let deviceToken: String
    private let githubToken: String
    private let session: URLSession
    private let wait: @Sendable (Duration) async throws -> Void
    /// The index into hosts of the address that answered last.
    private let preferred = Mutex(0)

    /// How long a call may wait for its answer before the next address is tried.
    static let callTimeout: TimeInterval = 30
    /// How long the event stream may stay silent. The daemon sends a comment every 30s,
    /// so a longer silence means the connection is gone.
    static let eventsIdleTimeout: TimeInterval = 90

    public convenience init(hosts: [String], port: Int, deviceToken: String, githubToken: String, fingerprint: String) {
        self.init(hosts: hosts, port: port, deviceToken: deviceToken, githubToken: githubToken,
                  fingerprint: fingerprint, configuration: .ephemeral, wait: { try await Task.sleep(for: $0) })
    }

    /// Takes the URLSession configuration (tests stub the network through its protocol
    /// classes) and the wait between reconnects.
    init(hosts: [String], port: Int, deviceToken: String, githubToken: String, fingerprint: String,
         configuration: URLSessionConfiguration, wait: @escaping @Sendable (Duration) async throws -> Void) {
        self.hosts = hosts
        self.port = port
        self.deviceToken = deviceToken
        self.githubToken = githubToken
        self.fingerprint = fingerprint
        self.wait = wait
        session = URLSession(configuration: configuration, delegate: RemotePinningDelegate(pin: fingerprint),
                             delegateQueue: nil)
    }

    deinit { session.invalidateAndCancel() }

    /// Redeems a pairing link's one-time code and returns the phone's device token. This is the
    /// one request that carries no device token; the GitHub token must still pass.
    public static func pair(_ link: PairingLink, deviceName: String, githubToken: String) async throws -> RemotePairResult {
        try await pair(link, deviceName: deviceName, githubToken: githubToken, configuration: .ephemeral)
    }

    static func pair(_ link: PairingLink, deviceName: String, githubToken: String,
                     configuration: URLSessionConfiguration) async throws -> RemotePairResult {
        let client = RemoteDaemonClient(hosts: link.hosts, port: link.port, deviceToken: "", githubToken: githubToken,
                                        fingerprint: link.fingerprint, configuration: configuration, wait: { _ in })
        let data = try await client.call("POST", "/v1/remote/pair", ["code": link.code, "device_name": deviceName])
        return try JSONDecoder().decode(RemotePairResult.self, from: data)
    }

    // MARK: DaemonTransport

    public func call(_ method: String, _ path: String, _ body: Any?) async throws -> Data {
        let payload = try body.map { try JSONSerialization.data(withJSONObject: $0) }
        let (data, response) = try await firstAnswer { host in
            try await self.session.data(for: try self.request(method, path, payload, host: host, timeout: Self.callTimeout))
        }
        if let error = RemoteError.from(status: Self.status(response), body: data) { throw error }
        return data
    }

    /// The daemon's events, as on the Mac. It reconnects with backoff after a drop, a network
    /// failure or a 503, and yields a "_remote_error" event for a 401 or a 503. A 401 ends the
    /// stream: only signing in or pairing again fixes it, so the caller opens a new one then.
    public func events() -> AsyncStream<Data> {
        AsyncStream { continuation in
            let task = Task {
                await self.streamEvents(into: continuation)
                continuation.finish()
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    // MARK: Internals

    private func streamEvents(into continuation: AsyncStream<Data>.Continuation) async {
        var backoff = RemoteBackoff()
        while !Task.isCancelled {
            do {
                try await readEvents(onConnected: { backoff.reset() }, onEvent: { continuation.yield($0) })
                continuation.yield(disconnectedEvent)
            } catch let error as RemoteError {
                continuation.yield(error.event ?? disconnectedEvent)
                if case .unauthorized = error { return }
            } catch {
                if Task.isCancelled { return }
                continuation.yield(disconnectedEvent)
            }
            do { try await wait(backoff.next()) } catch { return }
        }
    }

    /// Reads one connection of the event stream until it ends.
    private func readEvents(onConnected: () -> Void, onEvent: (Data) -> Void) async throws {
        let (bytes, response) = try await firstAnswer { host in
            var request = try self.request("GET", "/v1/events", nil, host: host, timeout: Self.eventsIdleTimeout)
            request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
            return try await self.session.bytes(for: request)
        }
        let status = Self.status(response)
        if !(200..<300).contains(status) {
            let body = try await Self.prefix(of: bytes, limit: Self.errorBodyLimit)
            if let error = RemoteError.from(status: status, body: body) { throw error }
        }
        onConnected()
        try await Self.forEachEvent(in: bytes, onEvent)
    }

    /// The most of an error body read; an error body is a short JSON object.
    static let errorBodyLimit = 64 * 1024
    /// The most bytes of the event stream held before they go to the parser.
    static let eventChunkSize = 4096

    /// The first limit bytes of bytes; the rest is never read.
    static func prefix<Bytes: AsyncSequence>(of bytes: Bytes, limit: Int) async throws -> Data where Bytes.Element == UInt8 {
        var body: [UInt8] = []
        for try await byte in bytes {
            body.append(byte)
            if body.count >= limit { break }
        }
        return Data(body)
    }

    /// Parses an event stream into events. Bytes go to the parser in chunks, each ending at a
    /// newline (so an event is delivered as soon as its blank line arrives) or at eventChunkSize.
    static func forEachEvent<Bytes: AsyncSequence>(in bytes: Bytes, _ onEvent: (Data) -> Void) async throws
        where Bytes.Element == UInt8 {
        var parser = RemoteEventParser()
        var chunk: [UInt8] = []
        chunk.reserveCapacity(eventChunkSize)
        for try await byte in bytes {
            chunk.append(byte)
            guard byte == UInt8(ascii: "\n") || chunk.count >= eventChunkSize else { continue }
            parser.feed(Data(chunk)).forEach(onEvent)
            chunk.removeAll(keepingCapacity: true)
        }
    }

    /// Runs attempt against each host until one answers, starting with the one that answered
    /// last. Only network failures move on to the next host; an HTTP answer of any status counts.
    private func firstAnswer<T>(_ attempt: (String) async throws -> T) async throws -> T {
        let start = preferred.withLock { $0 }
        var failure = "This Mac has no addresses."
        for offset in hosts.indices {
            let index = (start + offset) % hosts.count
            do {
                let result = try await attempt(hosts[index])
                preferred.withLock { $0 = index }
                return result
            } catch let error as URLError {
                if Task.isCancelled { throw CancellationError() }
                failure = error.localizedDescription
            }
        }
        throw RemoteError.unreachable(failure)
    }

    private func request(_ method: String, _ path: String, _ payload: Data?, host: String,
                         timeout: TimeInterval) throws -> URLRequest {
        guard let url = Self.url(host: host, port: port, path: path) else { throw URLError(.badURL) }
        var request = URLRequest(url: url, timeoutInterval: timeout)
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if !deviceToken.isEmpty { request.setValue("Bearer \(deviceToken)", forHTTPHeaderField: "Authorization") }
        request.setValue(githubToken, forHTTPHeaderField: "X-GitHub-Token")
        if let payload {
            request.httpBody = payload
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        return request
    }

    /// The https URL of path on host, which may be a name, an IPv4 address or an IPv6 address
    /// (bracketed or not, with or without a zone such as %en0).
    static func url(host: String, port: Int, path: String) -> URL? {
        let literal = host.contains(":") && !host.hasPrefix("[") ? "[\(host)]" : host
        let escaped = literal.replacingOccurrences(of: "%", with: "%25")
        return URL(string: "https://\(escaped):\(port)\(path)")
    }

    private static func status(_ response: URLResponse) -> Int { (response as? HTTPURLResponse)?.statusCode ?? 0 }
}

extension RemoteDaemonClient: SecretRedacting {
    public var redactedFields: [(String, Any)] {
        [("hosts", hosts), ("port", port), ("fingerprint", fingerprint),
         ("deviceToken", redacted(deviceToken)), ("githubToken", redacted(githubToken))]
    }
}
