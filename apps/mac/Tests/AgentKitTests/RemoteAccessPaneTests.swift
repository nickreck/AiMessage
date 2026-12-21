import CoreImage
import Foundation
import XCTest
@testable import AgentKit

/// A value behind a lock; Mutex cannot hold the untyped JSON the fake keeps.
private final class Guarded<Value>: @unchecked Sendable {
    private let lock = NSLock()
    private var value: Value
    init(_ value: Value) { self.value = value }
    func withLock<R>(_ body: (inout Value) throws -> R) rethrows -> R {
        lock.lock()
        defer { lock.unlock() }
        return try body(&value)
    }
}

/// A stand-in for the daemon's /v1/remote routes: the same answers, kept in memory, with no socket.
private final class FakeRemoteDaemon: DaemonTransport, @unchecked Sendable {
    private struct State {
        var enabled = false
        var port = 7787
        var logins: [String] = []
        var ghLogin: String? = "owner"
        var devices: [[String: Any]] = []
        var codes = 0
        var expiresIn: TimeInterval = 300
        var calls: [String] = []
        var bodies: [String: [String: Any]] = [:]
        var continuation: AsyncStream<Data>.Continuation?
        var streams = 0
    }

    private let state = Guarded(State())

    /// The "METHOD /path" of every call, in order.
    var calls: [String] { state.withLock { $0.calls } }
    /// How many event streams were opened.
    var streams: Int { state.withLock { $0.streams } }
    /// The JSON body of the last call to a route.
    func body(_ route: String) -> [String: Any] { state.withLock { $0.bodies[route] ?? [:] } }

    /// Turns remote access off without the controller asking, as another window or a restart would.
    func stopListening() { state.withLock { $0.enabled = false } }
    func setGHLogin(_ login: String?) { state.withLock { $0.ghLogin = login } }
    func setExpiresIn(_ seconds: TimeInterval) { state.withLock { $0.expiresIn = seconds } }
    func addDevice(id: String, name: String, login: String, lastSeen: String = "") {
        state.withLock {
            $0.devices.append(["id": id, "name": name, "github_login": login, "created_at": "2026-01-01T10:00:00Z",
                               "last_seen_at": lastSeen])
        }
    }

    /// Sends an event on the stream the controller listens to.
    func emit(_ json: String) { _ = state.withLock { $0.continuation?.yield(Data(json.utf8)) } }

    func events() -> AsyncStream<Data> {
        AsyncStream { continuation in
            state.withLock {
                $0.continuation = continuation
                $0.streams += 1
            }
        }
    }

    func call(_ method: String, _ path: String, _ body: Any?) async throws -> Data {
        let route = "\(method) \(path)"
        return try state.withLock { s in
            s.calls.append(route)
            if let body = body as? [String: Any] { s.bodies[route] = body }
            switch route {
            case "GET /v1/remote":
                return json(status(s))
            case "POST /v1/remote":
                let change = body as? [String: Any] ?? [:]
                if let on = change["enabled"] as? Bool { s.enabled = on }
                if let port = change["port"] as? Int { s.port = port }
                if let logins = change["github_logins"] as? [String] { s.logins = logins }
                if s.enabled && s.logins.isEmpty && s.ghLogin == nil {
                    s.enabled = false
                    throw DaemonError.http(400, "Log in to GitHub with gh first", Data())
                }
                return json(status(s))
            case "POST /v1/remote/pairing":
                guard s.enabled else { throw DaemonError.http(409, "Turn on remote access first.", Data()) }
                s.codes += 1
                let expires = ISO8601DateFormatter().string(from: Date().addingTimeInterval(s.expiresIn))
                return json(["code": "CODE\(s.codes)", "expires_at": expires, "fingerprint": String(repeating: "ab", count: 32),
                             "port": s.port, "hosts": ["mac.local"],
                             "url": "guild://pair?v=1&code=CODE\(s.codes)&fp=\(String(repeating: "ab", count: 32))&port=\(s.port)&h=mac.local"])
            case "GET /v1/remote/devices":
                return json(["devices": s.devices])
            default:
                if method == "DELETE", path.hasPrefix("/v1/remote/devices/") {
                    let id = String(path.dropFirst("/v1/remote/devices/".count))
                    guard s.devices.contains(where: { $0["id"] as? String == id }) else {
                        throw DaemonError.http(404, "no such device", Data())
                    }
                    s.devices.removeAll { $0["id"] as? String == id }
                    return json(["ok": true])
                }
                throw DaemonError.http(404, "not found", Data())
            }
        }
    }

    private func status(_ s: State) -> [String: Any] {
        let logins = s.logins.isEmpty ? [s.ghLogin].compactMap { $0 } : s.logins
        return ["enabled": s.enabled, "port": s.port, "listening": s.enabled, "listen_error": "",
                "fingerprint": s.enabled ? String(repeating: "ab", count: 32) : "", "hosts": s.enabled ? ["mac.local"] : [],
                "allowed_logins": logins]
    }

    private func json(_ object: [String: Any]) -> Data { (try? JSONSerialization.data(withJSONObject: object)) ?? Data() }
}

@MainActor
final class RemoteAccessPaneTests: XCTestCase {
    private func make(_ configure: (FakeRemoteDaemon) -> Void = { _ in }) -> (RemoteAccessController, FakeRemoteDaemon) {
        let daemon = FakeRemoteDaemon()
        configure(daemon)
        let controller = RemoteAccessController(transport: daemon)
        addTeardownBlock { await controller.stopWatching() }
        return (controller, daemon)
    }

    /// Polls, up to 15 seconds, until the condition holds.
    private func eventually(_ what: String, file: StaticString = #filePath, line: UInt = #line,
                            _ condition: () -> Bool) async throws {
        let deadline = ContinuousClock.now + .seconds(15)
        while !condition() {
            guard ContinuousClock.now < deadline else { return XCTFail("timed out waiting for \(what)", file: file, line: line) }
            try await Task.sleep(for: .milliseconds(5))
        }
    }

    // MARK: Status and devices

    func testLoadShowsTheStatusAndThePairedPhones() async {
        let (remote, _) = make { $0.addDevice(id: "d1", name: "Pat's iPhone", login: "pat", lastSeen: "2026-01-02T09:00:00Z") }
        await remote.load()
        XCTAssertEqual(remote.status?.enabled, false)
        XCTAssertEqual(remote.status?.port, 7787)
        XCTAssertEqual(remote.status?.allowedLogins, ["owner"], "the Mac's own account shows as the default")
        XCTAssertEqual(remote.devices.map(\.name), ["Pat's iPhone"])
        XCTAssertEqual(remote.devices.first?.githubLogin, "pat")
        XCTAssertEqual(remote.error, "")
    }

    func testAnUnreachableDaemonIsShownAsTheError() async {
        struct Down: DaemonTransport {
            func call(_ method: String, _ path: String, _ body: Any?) async throws -> Data { throw DaemonError.connect("no daemon") }
            func events() -> AsyncStream<Data> { AsyncStream { _ in } }
        }
        let remote = RemoteAccessController(transport: Down())
        await remote.load()
        XCTAssertEqual(remote.error, "no daemon")
        XCTAssertNil(remote.status)
    }

    // MARK: Turning it on and off

    func testTurningItOnStartsListeningAndOffStopsIt() async {
        let (remote, daemon) = make()
        await remote.load()
        await remote.setEnabled(true)
        XCTAssertEqual(remote.status?.listening, true)
        XCTAssertEqual(daemon.body("POST /v1/remote")["enabled"] as? Bool, true)
        await remote.setEnabled(false)
        XCTAssertEqual(remote.status?.listening, false)
        XCTAssertEqual(daemon.body("POST /v1/remote")["enabled"] as? Bool, false)
    }

    func testTurningItOnWithoutGitHubShowsTheDaemonsMessageAndKeepsItOff() async {
        let (remote, _) = make { $0.setGHLogin(nil) }
        await remote.load()
        await remote.setEnabled(true)
        XCTAssertEqual(remote.error, "Log in to GitHub with gh first")
        XCTAssertEqual(remote.status?.enabled, false)
    }

    func testTheNextActionClearsTheError() async {
        let (remote, daemon) = make { $0.setGHLogin(nil) }
        await remote.setEnabled(true)
        XCTAssertFalse(remote.error.isEmpty)
        daemon.setGHLogin("owner")
        await remote.setEnabled(true)
        XCTAssertEqual(remote.error, "")
        XCTAssertEqual(remote.status?.listening, true)
    }

    func testTheNewPortIsSent() async {
        let (remote, daemon) = make()
        await remote.setPort(9000)
        XCTAssertEqual(daemon.body("POST /v1/remote")["port"] as? Int, 9000)
        XCTAssertEqual(remote.status?.port, 9000)
    }

    // MARK: Allowed GitHub accounts

    func testAddingAnAccountKeepsTheDefaultOne() async {
        let (remote, daemon) = make()
        await remote.load()
        await remote.addLogin("  teammate ")
        XCTAssertEqual(daemon.body("POST /v1/remote")["github_logins"] as? [String], ["owner", "teammate"])
        XCTAssertEqual(remote.status?.allowedLogins, ["owner", "teammate"])
    }

    func testAddingAnAccountBeforeTheStatusIsLoadedLoadsItFirstAndKeepsTheDefault() async {
        let (remote, daemon) = make()
        await remote.addLogin("teammate")
        XCTAssertEqual(daemon.body("POST /v1/remote")["github_logins"] as? [String], ["owner", "teammate"])
    }

    func testAddingAnAccountWhenTheStatusCannotBeLoadedSendsNothing() async {
        struct Down: DaemonTransport {
            func call(_ method: String, _ path: String, _ body: Any?) async throws -> Data { throw DaemonError.connect("no daemon") }
            func events() -> AsyncStream<Data> { AsyncStream { _ in } }
        }
        let remote = RemoteAccessController(transport: Down())
        await remote.addLogin("teammate")
        XCTAssertEqual(remote.error, "no daemon")
        XCTAssertNil(remote.status)
    }

    func testTheLastAllowedAccountCannotBeRemoved() async {
        let (remote, daemon) = make()
        await remote.load()
        await remote.removeLogin("owner")
        XCTAssertEqual(remote.error, "At least one GitHub account has to stay allowed.")
        XCTAssertFalse(daemon.calls.contains("POST /v1/remote"))
        XCTAssertEqual(remote.status?.allowedLogins, ["owner"])
    }

    func testThePortFieldTextFollowsTheStatus() async {
        let (remote, _) = make()
        XCTAssertEqual(remote.portText, "")
        await remote.load()
        XCTAssertEqual(remote.portText, "7787")
        await remote.setPort(9000)
        XCTAssertEqual(remote.portText, "9000")
    }

    func testAddingAnAccountAlreadyAllowedOrEmptyChangesNothing() async {
        let (remote, daemon) = make()
        await remote.load()
        await remote.addLogin("OWNER")
        await remote.addLogin("   ")
        XCTAssertFalse(daemon.calls.contains("POST /v1/remote"))
    }

    func testRemovingAnAccountSendsTheOthers() async {
        let (remote, daemon) = make()
        await remote.load()
        await remote.addLogin("teammate")
        await remote.removeLogin("Owner")
        XCTAssertEqual(daemon.body("POST /v1/remote")["github_logins"] as? [String], ["teammate"])
        XCTAssertEqual(remote.status?.allowedLogins, ["teammate"])
    }

    // MARK: Pairing

    func testPairingIsRefusedUntilRemoteAccessIsOn() async {
        let (remote, _) = make()
        await remote.makePairing()
        XCTAssertEqual(remote.error, "Turn on remote access first.")
        XCTAssertNil(remote.pairing)
    }

    func testANewCodeReplacesTheOldOne() async {
        let (remote, _) = make()
        await remote.setEnabled(true)
        await remote.makePairing()
        let first = remote.pairing?.code
        await remote.makePairing()
        XCTAssertEqual(first, "CODE1")
        XCTAssertEqual(remote.pairing?.code, "CODE2")
    }

    func testTheCodeIsDroppedOnceItExpires() async throws {
        let (remote, daemon) = make { $0.setExpiresIn(0.3) }
        await remote.setEnabled(true)
        await remote.makePairing()
        XCTAssertNotNil(remote.pairing)
        try await eventually("the code to expire") { remote.pairing == nil }
        XCTAssertEqual(daemon.calls.filter { $0 == "POST /v1/remote/pairing" }.count, 1)
    }

    func testACodeThatIsAlreadyExpiredIsNotKept() async throws {
        let (remote, _) = make { $0.setExpiresIn(-60) }
        await remote.setEnabled(true)
        await remote.makePairing()
        try await eventually("the code to be dropped") { remote.pairing == nil }
    }

    func testTurningRemoteAccessOffDropsTheCode() async {
        let (remote, _) = make()
        await remote.setEnabled(true)
        await remote.makePairing()
        await remote.setEnabled(false)
        XCTAssertNil(remote.pairing)
    }

    func testAStatusThatSaysItIsNotListeningDropsTheCode() async {
        let (remote, daemon) = make()
        await remote.setEnabled(true)
        await remote.makePairing()
        XCTAssertNotNil(remote.pairing)
        daemon.stopListening()
        await remote.load()
        XCTAssertNil(remote.pairing)
    }

    // MARK: QR code

    private func decoded(_ image: CGImage) -> String? {
        let detector = CIDetector(ofType: CIDetectorTypeQRCode, context: nil, options: [CIDetectorAccuracy: CIDetectorAccuracyHigh])
        let features = detector?.features(in: CIImage(cgImage: image)) as? [CIQRCodeFeature]
        return features?.first?.messageString
    }

    func testTheQRCodeDecodesToThePairingLink() async throws {
        let (remote, _) = make()
        await remote.setEnabled(true)
        await remote.makePairing()
        let url = try XCTUnwrap(remote.pairing?.url)
        let image = try XCTUnwrap(QRCode.image(for: url))
        XCTAssertEqual(decoded(image), url)
        XCTAssertNoThrow(try PairingLink(url), "the phone can read what the code carries")
    }

    func testTheQRCodeIsSquareAndBigEnoughToScan() throws {
        let image = try XCTUnwrap(QRCode.image(for: "guild://pair?v=1"))
        XCTAssertEqual(image.width, image.height)
        XCTAssertGreaterThanOrEqual(image.width, 200)
    }

    func testTextTooLongForAQRCodeGivesNoImage() {
        XCTAssertNil(QRCode.image(for: String(repeating: "x", count: 5000)))
    }

    // MARK: Paired phones

    func testRevokingAPhoneRemovesItFromTheList() async {
        let (remote, daemon) = make {
            $0.addDevice(id: "d1", name: "One", login: "pat")
            $0.addDevice(id: "d2", name: "Two", login: "sam")
        }
        await remote.load()
        await remote.revoke(remote.devices[0])
        XCTAssertTrue(daemon.calls.contains("DELETE /v1/remote/devices/d1"))
        XCTAssertEqual(remote.devices.map(\.id), ["d2"])
    }

    func testRevokingAPhoneThatIsAlreadyGoneShowsTheError() async {
        let (remote, daemon) = make { $0.addDevice(id: "d1", name: "One", login: "pat") }
        await remote.load()
        let device = remote.devices[0]
        _ = try? await daemon.call("DELETE", "/v1/remote/devices/d1", nil)
        await remote.revoke(device)
        XCTAssertEqual(remote.error, "no such device")
    }

    // MARK: Events

    func testADeviceEventRefreshesTheList() async throws {
        let (remote, daemon) = make()
        await remote.load()
        remote.startWatching()
        daemon.addDevice(id: "d9", name: "New phone", login: "pat")
        daemon.emit(#"{"type":"remote_devices"}"#)
        try await eventually("the new phone to show") { remote.devices.map(\.id) == ["d9"] }
    }

    func testAPhoneThatPairsUsesUpTheCode() async throws {
        let (remote, daemon) = make()
        await remote.setEnabled(true)
        await remote.makePairing()
        remote.startWatching()
        daemon.addDevice(id: "d9", name: "New phone", login: "pat")
        daemon.emit(#"{"type":"remote_devices"}"#)
        try await eventually("the code to be dropped") { remote.pairing == nil }
        XCTAssertEqual(remote.devices.map(\.id), ["d9"])
    }

    func testOtherEventsLeaveTheListAlone() async throws {
        let (remote, daemon) = make()
        await remote.load()
        remote.startWatching()
        daemon.emit(#"{"type":"session"}"#)
        daemon.emit("not json")
        daemon.emit(#"{"type":"remote_devices"}"#)
        try await eventually("the list to be read again") { daemon.calls.filter { $0 == "GET /v1/remote/devices" }.count == 2 }
        XCTAssertEqual(daemon.calls.filter { $0 == "GET /v1/remote" }.count, 1)
    }

    func testReconnectingReloadsEverything() async throws {
        let (remote, daemon) = make()
        remote.startWatching()
        daemon.emit(#"{"type":"hello"}"#)
        try await eventually("the status to load") { remote.status != nil }
    }

    func testWatchingStartsOnlyOnce() async {
        let (remote, daemon) = make()
        remote.startWatching()
        remote.startWatching()
        XCTAssertEqual(daemon.streams, 1)
    }

    // MARK: A real daemon

    /// The controller against the real routes, in a temp GUILD_HOME: the fixture's PATH has no gh, so
    /// turning it on with no accounts fails the way it does for a Mac that is not signed in to GitHub.
    func testTheControllerWorksAgainstARealDaemon() async throws {
        let fixture = try DaemonFixture.get()
        let remote = RemoteAccessController(transport: fixture.client)
        addTeardownBlock { _ = try? await fixture.client.post("/v1/remote", ["enabled": false, "github_logins": [String]()]) }

        await remote.load()
        XCTAssertEqual(remote.status?.enabled, false)
        XCTAssertEqual(remote.devices, [])

        await remote.setEnabled(true)
        XCTAssertTrue(remote.error.hasPrefix("Log in to GitHub with gh first"), remote.error)
        XCTAssertEqual(remote.status?.enabled, false)

        await remote.setPort(0)
        await remote.addLogin("someone")
        XCTAssertEqual(remote.error, "")
        XCTAssertEqual(remote.status?.allowedLogins, ["someone"])

        await remote.setEnabled(true)
        XCTAssertEqual(remote.error, "")
        XCTAssertEqual(remote.status?.listening, true)
        XCTAssertEqual(remote.status?.fingerprint.count, 64)

        await remote.makePairing()
        let url = try XCTUnwrap(remote.pairing?.url)
        let image = try XCTUnwrap(QRCode.image(for: url))
        XCTAssertEqual(decoded(image), url)
        let link = try PairingLink(url)
        XCTAssertEqual(link.fingerprint, remote.status?.fingerprint)

        await remote.setEnabled(false)
        XCTAssertNil(remote.pairing)
        XCTAssertEqual(remote.status?.listening, false)
    }
}
