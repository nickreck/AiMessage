import Foundation
import Synchronization
import XCTest
@testable import AgentKit

final class RemoteDaemonClientTests: XCTestCase {
    private static let fp = String(repeating: "cd", count: 32)

    private func client(_ stubs: [RemoteStub], waits: RecordedWaits = RecordedWaits()) -> RemoteDaemonClient {
        RemoteDaemonClient(hosts: stubs.map(\.host), port: 7787, deviceToken: "device-secret", githubToken: "gh-secret",
                           fingerprint: Self.fp, configuration: RemoteStub.configuration(),
                           wait: { waits.record($0) })
    }

    private func failure(of status: Int, _ body: String, path: String = "/v1/work") async -> Error? {
        let stub = RemoteStub.make(self, ["GET \(path)": [.json(status, body)]])
        do {
            _ = try await client([stub]).get(path)
            return nil
        } catch {
            return error
        }
    }

    /// The first events of a stream, up to limit, and whether the stream ended by itself.
    private func take(_ stream: AsyncStream<Data>, _ limit: Int) async -> (events: [String], ended: Bool) {
        var events: [String] = []
        for await data in stream {
            events.append(String(decoding: data, as: UTF8.self))
            if events.count == limit { return (events, false) }
        }
        return (events, true)
    }

    // MARK: Calls

    func testACallSendsBothTokensAndTheJSONBody() async throws {
        let stub = RemoteStub.make(self, ["POST /v1/work/w1/answer": [.json(200, #"{"ok":true}"#)]])
        let data = try await client([stub]).post("/v1/work/w1/answer", ["answer": "yes"])
        XCTAssertEqual(String(decoding: data, as: UTF8.self), #"{"ok":true}"#)

        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.url?.absoluteString, "https://\(stub.host):7787/v1/work/w1/answer")
        XCTAssertEqual(request.httpMethod, "POST")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer device-secret")
        XCTAssertEqual(request.value(forHTTPHeaderField: "X-GitHub-Token"), "gh-secret")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Content-Type"), "application/json")
        let sent = try XCTUnwrap(JSONSerialization.jsonObject(with: requestBody(request)) as? [String: String])
        XCTAssertEqual(sent, ["answer": "yes"])
    }

    func testAGetSendsNoBody() async throws {
        let stub = RemoteStub.make(self, ["GET /v1/work": [.json(200, "[]")]])
        _ = try await client([stub]).get("/v1/work")
        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertNil(request.value(forHTTPHeaderField: "Content-Type"))
        XCTAssertEqual(requestBody(request), Data())
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer device-secret")
        XCTAssertEqual(request.value(forHTTPHeaderField: "X-GitHub-Token"), "gh-secret")
    }

    func testA401NamesTheRefusedPart() async {
        let device = await failure(of: 401, #"{"error":"this phone was disconnected","part":"device"}"#)
        XCTAssertEqual(device as? RemoteError, .unauthorized(part: .device))
        let github = await failure(of: 401, #"{"error":"sign in with GitHub again","part":"github"}"#)
        XCTAssertEqual(github as? RemoteError, .unauthorized(part: .github))
    }

    func testA401WithoutAKnownPartCountsAsTheDevice() async {
        for body in [#"{"error":"no"}"#, #"{"error":"no","part":"other"}"#, "not json"] {
            let error = await failure(of: 401, body)
            XCTAssertEqual(error as? RemoteError, .unauthorized(part: .device), body)
        }
    }

    func testA503MeansTheMacCannotReachGitHub() async {
        let error = await failure(of: 503, #"{"error":"cannot reach GitHub to check your sign-in"}"#)
        XCTAssertEqual(error as? RemoteError, .githubUnreachable)
    }

    func testOtherFailuresAreDaemonErrorsAsOnTheMac() async throws {
        let conflict = await failure(of: 409, #"{"error":"already running","id":"w2"}"#)
        let error = try XCTUnwrap(conflict as? DaemonError)
        XCTAssertEqual(error.status, 409)
        XCTAssertEqual(error.description, "already running")
        XCTAssertEqual(error.payload["id"] as? String, "w2")

        let forbidden = await failure(of: 403, #"{"error":"no","part":"device"}"#)
        XCTAssertEqual((forbidden as? DaemonError)?.status, 403, "only a 403 for the code is a pairing error")
    }

    func testTriesTheHostsInOrderAndStartsWithTheOneThatAnswered() async throws {
        let gone = RemoteStub.make(self, ["GET /v1/work": [.failure(.cannotConnectToHost)]])
        let up = RemoteStub.make(self, ["GET /v1/work": [.json(200, "[]")]])
        let remote = client([gone, up])
        _ = try await remote.get("/v1/work")
        XCTAssertEqual(gone.requests.count, 1)
        XCTAssertEqual(up.requests.count, 1)

        _ = try await remote.get("/v1/work")
        XCTAssertEqual(gone.requests.count, 1, "the host that failed is not tried first again")
        XCTAssertEqual(up.requests.count, 2)
    }

    func testAnHTTPFailureDoesNotMoveOnToTheNextHost() async {
        let refusing = RemoteStub.make(self, ["GET /v1/work": [.json(401, #"{"part":"github"}"#)]])
        let other = RemoteStub.make(self, ["GET /v1/work": [.json(200, "[]")]])
        do {
            _ = try await client([refusing, other]).get("/v1/work")
            XCTFail("expected a 401")
        } catch {
            XCTAssertEqual(error as? RemoteError, .unauthorized(part: .github))
        }
        XCTAssertEqual(other.requests.count, 0)
    }

    func testNoHostAnsweringIsUnreachable() async {
        let a = RemoteStub.make(self, ["GET /v1/work": [.failure(.timedOut)]])
        let b = RemoteStub.make(self, ["GET /v1/work": [.failure(.cannotFindHost)]])
        for hosts in [[a, b], []] {
            do {
                _ = try await client(hosts).get("/v1/work")
                XCTFail("expected unreachable")
            } catch {
                guard case .unreachable = error as? RemoteError else { return XCTFail("got \(error)") }
            }
        }
        XCTAssertEqual(a.requests.count, 1)
        XCTAssertEqual(b.requests.count, 1)
    }

    func testURLsBracketIPv6AndEscapeItsZone() {
        XCTAssertEqual(RemoteDaemonClient.url(host: "mac.local", port: 7787, path: "/v1/work")?.absoluteString,
                       "https://mac.local:7787/v1/work")
        XCTAssertEqual(RemoteDaemonClient.url(host: "100.64.0.1", port: 1, path: "/v1/work?x=1")?.absoluteString,
                       "https://100.64.0.1:1/v1/work?x=1")
        XCTAssertEqual(RemoteDaemonClient.url(host: "fd7a::1", port: 7787, path: "/")?.absoluteString,
                       "https://[fd7a::1]:7787/")
        XCTAssertEqual(RemoteDaemonClient.url(host: "[fd7a::1]", port: 7787, path: "/")?.absoluteString,
                       "https://[fd7a::1]:7787/")
        XCTAssertEqual(RemoteDaemonClient.url(host: "fe80::1%en0", port: 7787, path: "/")?.absoluteString,
                       "https://[fe80::1%25en0]:7787/")
    }

    // MARK: Pairing

    func testPairingSendsTheCodeAndGitHubTokenButNoDeviceToken() async throws {
        let stub = RemoteStub.make(self, ["POST /v1/remote/pair": [
            .json(200, #"{"device_id":"d1","token":"new-device-token","github_login":"octo"}"#),
        ]])
        let link = try PairingLink("guild://pair?v=1&code=CODE1&fp=\(Self.fp)&port=7787&h=\(stub.host)")
        let result = try await RemoteDaemonClient.pair(link, deviceName: "Phone", githubToken: "gh-secret",
                                                       configuration: RemoteStub.configuration())
        XCTAssertEqual(result, RemotePairResult(deviceID: "d1", token: "new-device-token", githubLogin: "octo"))

        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertNil(request.value(forHTTPHeaderField: "Authorization"))
        XCTAssertEqual(request.value(forHTTPHeaderField: "X-GitHub-Token"), "gh-secret")
        let sent = try XCTUnwrap(JSONSerialization.jsonObject(with: requestBody(request)) as? [String: String])
        XCTAssertEqual(sent, ["code": "CODE1", "device_name": "Phone"])
    }

    func testPairingFailuresMapToTheirOwnErrors() async throws {
        let cases: [(RemoteStub.Reply, RemoteError)] = [
            (.json(403, #"{"error":"that code is wrong","part":"code"}"#), .pairingCodeRejected),
            (.json(401, #"{"error":"sign in again","part":"github"}"#), .unauthorized(part: .github)),
            (.json(503, #"{"error":"cannot reach GitHub to check your sign-in"}"#), .githubUnreachable),
        ]
        for (reply, expected) in cases {
            let stub = RemoteStub.make(self, ["POST /v1/remote/pair": [reply]])
            let link = try PairingLink("guild://pair?v=1&code=C&fp=\(Self.fp)&port=7787&h=\(stub.host)")
            do {
                _ = try await RemoteDaemonClient.pair(link, deviceName: "Phone", githubToken: "gh",
                                                      configuration: RemoteStub.configuration())
                XCTFail("expected \(expected)")
            } catch {
                XCTAssertEqual(error as? RemoteError, expected)
            }
        }
    }

    // MARK: Events

    func testEventsYieldEachDataEventThenADisconnect() async throws {
        let stub = RemoteStub.make(self, ["GET /v1/events": [.http(200, [
            Data("data: {\"type\":\"hel".utf8), Data("lo\"}\n\n: ping\n\n".utf8), Data("data: {\"type\":\"work\"}\n\n".utf8),
        ])]])
        let (events, ended) = await take(client([stub]).events(), 3)
        XCTAssertEqual(events, [#"{"type":"hello"}"#, #"{"type":"work"}"#, #"{"type":"_disconnected"}"#])
        XCTAssertFalse(ended)

        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.value(forHTTPHeaderField: "Accept"), "text/event-stream")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer device-secret")
        XCTAssertEqual(request.value(forHTTPHeaderField: "X-GitHub-Token"), "gh-secret")
        XCTAssertEqual(request.timeoutInterval, RemoteDaemonClient.eventsIdleTimeout)
    }

    func testA401EndsTheEventStreamWithoutRetrying() async throws {
        for part in [RemoteAuthPart.device, .github] {
            let stub = RemoteStub.make(self, ["GET /v1/events": [.json(401, #"{"error":"no","part":"\#(part.rawValue)"}"#)]])
            let waits = RecordedWaits()
            let (events, ended) = await take(client([stub], waits: waits).events(), 5)
            XCTAssertTrue(ended, "the stream must end after a 401")
            XCTAssertEqual(events.count, 1)
            XCTAssertEqual(RemoteError(event: Data(events[0].utf8)), .unauthorized(part: part))
            XCTAssertEqual(stub.requests.count, 1)
            XCTAssertEqual(waits.all, [])
        }
    }

    func testA503OrADropIsRetriedWithBackoffThatResetsOnceConnected() async {
        let stub = RemoteStub.make(self, ["GET /v1/events": [
            .json(503, #"{"error":"cannot reach GitHub to check your sign-in"}"#),
            .failure(.networkConnectionLost),
            .http(200, [Data("data: {\"type\":\"hello\"}\n\n".utf8)]),
        ]])
        let waits = RecordedWaits()
        let (events, _) = await take(client([stub], waits: waits).events(), 5)
        XCTAssertEqual(RemoteError(event: Data(events[0].utf8)), .githubUnreachable)
        XCTAssertEqual(Array(events[1...]), [#"{"type":"_disconnected"}"#, #"{"type":"hello"}"#,
                                             #"{"type":"_disconnected"}"#, #"{"type":"hello"}"#])
        // 1s after the 503, 2s after the failed connect, then 1s again after each working connection.
        XCTAssertEqual(Array(waits.all.prefix(3)), [.seconds(1), .seconds(2), .seconds(1)])
    }

    /// Bytes that count how many of them were read.
    private final class CountedBytes: AsyncSequence, Sendable {
        typealias Element = UInt8
        let total: Int
        let read = Mutex(0)

        init(total: Int) { self.total = total }

        struct AsyncIterator: AsyncIteratorProtocol {
            let source: CountedBytes
            mutating func next() async -> UInt8? {
                source.read.withLock { read in
                    guard read < source.total else { return nil }
                    read += 1
                    return UInt8(ascii: "x")
                }
            }
        }

        func makeAsyncIterator() -> AsyncIterator { AsyncIterator(source: self) }
    }

    func testAnErrorBodyIsReadOnlyUpToTheLimit() async throws {
        let limit = RemoteDaemonClient.errorBodyLimit
        XCTAssertEqual(limit, 64 * 1024)
        let huge = CountedBytes(total: limit * 4)
        let body = try await RemoteDaemonClient.prefix(of: huge, limit: limit)
        XCTAssertEqual(body.count, limit)
        XCTAssertEqual(huge.read.withLock { $0 }, limit, "nothing past the limit is read")

        let small = CountedBytes(total: 10)
        let short = try await RemoteDaemonClient.prefix(of: small, limit: limit)
        XCTAssertEqual(short.count, 10)
    }

    func testAnOversizedErrorBodyOnTheEventStreamStillMapsByStatus() async {
        let padding = String(repeating: " ", count: RemoteDaemonClient.errorBodyLimit * 2)
        let stub = RemoteStub.make(self, ["GET /v1/events": [.json(503, #"{"error":"cannot reach GitHub"}"# + padding)]])
        let (events, _) = await take(client([stub]).events(), 1)
        XCTAssertEqual(RemoteError(event: Data(events[0].utf8)), .githubUnreachable)
    }

    func testTheEventStreamDeliversLinesLongerThanAChunkWhole() async throws {
        let long = String(repeating: "a", count: RemoteDaemonClient.eventChunkSize * 3 + 17)
        let text = "data: {\"type\":\"\(long)\"}\n\n: ping\n\ndata: {\"type\":\"b\"}\n\n"
        let bytes = AsyncStream<UInt8> { continuation in
            for byte in text.utf8 { continuation.yield(byte) }
            continuation.finish()
        }
        var events: [String] = []
        try await RemoteDaemonClient.forEachEvent(in: bytes) { events.append(String(decoding: $0, as: UTF8.self)) }
        XCTAssertEqual(events, ["{\"type\":\"\(long)\"}", #"{"type":"b"}"#])
    }

    func testRemoteErrorEventsRoundTrip() throws {
        for error in [RemoteError.unauthorized(part: .device), .unauthorized(part: .github), .githubUnreachable] {
            let event = try XCTUnwrap(error.event)
            let json = try XCTUnwrap(JSONSerialization.jsonObject(with: event) as? [String: String])
            XCTAssertEqual(json["type"], RemoteError.eventType)
            XCTAssertEqual(RemoteError(event: event), error)
        }
        XCTAssertNil(RemoteError.pairingCodeRejected.event)
        XCTAssertNil(RemoteError.unreachable("x").event)
        XCTAssertNil(RemoteError(event: Data(#"{"type":"_disconnected"}"#.utf8)))
        XCTAssertNil(RemoteError(event: Data(#"{"type":"_remote_error","error":"other"}"#.utf8)))
    }

    func testEveryRemoteErrorHasAPlainMessage() {
        let all: [RemoteError] = [.unauthorized(part: .device), .unauthorized(part: .github), .githubUnreachable,
                                  .pairingCodeRejected, .unreachable("timed out")]
        XCTAssertEqual(Set(all.map(\.localizedDescription)).count, all.count)
        XCTAssertEqual(RemoteError.unauthorized(part: .device).localizedDescription, "This phone was disconnected. Pair again.")
        XCTAssertEqual(RemoteError.unauthorized(part: .github).localizedDescription, "Sign in with GitHub again.")
        XCTAssertEqual(RemoteError.githubUnreachable.localizedDescription, "Your Mac can't reach GitHub right now.")
    }

    // MARK: Models

    func testModelsDecodeTheDaemonsSnakeCaseAndToleratesLeftOutFields() throws {
        let status = try JSONDecoder().decode(RemoteStatus.self, from: Data("""
            {"enabled":true,"port":7787,"listening":false,"listen_error":"port 7787 is in use",
             "fingerprint":"\(Self.fp)","hosts":["mac.local"],"allowed_logins":null}
            """.utf8))
        XCTAssertEqual(status, RemoteStatus(enabled: true, port: 7787, listening: false, listenError: "port 7787 is in use",
                                            fingerprint: Self.fp, hosts: ["mac.local"], allowedLogins: []))
        XCTAssertEqual(try JSONDecoder().decode(RemoteStatus.self, from: Data("{}".utf8)).hosts, [])

        let device = try JSONDecoder().decode(RemoteDevice.self, from: Data("""
            {"id":"d1","name":"Phone","github_login":"octo","created_at":"2026-12-21T10:00:00Z","last_seen_at":null}
            """.utf8))
        XCTAssertEqual(device, RemoteDevice(id: "d1", name: "Phone", githubLogin: "octo", createdAt: "2026-12-21T10:00:00Z"))

        let pairing = try JSONDecoder().decode(RemotePairingCode.self, from: Data("""
            {"code":"C","expires_at":"2026-12-21T10:05:00Z","fingerprint":"\(Self.fp)","port":7787,
             "hosts":["mac.local","192.168.1.5"],"url":"guild://pair?v=1"}
            """.utf8))
        XCTAssertEqual(pairing.hosts, ["mac.local", "192.168.1.5"])
        XCTAssertEqual(pairing.expiresAt, "2026-12-21T10:05:00Z")

        XCTAssertThrowsError(try JSONDecoder().decode(RemoteStatus.self, from: Data(#"{"port":"7787"}"#.utf8)),
                             "a value of the wrong type is still an error")
    }

    func testModelsRoundTripThroughTheirOwnEncoding() throws {
        let device = RemoteDevice(id: "d1", name: "Phone", githubLogin: "octo", createdAt: "c", lastSeenAt: "l", revokedAt: "r")
        let encoded = try JSONEncoder().encode(device)
        let keys = try XCTUnwrap(JSONSerialization.jsonObject(with: encoded) as? [String: String]).keys.sorted()
        XCTAssertEqual(keys, ["created_at", "github_login", "id", "last_seen_at", "name", "revoked_at"])
        XCTAssertEqual(try JSONDecoder().decode(RemoteDevice.self, from: encoded), device)
    }
}
