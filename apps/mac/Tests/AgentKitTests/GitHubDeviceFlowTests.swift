import Foundation
import XCTest
@testable import AgentKit

final class GitHubDeviceFlowTests: XCTestCase {
    private static let tokenPath = "POST /login/oauth/access_token"
    private static let code = GitHubDeviceCode(deviceCode: "dev-code", userCode: "ABCD-1234",
                                               verificationURI: URL(string: "https://github.com/login/device")!,
                                               expiresIn: 900, interval: 5)

    private static let now = Date(timeIntervalSince1970: 1_800_000_000)

    private func flow(_ stub: HTTPStub, _ waits: RecordedWaits) -> GitHubDeviceFlow {
        GitHubDeviceFlow(clientID: "client 1", baseURL: URL(string: "https://\(stub.host)")!,
                         session: URLSession(configuration: HTTPStub.configuration()), wait: { waits.record($0) },
                         now: { Self.now })
    }

    private func form(_ request: URLRequest) -> [String: String] {
        let text = String(decoding: requestBody(request), as: UTF8.self)
        var out: [String: String] = [:]
        for pair in text.split(separator: "&") {
            let parts = pair.split(separator: "=", maxSplits: 1).map { String($0).removingPercentEncoding ?? "" }
            out[parts[0]] = parts.count > 1 ? parts[1] : ""
        }
        return out
    }

    private func polls(_ replies: [String], code: GitHubDeviceCode = code) async -> (Result<GitHubTokens, Error>, HTTPStub, RecordedWaits) {
        let stub = HTTPStub.make(self, [Self.tokenPath: replies.map { .json(200, $0) }])
        let waits = RecordedWaits()
        do {
            return (.success(try await flow(stub, waits).tokens(for: code)), stub, waits)
        } catch {
            return (.failure(error), stub, waits)
        }
    }

    private func error<T>(_ result: Result<T, Error>) -> GitHubSignInError? {
        guard case .failure(let error) = result else { return nil }
        return error as? GitHubSignInError
    }

    func testStartAsksForACodeWithTheClientIDAndNoScope() async throws {
        let stub = HTTPStub.make(self, ["POST /login/device/code": [.json(200, """
            {"device_code":"dev-code","user_code":"ABCD-1234","verification_uri":"https://github.com/login/device",
             "expires_in":900,"interval":5}
            """)]])
        let code = try await flow(stub, RecordedWaits()).start()
        XCTAssertEqual(code, Self.code)

        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.httpMethod, "POST")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Accept"), "application/json")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Content-Type"), "application/x-www-form-urlencoded")
        XCTAssertEqual(String(decoding: requestBody(request), as: UTF8.self), "client_id=client%201")
        XCTAssertNil(form(request)["scope"])
    }

    func testStartDefaultsALeftOutIntervalToFiveSeconds() async throws {
        let stub = HTTPStub.make(self, ["POST /login/device/code": [.json(200, """
            {"device_code":"d","user_code":"u","verification_uri":"https://github.com/login/device","expires_in":900}
            """)]])
        let code = try await flow(stub, RecordedWaits()).start()
        XCTAssertEqual(code.interval, 5)
    }

    func testStartFailsWithGitHubsReason() async {
        for (reply, reason) in [
            (HTTPStub.Reply.json(200, #"{"error":"device_flow_disabled","error_description":"Device flow is off."}"#),
             "Device flow is off."),
            (.json(200, #"{"user_code":"u"}"#), "GitHub sent an unexpected answer."),
            (.json(404, #"{"error":"Not Found","error_description":"No such app."}"#), "No such app."),
            (.json(500, ""), "GitHub answered with status 500."),
        ] {
            let stub = HTTPStub.make(self, ["POST /login/device/code": [reply]])
            do {
                _ = try await flow(stub, RecordedWaits()).start()
                XCTFail("expected a failure")
            } catch {
                XCTAssertEqual(error as? GitHubSignInError, .failed(reason))
            }
        }
    }

    func testReturnsTheTokenOnceApprovedAfterPending() async throws {
        let (result, stub, waits) = await polls([
            #"{"error":"authorization_pending"}"#,
            #"{"error":"authorization_pending"}"#,
            #"{"access_token":"gho_token","token_type":"bearer","scope":""}"#,
        ])
        XCTAssertEqual(try result.get(), GitHubTokens(accessToken: "gho_token"))
        XCTAssertEqual(waits.all, [.seconds(5), .seconds(5), .seconds(5)], "it waits the interval before each poll")
        XCTAssertEqual(stub.requests.count, 3)
        XCTAssertEqual(form(stub.requests[0]), ["client_id": "client 1", "device_code": "dev-code",
                                                "grant_type": "urn:ietf:params:oauth:grant-type:device_code"])
    }

    func testSlowDownAddsFiveSecondsToTheInterval() async throws {
        let (result, _, waits) = await polls([
            #"{"error":"slow_down"}"#,
            #"{"error":"authorization_pending"}"#,
            #"{"error":"slow_down"}"#,
            #"{"access_token":"gho_token"}"#,
        ])
        XCTAssertEqual(try result.get(), GitHubTokens(accessToken: "gho_token"))
        XCTAssertEqual(waits.all, [.seconds(5), .seconds(10), .seconds(10), .seconds(15)])
    }

    func testSlowDownHonoursALongerIntervalFromGitHub() async throws {
        let (result, _, waits) = await polls([#"{"error":"slow_down","interval":20}"#, #"{"access_token":"t"}"#])
        XCTAssertEqual(try result.get().accessToken, "t")
        XCTAssertEqual(waits.all, [.seconds(5), .seconds(20)])
    }

    func testExpiredTokenEndsTheSignIn() async {
        let (result, stub, _) = await polls([#"{"error":"authorization_pending"}"#, #"{"error":"expired_token"}"#])
        XCTAssertEqual(error(result), .expired)
        XCTAssertEqual(stub.requests.count, 2)
    }

    func testStopsPollingOnceTheCodeHasExpiredEvenIfGitHubKeepsSayingPending() async {
        let short = GitHubDeviceCode(deviceCode: "d", userCode: "u", verificationURI: Self.code.verificationURI,
                                     expiresIn: 12, interval: 5)
        let (result, stub, waits) = await polls([#"{"error":"authorization_pending"}"#], code: short)
        XCTAssertEqual(error(result), .expired)
        XCTAssertEqual(stub.requests.count, 3)
        XCTAssertEqual(waits.all.count, 3)
    }

    func testAccessDeniedEndsTheSignIn() async {
        let (result, stub, _) = await polls([#"{"error":"access_denied"}"#])
        XCTAssertEqual(error(result), .denied)
        XCTAssertEqual(stub.requests.count, 1)
    }

    func testAnyOtherErrorFailsWithGitHubsDescription() async {
        let (result, _, _) = await polls([#"{"error":"incorrect_device_code","error_description":"The code is wrong."}"#])
        XCTAssertEqual(error(result), .failed("The code is wrong."))
        let (bare, _, _) = await polls([#"{"error":"unsupported_grant_type"}"#])
        XCTAssertEqual(error(bare), .failed("unsupported_grant_type"))
        let (empty, _, _) = await polls(["{}"])
        XCTAssertEqual(error(empty), .failed("GitHub sent an unexpected answer."))
    }

    func testCancellingDuringTheWaitStopsThePolling() async {
        let stub = HTTPStub.make(self, [Self.tokenPath: [.json(200, #"{"error":"authorization_pending"}"#)]])
        let flow = GitHubDeviceFlow(clientID: "c", baseURL: URL(string: "https://\(stub.host)")!,
                                    session: URLSession(configuration: HTTPStub.configuration()),
                                    wait: { try await Task.sleep(for: $0) })
        let code = Self.code
        let task = Task { [flow, code] () async throws -> GitHubTokens in try await flow.tokens(for: code) }
        task.cancel()
        do {
            _ = try await task.value
            XCTFail("expected cancellation")
        } catch {
            XCTAssertTrue(error is CancellationError, "got \(error)")
        }
    }

    func testCancellingDuringAPollRequestStopsWithCancellation() async throws {
        let stub = HTTPStub.make(self, [Self.tokenPath: [.hang]])
        let flow = flow(stub, RecordedWaits())
        let code = Self.code
        let task = Task { [flow, code] () async throws -> GitHubTokens in try await flow.tokens(for: code) }
        try await stub.waitForRequests(1)
        task.cancel()
        do {
            _ = try await task.value
            XCTFail("expected cancellation")
        } catch {
            XCTAssertTrue(error is CancellationError, "got \(error)")
        }
    }

    func testTheTokensOfAnExpiringAppCarryTheirExpiry() async throws {
        let (result, _, _) = await polls([#"""
            {"access_token":"ghu_access","expires_in":28800,"refresh_token":"ghr_refresh",
             "refresh_token_expires_in":15811200,"token_type":"bearer","scope":""}
            """#])
        XCTAssertEqual(try result.get(), GitHubTokens(accessToken: "ghu_access", refreshToken: "ghr_refresh",
                                                      expiresAt: Self.now.addingTimeInterval(28800),
                                                      refreshTokenExpiresAt: Self.now.addingTimeInterval(15_811_200)))
    }

    // MARK: Refresh

    private func refreshing(_ reply: HTTPStub.Reply) async -> (Result<GitHubTokens, Error>, HTTPStub) {
        let stub = HTTPStub.make(self, [Self.tokenPath: [reply]])
        do {
            return (.success(try await flow(stub, RecordedWaits()).refresh("ghr_old")), stub)
        } catch {
            return (.failure(error), stub)
        }
    }

    func testRefreshTradesTheRefreshTokenWithoutAClientSecret() async throws {
        let (result, stub) = await refreshing(.json(200, """
            {"access_token":"ghu_new","expires_in":28800,"refresh_token":"ghr_new","refresh_token_expires_in":15811200}
            """))
        XCTAssertEqual(try result.get(), GitHubTokens(accessToken: "ghu_new", refreshToken: "ghr_new",
                                                      expiresAt: Self.now.addingTimeInterval(28800),
                                                      refreshTokenExpiresAt: Self.now.addingTimeInterval(15_811_200)))
        let request = try XCTUnwrap(stub.requests.first)
        XCTAssertEqual(request.httpMethod, "POST")
        XCTAssertEqual(request.value(forHTTPHeaderField: "Accept"), "application/json")
        XCTAssertNil(request.value(forHTTPHeaderField: "Authorization"))
        XCTAssertEqual(form(request), ["client_id": "client 1", "grant_type": "refresh_token", "refresh_token": "ghr_old"],
                       "no client_secret, and nothing else")
    }

    func testARefusedRefreshTokenMeansSigningInAgain() async {
        let (result, _) = await refreshing(.json(200, #"{"error":"bad_refresh_token","error_description":"The refresh token passed is incorrect or expired."}"#))
        XCTAssertEqual(error(result), .refreshRejected)
    }

    func testOtherRefreshFailuresCarryGitHubsReason() async {
        let (other, _) = await refreshing(.json(200, #"{"error":"unsupported_grant_type","error_description":"No."}"#))
        XCTAssertEqual(error(other), .failed("No."))
        let (status, _) = await refreshing(.json(502, ""))
        XCTAssertEqual(error(status), .failed("GitHub answered with status 502."))
    }

    func testCancellingARefreshStopsWithCancellation() async throws {
        let stub = HTTPStub.make(self, [Self.tokenPath: [.hang]])
        let flow = flow(stub, RecordedWaits())
        let task = Task { [flow] () async throws -> GitHubTokens in try await flow.refresh("ghr_old") }
        try await stub.waitForRequests(1)
        task.cancel()
        do {
            _ = try await task.value
            XCTFail("expected cancellation")
        } catch {
            XCTAssertTrue(error is CancellationError, "got \(error)")
        }
    }

    func testTokensAreDueForARefreshFiveMinutesBeforeTheyExpire() {
        let tokens = GitHubTokens(accessToken: "a", refreshToken: "r", expiresAt: Self.now)
        XCTAssertFalse(tokens.needsRefresh(at: Self.now.addingTimeInterval(-GitHubTokens.refreshMargin - 1)))
        XCTAssertTrue(tokens.needsRefresh(at: Self.now.addingTimeInterval(-GitHubTokens.refreshMargin)))
        XCTAssertTrue(tokens.needsRefresh(at: Self.now.addingTimeInterval(60)))
        XCTAssertFalse(GitHubTokens(accessToken: "a").needsRefresh(at: .distantFuture), "a token that never expires")
    }

    func testTokensRoundTripThroughTheirOwnEncoding() throws {
        let tokens = GitHubTokens(accessToken: "a", refreshToken: "r", expiresAt: Self.now,
                                  refreshTokenExpiresAt: Self.now.addingTimeInterval(1))
        XCTAssertEqual(try JSONDecoder().decode(GitHubTokens.self, from: JSONEncoder().encode(tokens)), tokens)
    }

    func testFormEncodingEscapesEverythingButUnreservedCharacters() {
        XCTAssertEqual(GitHubDeviceFlow.formEncoded([("a b", "x+y&z=1"), ("k", "-._~ok")]),
                       "a%20b=x%2By%26z%3D1&k=-._~ok")
    }
}
