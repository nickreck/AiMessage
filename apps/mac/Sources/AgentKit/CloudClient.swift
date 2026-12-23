import Foundation

/// What a cloud feed yields.
public enum CloudFeedEvent: Equatable, Sendable {
    /// The feed (re)connected. Records written while it was down follow, from the last one seen.
    case connected
    /// A record was written.
    case record(CloudRecord)
    /// A command for the Mac reading the feed to run (only with a machine id).
    case command(CloudCommand)
    /// A command got its result.
    case commandResult(CloudCommand)
    /// Who is looking at the repo's items changed: everyone looking now, this device too.
    case presence([CloudViewer])
    /// The connection dropped, with the error if it failed with one; the feed reconnects after
    /// a backoff.
    case dropped(CloudError?)
    /// An event could not be read (a badAnswer saying why) and was skipped; the feed carries on.
    case skipped(CloudError)
    /// The feed stopped for good with this error, such as a token GitHub refused. Open a new
    /// feed, from the last record seen, once the person has acted.
    case ended(CloudError)
}

/// Talks to the hosted Guild cloud: one base address, every call signed with the person's GitHub
/// App token. The token is sent to that address only: requests are built from it alone, and
/// redirects are never followed.
public final class CloudClient: Sendable {
    /// The cloud's address, such as https://d111111abcdef8.cloudfront.net, without a trailing slash.
    public let baseURL: URL

    private let token: String
    private let session: URLSession
    private let wait: @Sendable (Duration) async throws -> Void
    private let bodyLimit: Int

    /// How long a call may wait for its answer.
    static let callTimeout: TimeInterval = 30
    /// How long the feed may stay silent. The cloud pings every 15s, so a longer silence means the
    /// connection is gone.
    static let feedIdleTimeout: TimeInterval = 45
    /// The most of an error body read; an error body is a short JSON object.
    static let errorBodyLimit = 64 * 1024
    /// The largest successful answer read; a larger one is a badAnswer. A records page has at most
    /// 500 records, and real ones are a few KB each, so this is far above any page seen; a caller
    /// that still meets it can ask for a smaller page.
    static let successBodyLimit = 32 * 1024 * 1024
    /// The most bytes of the feed held before they go to the parser.
    static let feedChunkSize = 4096

    /// A client for the cloud at baseURL, or nil when baseURL is not a cloud address (see address(_:)).
    public convenience init?(baseURL: String, token: String) {
        self.init(baseURL: baseURL, token: token, configuration: .ephemeral, wait: { try await Task.sleep(for: $0) })
    }

    /// Takes the URLSession configuration (tests stub the network through its protocol classes),
    /// the wait between reconnects and the largest successful answer.
    init?(baseURL: String, token: String, configuration: URLSessionConfiguration,
          wait: @escaping @Sendable (Duration) async throws -> Void, bodyLimit: Int = successBodyLimit) {
        guard let url = Self.address(baseURL) else { return nil }
        self.baseURL = url
        self.token = token
        self.wait = wait
        self.bodyLimit = bodyLimit
        let config = configuration.copy() as! URLSessionConfiguration
        config.urlCache = nil
        config.requestCachePolicy = .reloadIgnoringLocalCacheData
        config.httpCookieStorage = nil
        config.httpShouldSetCookies = false
        session = URLSession(configuration: config, delegate: RedirectRefusal(), delegateQueue: nil)
    }

    deinit { session.invalidateAndCancel() }

    /// The cloud address text names, normalized, or nil when it is not one: it must be https (or
    /// http to this device itself, for a cloud run locally), with a host and nothing after it but
    /// an optional slash.
    public static func address(_ text: String) -> URL? {
        guard let parts = URLComponents(string: text.trimmingCharacters(in: .whitespacesAndNewlines)),
              let scheme = parts.scheme?.lowercased(), let host = parts.host, !host.isEmpty,
              parts.user == nil, parts.password == nil, parts.query == nil, parts.fragment == nil,
              parts.path.isEmpty || parts.path == "/"
        else { return nil }
        let loopback = ["localhost", "127.0.0.1", "::1"].contains(host.lowercased())
        guard scheme == "https" || (scheme == "http" && loopback) else { return nil }
        var origin = URLComponents()
        origin.scheme = scheme
        origin.host = host
        origin.port = parts.port
        return origin.url
    }

    // MARK: Calls

    /// The signed-in GitHub account.
    public func me() async throws -> CloudMe {
        try await call("GET", "/v1/me")
    }

    /// The signed-in person's Macs and the repos each syncs.
    public func machines() async throws -> [CloudMachine] {
        try await call("GET", "/v1/machines")
    }

    /// The repo's records written after the seq after, at most limit (1...500) of them.
    public func records(_ repo: CloudRepo, after: Int64 = 0, limit: Int = 200) async throws -> CloudRecordPage {
        try await call("GET", "/v1/repos/\(repo.slug)/records",
                       query: [URLQueryItem(name: "after", value: String(after)),
                               URLQueryItem(name: "limit", value: String(limit))])
    }

    /// Asks the Mac that owns target to do action: target is a record id of the action's kind, or
    /// a machine id for work.create. Sending the same idemKey again returns the command already sent.
    public func send(_ action: CloudAction, to target: String, in repo: CloudRepo,
                     idemKey: String = UUID().uuidString) async throws -> CloudCommand {
        let post: [String: Any] = [
            "kind": action.targetKind, "id": target, "action": action.name, "idem_key": idemKey,
            "args": try JSONSerialization.jsonObject(with: action.encodedArgs()),
        ]
        return try await call("POST", "/v1/repos/\(repo.slug)/commands",
                              body: try JSONSerialization.data(withJSONObject: post, options: .sortedKeys))
    }

    /// A command and, once it has one, its result.
    public func command(_ id: String, in repo: CloudRepo) async throws -> CloudCommand {
        try await call("GET", "/v1/repos/\(repo.slug)/commands/\(Self.segment(id))")
    }

    /// The reply to a command the signed-in person sent, or nil while there is none: the Mac has not written it, the
    /// command asks for none, or it expired. Someone else's reply is never found.
    public func reply(_ commandID: String) async throws -> CloudReply? {
        do {
            return try await call("GET", "/v1/me/records/reply/\(Self.segment(commandID))")
        } catch CloudError.notFound {
            return nil
        }
    }

    /// Says what of the repo the device shows now, replacing what it said before (no items: nothing), and returns
    /// everyone looking. A phone names its own device id; past the cloud's phones per person it is tooManyDevices.
    public func putPresence(_ repo: CloudRepo, deviceID: String, device: CloudDevice, items: [CloudPresenceItem]) async throws -> [CloudViewer] {
        let body = try JSONEncoder().encode(PresencePut(machineID: deviceID, device: device, items: items))
        let answer: CloudPresenceAnswer = try await call("PUT", "/v1/repos/\(repo.slug)/presence", body: body)
        return answer.viewers.map { $0.of(repo) }
    }

    /// Registers the phone's push token for the repo; teammates asks for notifications about other people's items too.
    /// The cloud forgets a registration 30 days after its last one, so the phone registers again each time it opens.
    public func registerPush(_ repo: CloudRepo, _ device: CloudPushDevice) async throws {
        try await perform("PUT", "/v1/repos/\(repo.slug)/push/\(Self.segment(device.deviceID))", body: try JSONEncoder().encode(device))
    }

    /// Stops push notifications about the repo to the device.
    public func unregisterPush(_ repo: CloudRepo, deviceID: String) async throws {
        try await perform("DELETE", "/v1/repos/\(repo.slug)/push/\(Self.segment(deviceID))")
    }

    // MARK: Feed

    /// The repo's changes as they happen: the records written after the record seq lastEventID
    /// (from now on when it is empty), command results, and, with machineID, the commands that
    /// Mac is to run. It reconnects with backoff after a drop, a network failure or a 5xx,
    /// resuming after the last record it yielded; any other refusal, such as a 401, ends it.
    public func feed(_ repo: CloudRepo, machineID: String = "", after lastEventID: String = "") -> AsyncStream<CloudFeedEvent> {
        AsyncStream { continuation in
            let task = Task {
                await self.streamFeed(repo, machineID: machineID, after: lastEventID, into: continuation)
                continuation.finish()
            }
            continuation.onTermination = { _ in task.cancel() }
        }
    }

    private func streamFeed(_ repo: CloudRepo, machineID: String, after: String,
                            into continuation: AsyncStream<CloudFeedEvent>.Continuation) async {
        var backoff = RemoteBackoff()
        var last = after
        while !Task.isCancelled {
            do {
                try await readFeed(repo, machineID: machineID, after: last) {
                    backoff.reset()
                    continuation.yield(.connected)
                } onEvent: { event in
                    if !event.lastEventID.isEmpty { last = event.lastEventID }
                    if let decoded = Self.decode(event, repo: repo) { continuation.yield(decoded) }
                }
                continuation.yield(.dropped(nil))
            } catch {
                // Only cancellation ends the feed quietly.
                if Task.isCancelled { return }
                let failure = error as? CloudError ?? .unreachable(error.localizedDescription)
                guard failure.isRetryable else {
                    continuation.yield(.ended(failure))
                    return
                }
                continuation.yield(.dropped(failure))
            }
            do { try await wait(backoff.next()) } catch { return }
        }
    }

    /// Reads one connection of the feed until it ends.
    private func readFeed(_ repo: CloudRepo, machineID: String, after: String, onConnected: () -> Void,
                          onEvent: (ServerSentEvent) -> Void) async throws {
        var request = request("GET", "/v1/repos/\(repo.slug)/feed",
                              query: machineID.isEmpty ? [] : [URLQueryItem(name: "machine_id", value: machineID)],
                              timeout: Self.feedIdleTimeout)
        request.setValue("text/event-stream", forHTTPHeaderField: "Accept")
        if !after.isEmpty { request.setValue(after, forHTTPHeaderField: "Last-Event-ID") }
        let bytes = try await answer(to: request)
        onConnected()
        try await network { try await Self.forEachEvent(in: bytes, onEvent) }
    }

    /// The feed event event stands for: skipped when it does not decode, and nil for an event
    /// name this version of the app does not know.
    static func decode(_ event: ServerSentEvent, repo: CloudRepo) -> CloudFeedEvent? {
        let decoder = JSONDecoder()
        do {
            switch event.name {
            case "record": return .record(try decoder.decode(CloudRecord.self, from: event.data))
            case "command": return .command(try decoder.decode(CloudCommand.self, from: event.data))
            case "command_result": return .commandResult(try decoder.decode(CloudCommand.self, from: event.data))
            case "presence": return .presence(try decoder.decode(CloudPresenceAnswer.self, from: event.data).viewers.map { $0.of(repo) })
            default: return nil
            }
        } catch {
            return .skipped(.badAnswer("\(event.name) event: \(Self.reason(error))"))
        }
    }

    /// Parses an event stream into events. Bytes go to the parser in chunks, each ending at a
    /// newline (so an event is delivered as soon as its blank line arrives) or at feedChunkSize.
    static func forEachEvent<Bytes: AsyncSequence>(in bytes: Bytes, _ onEvent: (ServerSentEvent) -> Void) async throws
        where Bytes.Element == UInt8 {
        var parser = ServerSentEventParser()
        var chunk: [UInt8] = []
        chunk.reserveCapacity(feedChunkSize)
        for try await byte in bytes {
            chunk.append(byte)
            guard byte == UInt8(ascii: "\n") || chunk.count >= feedChunkSize else { continue }
            parser.feed(Data(chunk)).forEach(onEvent)
            chunk.removeAll(keepingCapacity: true)
        }
    }

    // MARK: Internals

    private func call<T: Decodable>(_ method: String, _ path: String, query: [URLQueryItem] = [],
                                    body: Data? = nil) async throws -> T {
        let bytes = try await perform(method, path, query: query, body: body)
        let data = try await network { try await Self.whole(bytes, limit: bodyLimit) }
        do {
            return try JSONDecoder().decode(T.self, from: data)
        } catch {
            throw CloudError.badAnswer(Self.reason(error))
        }
    }

    /// Sends a call and returns the body of its success unread, for a call answered with no body (204).
    @discardableResult
    private func perform(_ method: String, _ path: String, query: [URLQueryItem] = [], body: Data? = nil) async throws -> URLSession.AsyncBytes {
        var request = request(method, path, query: query, timeout: Self.callTimeout)
        if let body {
            request.httpBody = body
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        }
        return try await answer(to: request)
    }

    private static func reason(_ error: Error) -> String {
        (error as? DecodingError)?.reason ?? error.localizedDescription
    }

    /// Sends request and returns the body of a success; a failing status throws its CloudError,
    /// read from at most errorBodyLimit bytes of the body.
    private func answer(to request: URLRequest) async throws -> URLSession.AsyncBytes {
        let (bytes, response) = try await network { try await self.session.bytes(for: request) }
        let status = (response as? HTTPURLResponse)?.statusCode ?? 0
        guard (200..<300).contains(status) else {
            let body = (try? await Self.prefix(of: bytes, limit: Self.errorBodyLimit)) ?? Data()
            throw CloudError.from(status: status, body: body)
        }
        return bytes
    }

    /// Runs work, turning any failure but its own CloudErrors into CloudError.unreachable, and
    /// URLSession's cancellation into the task's.
    private func network<T>(_ work: () async throws -> T) async throws -> T {
        do {
            return try await work()
        } catch let error as CloudError {
            throw error
        } catch {
            if Task.isCancelled { throw CancellationError() }
            throw CloudError.unreachable(error.localizedDescription)
        }
    }

    /// All of bytes when they are at most limit long; a longer body is a badAnswer, read no
    /// further than the one byte that shows it is too long.
    static func whole<Bytes: AsyncSequence>(_ bytes: Bytes, limit: Int) async throws -> Data where Bytes.Element == UInt8 {
        let body = try await prefix(of: bytes, limit: limit + 1)
        guard body.count <= limit else { throw CloudError.badAnswer("The answer is over \(limit) bytes.") }
        return body
    }

    /// The first limit bytes of bytes; the rest is never read.
    static func prefix<Bytes: AsyncSequence>(of bytes: Bytes, limit: Int) async throws -> Data where Bytes.Element == UInt8 {
        var body = Data()
        for try await byte in bytes {
            body.append(byte)
            if body.count >= limit { break }
        }
        return body
    }

    private func request(_ method: String, _ path: String, query: [URLQueryItem] = [], timeout: TimeInterval) -> URLRequest {
        var parts = URLComponents(url: baseURL, resolvingAgainstBaseURL: false)!
        parts.percentEncodedPath = path
        parts.queryItems = query.isEmpty ? nil : query
        var request = URLRequest(url: parts.url!, timeoutInterval: timeout)
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization")
        return request
    }

    /// text as one percent-encoded path segment.
    static func segment(_ text: String) -> String {
        let unreserved = CharacterSet(charactersIn: "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-._~")
        return text.addingPercentEncoding(withAllowedCharacters: unreserved) ?? ""
    }
}

/// One item on a device's screen; active while its viewer types or sends in it.
public struct CloudPresenceItem: Encodable, Equatable, Sendable {
    /// work for a commission, session for an errand.
    public let kind: String
    public let id: String
    public let active: Bool

    enum CodingKeys: String, CodingKey, CaseIterable { case kind, id, active }

    public init(kind: String, id: String, active: Bool = false) {
        self.kind = kind
        self.id = id
        self.active = active
    }
}

/// A phone's push registration for a repo: its device id, its APNs token in hex, the APNs server the token belongs to,
/// and whether it asks about teammates' items too.
public struct CloudPushDevice: Encodable, Equatable, Sendable {
    public enum Environment: String, Encodable, Sendable { case sandbox, production }

    public let deviceID: String
    public let token: String
    public let environment: Environment
    public let teammates: Bool

    enum CodingKeys: String, CodingKey, CaseIterable {
        case token, environment, teammates
        case deviceID = "device_id"
    }

    public init(deviceID: String, token: String, environment: Environment, teammates: Bool) {
        self.deviceID = deviceID
        self.token = token
        self.environment = environment
        self.teammates = teammates
    }
}

/// The body of a presence PUT.
struct PresencePut: Encodable {
    let machineID: String
    let device: CloudDevice
    let items: [CloudPresenceItem]

    enum CodingKeys: String, CodingKey, CaseIterable {
        case device, items
        case machineID = "machine_id"
    }
}

/// The cloud's presence: a feed event, and the answer to a presence PUT.
struct CloudPresenceAnswer: Decodable {
    let viewers: [CloudViewer]

    enum CodingKeys: String, CodingKey, CaseIterable { case viewers }

    init(from decoder: Decoder) throws {
        viewers = try decoder.container(keyedBy: CodingKeys.self).lenient(.viewers, [])
    }
}

/// Refuses every redirect, so the token never follows one to another address; the redirect
/// comes back as a failing status instead.
private final class RedirectRefusal: NSObject, URLSessionTaskDelegate {
    func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                    newRequest request: URLRequest) async -> URLRequest? { nil }
}

extension CloudClient: SecretRedacting {
    public var redactedFields: [(String, Any)] { [("baseURL", baseURL), ("token", redacted(token))] }
}
