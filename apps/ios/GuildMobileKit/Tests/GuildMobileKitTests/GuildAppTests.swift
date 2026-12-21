import AgentKit
import XCTest
@testable import GuildMobileKit

/// Which screen shows, and where a refused sign-in sends the person.
@MainActor
final class GuildAppTests: XCTestCase {
    private var secrets: MemorySecrets!
    private var defaults: UserDefaults!
    private var credentials: CredentialStore!
    private var transports: [StubTransport] = []
    /// The scripts the next transport's event streams follow.
    private var scripts: [StubTransport.Script] = []
    private var pairer: StubPairer!

    static let mac = PairedMac(hosts: ["mac.local"], port: 7787, fingerprint: String(repeating: "ab", count: 32),
                               deviceID: "dev1", githubLogin: "octocat")

    override func setUp() async throws {
        secrets = MemorySecrets()
        defaults = isolatedDefaults(self)
        credentials = CredentialStore(secrets: secrets, defaults: defaults)
        transports = []
        scripts = []
        pairer = StubPairer()
    }

    private func makeApp() -> GuildApp {
        GuildApp(credentials: credentials, deviceFlow: nil, deviceName: "Test iPhone",
                 pair: pairer.pair,
                 connect: { [unowned self] _, _ in
                     let transport = StubTransport(scripts: scripts)
                     transports.append(transport)
                     return transport
                 },
                 wait: WaitRecorder().wait)
    }

    private func signInAndPair() throws {
        try credentials.saveGitHubToken("gho_token")
        try credentials.savePairing(Self.mac, deviceToken: "device-secret")
    }

    func testTheScreenFollowsWhatIsStored() throws {
        let app = makeApp()
        guard case .signIn = app.screen else { return XCTFail("no token: sign in, got \(app.screen)") }

        try credentials.saveGitHubToken("gho_token")
        let paired = makeApp()
        guard case .pair = paired.screen else { return XCTFail("no pairing: pair, got \(paired.screen)") }

        try credentials.savePairing(Self.mac, deviceToken: "device-secret")
        let home = makeApp()
        guard case .home = home.screen else { return XCTFail("both: home, got \(home.screen)") }
    }

    func testSigningInThenPairingStoresBothTokensInTheKeychainOnly() async throws {
        let app = makeApp()
        guard case .signIn(let signIn) = app.screen else { return XCTFail("expected sign in") }
        signIn.pastedToken = "ghp_pasted_token"
        signIn.usePastedToken()
        guard case .pair(let pair) = app.screen else { return XCTFail("expected pair, got \(app.screen)") }

        pair.linkText = samplePairingLink
        pair.reviewPastedLink()
        XCTAssertTrue(pairer.calls.isEmpty, "a pasted link waits for Connect too")
        await pair.confirm()
        guard case .home = app.screen else { return XCTFail("expected home, got \(app.screen); \(pair.error ?? "")") }

        XCTAssertEqual(pairer.calls, [.init(code: "PAIRCODE123", deviceName: "Test iPhone", githubToken: "ghp_pasted_token")])
        XCTAssertEqual(secrets.values, [.githubToken: "ghp_pasted_token", .deviceToken: "device-secret"])
        XCTAssertEqual(credentials.pairing?.mac, PairedMac(hosts: ["mac.local", "100.64.0.2"], port: 7787,
                                                          fingerprint: String(repeating: "ab", count: 32),
                                                          deviceID: "dev1", githubLogin: "octocat"))

        let stored = defaults.dictionaryRepresentation().values.map { value -> String in
            if let data = value as? Data { return String(decoding: data, as: UTF8.self) }
            return "\(value)"
        }
        XCTAssertFalse(stored.isEmpty, "the paired Mac is in UserDefaults")
        for text in stored {
            XCTAssertFalse(text.contains("ghp_pasted_token"), "GitHub token in UserDefaults")
            XCTAssertFalse(text.contains("device-secret"), "device token in UserDefaults")
        }
    }

    func testARefusedGitHubTokenOnTheStreamAsksToSignInAgainAndKeepsThePairing() async throws {
        try signInAndPair()
        scripts = [.init(events: [Events.hello, Events.refused(.github)])]
        let app = makeApp()
        let listener = try XCTUnwrap(app.connection?.listener)
        await listener.value

        guard case .signIn(let signIn) = app.screen else { return XCTFail("expected sign in, got \(app.screen)") }
        XCTAssertEqual(signIn.notice, "Sign in with GitHub again.")
        XCTAssertNil(credentials.githubToken)
        XCTAssertEqual(credentials.pairing?.deviceToken, "device-secret")
        XCTAssertEqual(transports.first?.streamsOpened, 1, "a 401 is never retried")

        // Signing in again goes straight back to the Mac with a new stream.
        signIn.pastedToken = "gho_new"
        signIn.usePastedToken()
        guard case .home = app.screen else { return XCTFail("expected home, got \(app.screen)") }
        await eventually("the new stream") { transports.count == 2 && transports[1].streamsOpened == 1 }
    }

    func testARefusedDeviceTokenOnTheStreamAsksToPairAgain() async throws {
        try signInAndPair()
        scripts = [.init(events: [Events.refused(.device)])]
        let app = makeApp()
        await app.connection?.listener?.value

        guard case .pair(let pair) = app.screen else { return XCTFail("expected pair, got \(app.screen)") }
        XCTAssertEqual(pair.notice, "This phone was disconnected. Pair again.")
        XCTAssertNil(credentials.pairing)
        XCTAssertNil(secrets.secret(.deviceToken))
        XCTAssertEqual(credentials.githubToken, "gho_token", "the GitHub sign-in stays")
    }

    func testARefusedRequestAlsoSendsThePersonBack() async throws {
        try signInAndPair()
        let app = makeApp()
        guard case .home(let home) = app.screen else { return XCTFail("expected home") }
        transports[0].fail("GET", "/v1/work", RemoteError.unauthorized(part: .github))
        await home.reload()
        guard case .signIn(let signIn) = app.screen else { return XCTFail("expected sign in, got \(app.screen)") }
        XCTAssertEqual(signIn.notice, "Sign in with GitHub again.")
        XCTAssertNotNil(credentials.pairing)
    }

    func testOnlyTheFirstRefusalCounts() async throws {
        try signInAndPair()
        let app = makeApp()
        guard case .home(let home) = app.screen else { return XCTFail("expected home") }
        transports[0].fail("GET", "/v1/work", RemoteError.unauthorized(part: .device))
        await home.reload()
        guard case .pair(let pair) = app.screen else { return XCTFail("expected pair") }

        // A late answer from the old connection must not move the person again.
        transports[0].fail("GET", "/v1/work", RemoteError.unauthorized(part: .github))
        await home.reload()
        guard case .pair(let still) = app.screen, still === pair else { return XCTFail("moved again: \(app.screen)") }
        XCTAssertEqual(credentials.githubToken, "gho_token")
    }

    func testAMacThatCannotReachGitHubShowsInTheBanner() async throws {
        try signInAndPair()
        scripts = [.init(events: [Events.hello, Events.githubUnreachable], ends: false)]
        let app = makeApp()
        let connection = try XCTUnwrap(app.connection)
        await eventually("the 503") { connection.state == .githubUnreachable }
        XCTAssertEqual(connection.state.banner, "Your Mac can't reach GitHub right now.")
        guard case .home = app.screen else { return XCTFail("a 503 keeps the person where they are") }
        XCTAssertEqual(credentials.githubToken, "gho_token")
    }

    func testPairingWithACodeTheMacRefusesSaysToMakeANewOne() async throws {
        try credentials.saveGitHubToken("gho_token")
        pairer.answer(.failure(RemoteError.pairingCodeRejected))
        let app = makeApp()
        guard case .pair(let pair) = app.screen else { return XCTFail("expected pair") }
        await confirmPairing(pair)
        XCTAssertEqual(pair.error, "That pairing code didn't work. Make a new one on your Mac.")
        XCTAssertNil(credentials.pairing)
        guard case .pair = app.screen else { return XCTFail("stays on pair") }
    }

    func testPairingWithARefusedGitHubTokenAsksToSignInAgain() async throws {
        try credentials.saveGitHubToken("gho_token")
        pairer.answer(.failure(RemoteError.unauthorized(part: .github)))
        let app = makeApp()
        guard case .pair(let pair) = app.screen else { return XCTFail("expected pair") }
        await confirmPairing(pair)
        guard case .signIn(let signIn) = app.screen else { return XCTFail("expected sign in, got \(app.screen)") }
        XCTAssertEqual(signIn.notice, "Sign in with GitHub again.")
    }

    func testPairingFailuresAreExplained() async throws {
        try credentials.saveGitHubToken("gho_token")
        let app = makeApp()
        guard case .pair(let pair) = app.screen else { return XCTFail("expected pair") }

        pair.review("https://example.com")
        XCTAssertNil(pair.pending)
        XCTAssertEqual(pair.error, "This isn't a Guild pairing link.")
        XCTAssertTrue(pairer.calls.isEmpty, "a bad link never reaches the Mac")

        pairer.answer(.failure(RemoteError.unreachable("timed out")))
        await confirmPairing(pair)
        XCTAssertEqual(pair.error, PairModel.unreachable)

        pairer.answer(.failure(RemoteError.githubUnreachable))
        await confirmPairing(pair)
        XCTAssertEqual(pair.error, "Your Mac can't reach GitHub right now.")
        XCTAssertNil(credentials.pairing)
    }

    /// Reviews the sample link and presses Connect.
    private func confirmPairing(_ pair: PairModel) async {
        pair.review(samplePairingLink)
        await pair.confirm()
    }

    func testALinkOpenedFromOutsideWaitsForConnect() async throws {
        try credentials.saveGitHubToken("gho_token")
        let app = makeApp()
        guard case .pair(let pair) = app.screen else { return XCTFail("expected pair") }

        app.open(try XCTUnwrap(URL(string: samplePairingLink)))
        XCTAssertTrue(pairer.calls.isEmpty, "nothing is sent before Connect")
        XCTAssertEqual(pair.pending?.hosts, ["mac.local", "100.64.0.2"])
        XCTAssertEqual(pair.confirmation, "Connect to mac.local (and 1 other address)? Only continue if you just made this code on your own Mac.")

        await pair.confirm()
        XCTAssertEqual(pairer.calls.map(\.code), ["PAIRCODE123"])
        XCTAssertEqual(pairer.calls.first?.githubToken, "gho_token")
        guard case .home = app.screen else { return XCTFail("expected home, got \(app.screen)") }
    }

    func testCancellingALinkSendsNothingAndForgetsIt() async throws {
        try credentials.saveGitHubToken("gho_token")
        let app = makeApp()
        guard case .pair(let pair) = app.screen else { return XCTFail("expected pair") }
        app.open(try XCTUnwrap(URL(string: samplePairingLink)))
        pair.cancelPending()
        XCTAssertNil(pair.pending)
        XCTAssertNil(pair.confirmation)
        await pair.confirm()
        XCTAssertTrue(pairer.calls.isEmpty)
        XCTAssertNil(credentials.pairing)
    }

    func testAnInvalidLinkFromOutsideSaysWhyAndSendsNothing() async throws {
        try credentials.saveGitHubToken("gho_token")
        let app = makeApp()
        guard case .pair(let pair) = app.screen else { return XCTFail("expected pair") }
        app.open(try XCTUnwrap(URL(string: "guild://pair?v=1&code=X&fp=nothex&port=7787&h=evil.example")))
        XCTAssertNil(pair.pending)
        XCTAssertEqual(pair.error, "This pairing link is incomplete. Make a new one on your Mac.")
        await pair.confirm()
        XCTAssertTrue(pairer.calls.isEmpty)
    }

    func testALinkFromOutsideIsIgnoredUnlessWaitingToPair() throws {
        let link = try XCTUnwrap(URL(string: samplePairingLink))
        let signingIn = makeApp()
        signingIn.open(link)
        guard case .signIn = signingIn.screen else { return XCTFail("expected sign in") }

        try signInAndPair()
        let paired = makeApp()
        paired.open(link)
        guard case .home = paired.screen else { return XCTFail("expected home") }
        XCTAssertTrue(pairer.calls.isEmpty)
    }

    func testTheConfirmationNamesTheOnlyAddress() async throws {
        try credentials.saveGitHubToken("gho_token")
        let app = makeApp()
        guard case .pair(let pair) = app.screen else { return XCTFail("expected pair") }
        pair.review("guild://pair?v=1&code=C&fp=\(String(repeating: "ab", count: 32))&port=7787&h=10.0.0.5")
        XCTAssertEqual(pair.confirmation, "Connect to 10.0.0.5? Only continue if you just made this code on your own Mac.")
    }

    func testForgettingTheMacKeepsTheGitHubSignIn() throws {
        try signInAndPair()
        let app = makeApp()
        let connection = try XCTUnwrap(app.connection)
        app.forgetMac()
        guard case .pair(let pair) = app.screen else { return XCTFail("expected pair") }
        XCTAssertNil(pair.notice)
        XCTAssertNil(credentials.pairing)
        XCTAssertEqual(credentials.githubToken, "gho_token")
        XCTAssertNil(connection.listener, "the old connection stopped")
    }

    func testSigningOutKeepsThePairing() throws {
        try signInAndPair()
        let app = makeApp()
        app.signOut()
        guard case .signIn = app.screen else { return XCTFail("expected sign in") }
        XCTAssertNotNil(credentials.pairing)
    }

    func testResumingReconnectsAndReloads() async throws {
        try signInAndPair()
        let app = makeApp()
        await eventually("the first stream") { transports.first?.streamsOpened == 1 }
        await app.resume()
        await eventually("a new stream") { transports[0].streamsOpened == 2 }
        XCTAssertEqual(transports[0].requests.map(\.path), ["/v1/work", "/v1/sessions"])
    }
}
