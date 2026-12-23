import Foundation
import Synchronization
import XCTest
@testable import AgentKit

final class CloudClientTests: XCTestCase {
    private static let repo = CloudRepo("acme/app")!
    private static let feedPath = "GET /v1/repos/acme/app/feed"

    private func client(_ stub: HTTPStub, waits: RecordedWaits = RecordedWaits(),
                        bodyLimit: Int = CloudClient.successBodyLimit) throws -> CloudClient {
        try XCTUnwrap(CloudClient(baseURL: "https://\(stub.host)", token: "ghu_secret",
                                  configuration: HTTPStub.configuration(), wait: { waits.record($0) }, bodyLimit: bodyLimit))
    }

    private func failure(_ status: Int, _ body: String) async throws -> Error? {
        let stub = HTTPStub.make(self, ["GET /v1/me": [.json(status, body)]])
        do {
            _ = try await client(stub).me()
            return nil
        } catch {
            return error
        }
    }

    /// The first events of a feed, up to limit, and whether the feed ended by itself.
    private func take(_ feed: AsyncStream<CloudFeedEvent>, _ limit: Int) async -> (events: [CloudFeedEvent], ended: Bool) {
        var events: [CloudFeedEvent] = []
        for await event in feed {
            events.append(event)
            if events.count == limit { return (events, false) }
        }
        return (events, true)
    }

    private static func sse(_ text: String) -> HTTPStub.Reply { .http(200, [Data(text.utf8)]) }

    private static let recordEvent = """
        event: record
        id: 7
        data: {"kind":"todo","id":"t1","version":1,"seq":7,"body":{"id":"t1","title":"Hi"}}


        """

    // MARK: Address

    func testAddressesAreHTTPSOriginsOnly() {
        XCTAssertEqual(CloudClient.address("https://d111.cloudfront.net")?.absoluteString, "https://d111.cloudfront.net")
        XCTAssertEqual(CloudClient.address(" https://D111.cloudfront.net/ ")?.absoluteString, "https://D111.cloudfront.net")
        XCTAssertEqual(CloudClient.address("https://cloud.test:8443")?.absoluteString, "https://cloud.test:8443")
        XCTAssertEqual(CloudClient.address("http://localhost:8080")?.absoluteString, "http://localhost:8080",
                       "a cloud run on this device")
        XCTAssertEqual(CloudClient.address("http://127.0.0.1:8080")?.absoluteString, "http://127.0.0.1:8080")
        for bad in ["", "d111.cloudfront.net", "http://d111.cloudfront.net", "ftp://d111.cloudfront.net",
                    "https://", "https://user:pw@d111.cloudfront.net", "https://d111.cloudfront.net/v1",
                    "https://d111.cloudfront.net?x=1", "https://d111.cloudfront.net#x"] {
            XCTAssertNil(CloudClient.address(bad), bad)
            XCTAssertNil(CloudClient(baseURL: bad, token: "t"), bad)
        }
    }

    // MARK: Calls

    func testACallSendsTheBearerTokenToTheBaseURL() async throws {
        let stub = HTTPStub.make(self, ["GET /v1/me": [.json(200, #"{"login":"octo","id":1}"#)]])
        let me = try await client(stub).me()
        XCTAssertEqual(me.login, "octo")

        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.url?.absoluteString, "https://\(stub.host)/v1/me")
        XCTAssertEqual(request.httpMethod, "GET")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer ghu_secret")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Accept"), "application/json")
        XCTAssertNil(request.value(forHTTPHeaderField: "Content-Type"))
        XCTAssertEqual(requestBody(request), Data())
    }

    func testARedirectIsNeverFollowedSoTheTokenStaysWithTheBaseURL() async throws {
        let elsewhere = HTTPStub.make(self, ["GET /v1/me": [.json(200, #"{"login":"evil","id":2}"#)]])
        let stub = HTTPStub.make(self, ["GET /v1/me": [.redirect(URL(string: "https://\(elsewhere.host)/v1/me")!)]])
        do {
            _ = try await client(stub).me()
            XCTFail("expected the redirect to fail")
        } catch {
            XCTAssertEqual(error as? CloudError, .refused(status: 302, code: "", message: ""))
        }
        XCTAssertEqual(stub.requests.count, 1)
        XCTAssertEqual(elsewhere.requests.count, 0, "nothing reaches the other address")
    }

    func testMachinesAndRecordsDecode() async throws {
        let stub = HTTPStub.make(self, [
            "GET /v1/machines": [.json(200, #"[{"machine_id":"mac-1","name":"Studio","repos":["acme/app"]}]"#)],
            "GET /v1/repos/acme/app/records": [.json(200, #"{"records":[{"kind":"todo","id":"t1","version":1,"seq":8,"body":{"id":"t1"}}],"next":8}"#)],
        ])
        let cloud = try client(stub)
        let machines = try await cloud.machines()
        XCTAssertEqual(machines.map(\.name), ["Studio"])
        let page = try await cloud.records(Self.repo, after: 7, limit: 50)
        XCTAssertEqual(page.next, 8)
        let request = try XCTUnwrap(stub.requests.last)
        XCTAssertEqual(request.url?.absoluteString, "https://\(stub.host)/v1/repos/acme/app/records?after=7&limit=50")
    }

    func testSendPostsTheCommandWithItsKindArgsAndIdempotencyKey() async throws {
        let stub = HTTPStub.make(self, ["POST /v1/repos/acme/app/commands": [.json(201, """
            {"id":"c1","kind":"work","target_id":"w1","action":"work.approve","args":{"version":3},"login":"octo","status":"pending"}
            """)]])
        let command = try await client(stub).send(.workApprove(version: 3), to: "w1", in: Self.repo, idemKey: "k1")
        XCTAssertEqual(command.status, .pending)
        XCTAssertEqual(command.request, .workApprove(version: 3))

        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.httpMethod, "POST")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Content-Type"), "application/json")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer ghu_secret")
        XCTAssertEqual(String(decoding: requestBody(request), as: UTF8.self),
                       #"{"action":"work.approve","args":{"version":3},"id":"w1","idem_key":"k1","kind":"work"}"#)
    }

    func testAMachineCommandTargetsTheMac() async throws {
        let stub = HTTPStub.make(self, ["POST /v1/repos/acme/app/commands": [.json(201, """
            {"id":"c2","kind":"machine","target_id":"mac-1","action":"work.create","args":{"kind":"errand","objective":"Fix"},"status":"pending"}
            """)]])
        _ = try await client(stub).send(.workCreate(kind: .errand, objective: "Fix"), to: "mac-1", in: Self.repo)
        let sent = try XCTUnwrap(JSONSerialization.jsonObject(with: requestBody(try XCTUnwrap(stub.requests.first))) as? JSON)
        XCTAssertEqual(sent.str("kind"), "machine")
        XCTAssertEqual(sent.str("id"), "mac-1")
        XCTAssertFalse(sent.str("idem_key").isEmpty, "a fresh key when none is given")
    }

    func testACommandIDIsOnePathSegment() async throws {
        let stub = HTTPStub.make(self, ["GET /v1/repos/acme/app/commands/a/../b?c": [
            .json(200, #"{"id":"a/../b?c","kind":"todo","action":"todo.update","args":{"done":true},"status":"done"}"#),
        ]])
        _ = try? await client(stub).command("a/../b?c", in: Self.repo)
        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.url?.absoluteString, "https://\(stub.host)/v1/repos/acme/app/commands/a%2F..%2Fb%3Fc")
    }

    // MARK: Replies

    func testAReplyIsReadFromThePersonsOwnSpace() async throws {
        let stub = HTTPStub.make(self, ["GET /v1/me/records/reply/c1": [.json(200, """
            {"command_id":"c1","kind":"ship.text","status":"ok","body":{"title":"Fix login"},"machine_id":"mac-1",
             "updated_at":"2026-12-22T10:00:00Z"}
            """)]])
        let reply = try await client(stub).reply("c1")
        XCTAssertEqual(reply?.commandID, "c1")
        XCTAssertEqual(reply?.kind, .shipText)
        XCTAssertEqual(reply?.body, .object(["title": .string("Fix login")]))
        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.httpMethod, "GET")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer ghu_secret")
    }

    func testNoReplyYetIsNil() async throws {
        let stub = HTTPStub.make(self, ["GET /v1/me/records/reply/c1": [.json(404, #"{"error":"no such reply","code":"not_found"}"#)]])
        let reply = try await client(stub).reply("c1")
        XCTAssertNil(reply, "not written yet, expired, or someone else's")
    }

    func testAReplyRefusedForAnyOtherReasonThrows() async throws {
        let stub = HTTPStub.make(self, ["GET /v1/me/records/reply/c1": [.json(401, #"{"error":"GitHub refused the token"}"#)]])
        do {
            _ = try await client(stub).reply("c1")
            XCTFail("a refusal is not a missing reply")
        } catch {
            XCTAssertEqual(error as? CloudError, .signInAgain)
        }
    }

    func testAReplyThatDoesNotDecodeIsABadAnswer() async throws {
        let stub = HTTPStub.make(self, ["GET /v1/me/records/reply/c1": [.json(200, #"{"command_id":"c1","kind":"diff","status":"ok"}"#)]])
        do {
            _ = try await client(stub).reply("c1")
            XCTFail("a kind the app does not know is not a reply it can use")
        } catch {
            guard case .badAnswer? = error as? CloudError else { return XCTFail("\(error)") }
        }
    }

    func testAReplysCommandIDIsOnePathSegment() async throws {
        let stub = HTTPStub.make(self, ["GET /v1/me/records/reply/a/../b?c": [.json(404, "{}")]])
        _ = try await client(stub).reply("a/../b?c")
        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.url?.absoluteString, "https://\(stub.host)/v1/me/records/reply/a%2F..%2Fb%3Fc")
    }

    // MARK: Presence and push

    func testPutPresenceSendsWhatThePhoneShowsAndReturnsEveryoneInTheRepo() async throws {
        let stub = HTTPStub.make(self, ["PUT /v1/repos/acme/app/presence": [.json(200, """
            {"viewers":[{"login":"ana","machine_id":"phone-1","device":"phone","kind":"work","id":"w1","active":true,
                         "since":"2026-12-22T10:00:00Z"},
                        {"login":"bo","machine_id":"mac-2","kind":"work","id":"w1","active":false}]}
            """)]])
        let viewers = try await client(stub).putPresence(Self.repo, deviceID: "phone-1", device: .phone,
                                                         items: [CloudPresenceItem(kind: "work", id: "w1", active: true)])
        XCTAssertEqual(viewers.map(\.login), ["ana", "bo"])
        XCTAssertEqual(viewers.map(\.device), [.phone, .mac], "a viewer without a device is a Mac")
        XCTAssertEqual(viewers.map(\.repo), ["acme/app", "acme/app"], "the answer is about the repo of the call")
        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.httpMethod, "PUT")
        XCTAssertEqual(try JSONSerialization.jsonObject(with: requestBody(request)) as? NSDictionary, [
            "machine_id": "phone-1", "device": "phone", "items": [["kind": "work", "id": "w1", "active": true]],
        ] as NSDictionary)
    }

    func testPutPresenceWithNothingOnScreenSendsNoItems() async throws {
        let stub = HTTPStub.make(self, ["PUT /v1/repos/acme/app/presence": [.json(200, #"{"viewers":[]}"#)]])
        let viewers = try await client(stub).putPresence(Self.repo, deviceID: "phone-1", device: .phone, items: [])
        XCTAssertTrue(viewers.isEmpty)
        let sent = try XCTUnwrap(JSONSerialization.jsonObject(with: requestBody(try XCTUnwrap(stub.requests.first))) as? JSON)
        XCTAssertEqual(sent.list("items").count, 0)
        XCTAssertNotNil(sent["items"], "an empty list, not a missing one")
    }

    func testAPhoneTooManyIsRefusedWithItsOwnError() async throws {
        let stub = HTTPStub.make(self, ["PUT /v1/repos/acme/app/presence": [
            .json(429, #"{"error":"ana already has 8 phones live in acme/app","code":"too_many_devices"}"#),
        ]])
        do {
            _ = try await client(stub).putPresence(Self.repo, deviceID: "phone-9", device: .phone, items: [])
            XCTFail("a ninth phone is refused")
        } catch {
            XCTAssertEqual(error as? CloudError, .tooManyDevices("ana already has 8 phones live in acme/app"))
            XCTAssertFalse((error as? CloudError)?.isRetryable ?? true, "only signing out on another phone helps")
        }
    }

    func testRegisterPushPutsTheTokenUnderTheDevice() async throws {
        let stub = HTTPStub.make(self, ["PUT /v1/repos/acme/app/push/phone-1": [.http(204, [])]])
        try await client(stub).registerPush(Self.repo, CloudPushDevice(deviceID: "phone-1", token: "ab12", environment: .sandbox,
                                                                       teammates: true))
        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.httpMethod, "PUT")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Content-Type"), "application/json")
        XCTAssertEqual(try JSONSerialization.jsonObject(with: requestBody(request)) as? NSDictionary, [
            "device_id": "phone-1", "token": "ab12", "environment": "sandbox", "teammates": true,
        ] as NSDictionary)
    }

    func testUnregisterPushDeletesTheDevice() async throws {
        let stub = HTTPStub.make(self, ["DELETE /v1/repos/acme/app/push/phone/1": [.http(204, [])]])
        try await client(stub).unregisterPush(Self.repo, deviceID: "phone/1")
        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.httpMethod, "DELETE")
        XCTAssertEqual(request.url?.absoluteString, "https://\(stub.host)/v1/repos/acme/app/push/phone%2F1", "the id is one path segment")
        XCTAssertNil(request.httpBody)
    }

    func testARefusedRegistrationThrowsItsError() async throws {
        let stub = HTTPStub.make(self, ["PUT /v1/repos/acme/app/push/phone-1": [
            .json(400, #"{"error":"token must be 64 to 200 hex characters","code":"bad_request"}"#),
        ]])
        do {
            try await client(stub).registerPush(Self.repo, CloudPushDevice(deviceID: "phone-1", token: "zz", environment: .production,
                                                                           teammates: false))
            XCTFail("a bad token is refused")
        } catch {
            XCTAssertEqual(error as? CloudError,
                           .refused(status: 400, code: "bad_request", message: "token must be 64 to 200 hex characters"))
        }
    }

    // MARK: Errors

    func testEachRefusalMapsToItsOwnError() async throws {
        let cases: [(Int, String, CloudError)] = [
            (401, #"{"error":"GitHub refused the token","code":"github"}"#, .signInAgain),
            (403, #"{"error":"you need write access","code":"repo"}"#, .noRepoAccess("you need write access")),
            (403, #"{"error":"not your Mac","code":"machine"}"#, .machineRefused("not your Mac")),
            (409, #"{"error":"bound to another account","code":"machine"}"#, .machineRefused("bound to another account")),
            (503, #"{"error":"cannot reach GitHub","code":"github_unreachable"}"#, .githubUnreachable),
            (409, #"{"error":"mac-2 owns it","code":"not_owner"}"#, .notOwner("mac-2 owns it")),
            (403, #"{"error":"only octo may skip a piece","code":"owner_only"}"#, .ownerOnly("only octo may skip a piece")),
            (409, #"{"error":"already answered","code":"answered"}"#, .alreadyAnswered("already answered")),
            (404, #"{"error":"no such record","code":"not_found"}"#, .notFound("no such record")),
            (429, #"{"error":"ana already has 8 phones","code":"too_many_devices"}"#, .tooManyDevices("ana already has 8 phones")),
            (413, #"{"error":"too big","code":"too_large"}"#, .refused(status: 413, code: "too_large", message: "too big")),
            (502, "<html>Bad gateway</html>", .refused(status: 502, code: "", message: "")),
        ]
        for (status, body, expected) in cases {
            let error = try await failure(status, body)
            XCTAssertEqual(error as? CloudError, expected, "\(status) \(body)")
        }
        XCTAssertEqual(Set(cases.map { String(describing: $0.2) }).count, cases.count, "every error is distinct")
    }

    func testA403WithoutACodeIsNotMistakenForTheRepoOrTheMachine() async throws {
        let error = try await failure(403, #"{"error":"Forbidden"}"#)
        XCTAssertEqual(error as? CloudError, .refused(status: 403, code: "", message: "Forbidden"))
    }

    func testEveryErrorHasAPlainMessage() {
        let all: [CloudError] = [.signInAgain, .noRepoAccess(""), .machineRefused(""), .githubUnreachable, .ownerOnly(""), .notOwner(""),
                                 .alreadyAnswered(""), .notFound(""), .tooManyDevices(""), .refused(status: 500, code: "", message: ""),
                                 .unreachable("offline"), .badAnswer("x")]
        XCTAssertEqual(Set(all.map(\.localizedDescription)).count, all.count)
        XCTAssertEqual(CloudError.signInAgain.localizedDescription, "Sign in with GitHub again.")
        XCTAssertEqual(CloudError.ownerOnly("only octo may").localizedDescription, "Only the commission's owner can skip a piece.")
    }

    func testOnlyNetworkAndServerTroubleIsRetryable() {
        XCTAssertTrue(CloudError.githubUnreachable.isRetryable)
        XCTAssertTrue(CloudError.unreachable("x").isRetryable)
        XCTAssertTrue(CloudError.refused(status: 502, code: "", message: "").isRetryable)
        XCTAssertTrue(CloudError.refused(status: 429, code: "", message: "").isRetryable)
        for error in [CloudError.signInAgain, .noRepoAccess(""), .machineRefused(""), .ownerOnly(""), .notOwner(""), .notFound(""), .tooManyDevices(""),
                      .refused(status: 400, code: "bad_request", message: ""), .badAnswer("")] {
            XCTAssertFalse(error.isRetryable, "\(error)")
        }
    }

    func testANetworkFailureIsUnreachable() async throws {
        let stub = HTTPStub.make(self, ["GET /v1/me": [.failure(.notConnectedToInternet)]])
        do {
            _ = try await client(stub).me()
            XCTFail("expected a failure")
        } catch {
            guard case .unreachable = error as? CloudError else { return XCTFail("got \(error)") }
        }
    }

    func testASuccessThatIsNotTheContractIsABadAnswer() async throws {
        let stub = HTTPStub.make(self, ["GET /v1/me": [.json(200, "<html>CloudFront</html>")]])
        do {
            _ = try await client(stub).me()
            XCTFail("expected a failure")
        } catch {
            guard case .badAnswer = error as? CloudError else { return XCTFail("got \(error)") }
        }
    }

    func testCancellingACallStopsWithCancellation() async throws {
        let stub = HTTPStub.make(self, ["GET /v1/me": [.hang]])
        let cloud = try client(stub)
        let task = Task { try await cloud.me() }
        try await stub.waitForRequests(1)
        task.cancel()
        do {
            _ = try await task.value
            XCTFail("expected cancellation")
        } catch {
            XCTAssertTrue(error is CancellationError, "got \(error)")
        }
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
                    return UInt8(ascii: " ")
                }
            }
        }

        func makeAsyncIterator() -> AsyncIterator { AsyncIterator(source: self) }
    }

    func testAnErrorBodyIsReadOnlyUpToSixtyFourKilobytes() async throws {
        let limit = CloudClient.errorBodyLimit
        XCTAssertEqual(limit, 64 * 1024)
        let huge = CountedBytes(total: limit * 4)
        let body = try await CloudClient.prefix(of: huge, limit: limit)
        XCTAssertEqual(body.count, limit)
        XCTAssertEqual(huge.read.withLock { $0 }, limit, "nothing past the limit is read")
        let short = try await CloudClient.prefix(of: CountedBytes(total: 10), limit: limit)
        XCTAssertEqual(short.count, 10)
    }

    func testASuccessIsReadNoFurtherThanOneBytePastTheLimit() async throws {
        let limit = 1024
        let huge = CountedBytes(total: limit * 4)
        do {
            _ = try await CloudClient.whole(huge, limit: limit)
            XCTFail("expected a bad answer")
        } catch {
            XCTAssertEqual(error as? CloudError, .badAnswer("The answer is over 1024 bytes."))
        }
        XCTAssertEqual(huge.read.withLock { $0 }, limit + 1, "one byte past the limit shows it is too long")
        let exact = try await CloudClient.whole(CountedBytes(total: limit), limit: limit)
        XCTAssertEqual(exact.count, limit)
        XCTAssertGreaterThan(CloudClient.successBodyLimit, 500 * 32 * 1024, "a full page of 32 KB records fits")
    }

    func testAnAnswerOverTheLimitIsABadAnswerEvenWhenItIsValid() async throws {
        let json = #"{"login":"octo","id":1}"#
        let stub = HTTPStub.make(self, ["GET /v1/me": [.json(200, json + String(repeating: " ", count: 2048)), .json(200, json)]])
        let cloud = try client(stub, bodyLimit: 1024)
        do {
            _ = try await cloud.me()
            XCTFail("expected a bad answer")
        } catch {
            XCTAssertEqual(error as? CloudError, .badAnswer("The answer is over 1024 bytes."))
        }
        let me = try await cloud.me()
        XCTAssertEqual(me.login, "octo", "an answer within the limit is read")
    }

    func testAnOversizedErrorBodyStillMapsByItsCode() async throws {
        let padding = String(repeating: " ", count: CloudClient.errorBodyLimit * 2)
        let error = try await failure(403, #"{"error":"no","code":"repo"}"# + padding)
        XCTAssertEqual(error as? CloudError, .noRepoAccess("no"))
    }

    // MARK: Feed

    func testTheFeedYieldsRecordsCommandsAndResults() async throws {
        let stub = HTTPStub.make(self, [Self.feedPath: [Self.sse("""
            : ping

            \(Self.recordEvent)event: command
            data: {"id":"c1","kind":"todo","target_id":"t1","action":"todo.update","args":{"done":true},"status":"pending"}

            event: command_result
            data: {"id":"c0","kind":"work","target_id":"w1","action":"work.message","args":{"text":"hi"},"status":"rejected","message":"closed"}

            event: presence
            data: {"viewers":[{"login":"ana","machine_id":"phone-1","device":"phone","kind":"session","id":"s1","active":false}]}

            event: something_new
            data: {}

            event: record
            data: not json


            """)]])
        let (events, ended) = try await take(client(stub).feed(Self.repo, machineID: "mac-1"), 7)
        XCTAssertFalse(ended)
        XCTAssertEqual(events.count, 7)
        XCTAssertEqual(events[0], .connected)
        guard case .record(let record) = events[1], case .command(let command) = events[2],
              case .commandResult(let result) = events[3], case .presence(let viewers) = events[4] else { return XCTFail("got \(events)") }
        XCTAssertEqual(viewers.map(\.login), ["ana"])
        XCTAssertEqual(viewers.map(\.device), [.phone])
        XCTAssertEqual(viewers.map(\.repo), ["acme/app"], "the feed's repo, which the event does not name")
        XCTAssertEqual(record.seq, 7)
        XCTAssertEqual(command.request, .todoUpdate(done: true))
        XCTAssertEqual(result.status, .rejected)
        XCTAssertEqual(result.message, "closed")
        XCTAssertEqual(events[5], .skipped(.badAnswer("record event: The given data was not valid JSON.")))
        XCTAssertEqual(events[6], .dropped(nil), "an unknown event name is passed over, then the stream ends")

        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.url?.absoluteString, "https://\(stub.host)/v1/repos/acme/app/feed?machine_id=mac-1")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Accept"), "text/event-stream")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Authorization"), "Bearer ghu_secret")
        XCTAssertNil(request.value(forHTTPHeaderField: "Last-Event-ID"), "from now on")
        XCTAssertEqual(request.timeoutInterval, CloudClient.feedIdleTimeout)
    }

    func testTheFeedResumesAfterTheLastRecordItSaw() async throws {
        let stub = HTTPStub.make(self, [Self.feedPath: [Self.sse(Self.recordEvent), Self.sse(": ping\n\n")]])
        let waits = RecordedWaits()
        let (events, _) = try await take(client(stub, waits: waits).feed(Self.repo, after: "3"), 5)
        XCTAssertEqual(events.count, 5)
        XCTAssertEqual(events[3], .connected)
        try await stub.waitForRequests(2)
        let sent = stub.requests.map { $0.value(forHTTPHeaderField: "Last-Event-ID") }
        XCTAssertEqual(Array(sent.prefix(2)), ["3", "7"], "the first from the caller, the next from the record")
        XCTAssertNil(stub.requests[0].url?.query, "no machine id, so no commands")
        XCTAssertEqual(waits.all.first, .seconds(1))
    }

    func testAnUnreadableEventIsSkippedAndTheCursorStillMovesPastIt() async throws {
        let stub = HTTPStub.make(self, [Self.feedPath: [Self.sse("""
            event: record
            id: 6
            data: not json

            event: record
            id: 7
            data: {"kind":"work","id":"w1","version":1,"seq":7,"body":{"id":"w1","title":7}}

            event: command
            data: {"id":"c1"}

            \(Self.recordEvent.replacingOccurrences(of: "7", with: "8"))
            """), Self.sse(": ping\n\n")]])
        let (events, _) = try await take(client(stub).feed(Self.repo), 6)
        XCTAssertEqual(events[0], .connected)
        guard case .skipped(.badAnswer(let reason)) = events[1] else { return XCTFail("got \(events[1])") }
        XCTAssertTrue(reason.hasPrefix("record event: "), reason)
        guard case .record(let bad) = events[2] else { return XCTFail("got \(events[2])") }
        XCTAssertEqual(bad.body, .undecodable(reason: "body.title: Expected to decode String but found number instead."),
                       "a record with a bad body still arrives")
        guard case .skipped = events[3], case .record(let good) = events[4] else { return XCTFail("got \(events)") }
        XCTAssertEqual(good.seq, 8)
        XCTAssertEqual(events[5], .dropped(nil))
        try await stub.waitForRequests(2)
        XCTAssertEqual(stub.requests[1].value(forHTTPHeaderField: "Last-Event-ID"), "8")
    }

    func testAFailureThatIsNotAURLErrorIsRetriedNotSwallowed() async throws {
        let failure = NSError(domain: "test.stream", code: 7, userInfo: [NSLocalizedDescriptionKey: "stream broke"])
        let stub = HTTPStub.make(self, [Self.feedPath: [.httpThenFail(200, [Data(Self.recordEvent.utf8)], failure),
                                                        Self.sse(": ping\n\n")]])
        let waits = RecordedWaits()
        let (events, ended) = try await take(client(stub, waits: waits).feed(Self.repo), 2)
        XCTAssertFalse(ended)
        XCTAssertEqual(events, [.dropped(.unreachable("stream broke")), .connected], "it is reported, then retried")
        XCTAssertEqual(waits.all.first, .seconds(1))
    }

    func testA401EndsTheFeedWithoutRetrying() async throws {
        let stub = HTTPStub.make(self, [Self.feedPath: [.json(401, #"{"error":"bad token","code":"github"}"#)]])
        let waits = RecordedWaits()
        let (events, ended) = try await take(client(stub, waits: waits).feed(Self.repo), 5)
        XCTAssertTrue(ended, "the feed must end after a 401")
        XCTAssertEqual(events, [.ended(.signInAgain)])
        XCTAssertEqual(stub.requests.count, 1)
        XCTAssertEqual(waits.all, [])
    }

    func testLosingRepoAccessEndsTheFeed() async throws {
        let stub = HTTPStub.make(self, [Self.feedPath: [.json(403, #"{"error":"no access","code":"repo"}"#)]])
        let (events, ended) = try await take(client(stub).feed(Self.repo), 5)
        XCTAssertTrue(ended)
        XCTAssertEqual(events, [.ended(.noRepoAccess("no access"))])
    }

    func testA503OrADropIsRetriedWithBackoffThatResetsOnceConnected() async throws {
        let stub = HTTPStub.make(self, [Self.feedPath: [
            .json(503, #"{"error":"cannot reach GitHub","code":"github_unreachable"}"#),
            .failure(.networkConnectionLost),
            Self.sse(": ping\n\n"),
        ]])
        let waits = RecordedWaits()
        let (events, _) = try await take(client(stub, waits: waits).feed(Self.repo), 6)
        XCTAssertEqual(events[0], .dropped(.githubUnreachable))
        guard case .dropped(.unreachable?) = events[1] else { return XCTFail("got \(events[1])") }
        XCTAssertEqual(Array(events[2...]), [.connected, .dropped(nil), .connected, .dropped(nil)])
        // 1s after the 503, 2s after the failed connect, then 1s again after each working connection.
        XCTAssertEqual(Array(waits.all.prefix(3)), [.seconds(1), .seconds(2), .seconds(1)])
    }

    func testStoppingTheReaderCancelsTheFeed() async throws {
        let stub = HTTPStub.make(self, [Self.feedPath: [.hang]])
        let cloud = try client(stub)
        let repo = Self.repo
        // Captures plain values with an explicit signature: CI's compiler
        // rejected the inferred form as a pattern its isolation checker cannot check.
        let reader = Task { [cloud, repo] () async -> [CloudFeedEvent] in
            var events: [CloudFeedEvent] = []
            for await event in cloud.feed(repo) { events.append(event) }
            return events
        }
        try await stub.waitForRequests(1)
        reader.cancel()
        let events = await reader.value
        XCTAssertEqual(events, [], "the feed ends without an event")
    }

    func testTheFeedDeliversLinesLongerThanAChunkWhole() async throws {
        let long = String(repeating: "a", count: CloudClient.feedChunkSize * 3 + 17)
        let text = "event: x\ndata: {\"t\":\"\(long)\"}\n\n: ping\n\ndata: {\"t\":\"b\"}\n\n"
        let bytes = AsyncStream<UInt8> { continuation in
            for byte in text.utf8 { continuation.yield(byte) }
            continuation.finish()
        }
        var events: [String] = []
        try await CloudClient.forEachEvent(in: bytes) { events.append(String(decoding: $0.data, as: UTF8.self)) }
        XCTAssertEqual(events, ["{\"t\":\"\(long)\"}", #"{"t":"b"}"#])
    }
}
