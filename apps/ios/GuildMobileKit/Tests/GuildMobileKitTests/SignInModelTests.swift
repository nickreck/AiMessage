import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class SignInModelTests: XCTestCase {
    private var secrets: MemorySecrets!
    private var credentials: CredentialStore!
    private var signedIn = 0

    override func setUp() async throws {
        secrets = MemorySecrets()
        credentials = CredentialStore(secrets: secrets, defaults: isolatedDefaults(self))
        signedIn = 0
    }

    private func model(flow: (any DeviceSignIn)? = StubDeviceFlow()) -> SignInModel {
        let model = SignInModel(flow: flow, credentials: credentials, notice: nil)
        model.onSignedIn = { [unowned self] in signedIn += 1 }
        return model
    }

    func testTheDeviceFlowShowsTheCodeThenStoresTheApprovedToken() async {
        let flow = StubDeviceFlow()
        let model = model(flow: flow)
        model.begin()
        await eventually("the code") { model.step != .choosing && model.step != .starting }
        XCTAssertEqual(model.step, .showingCode(userCode: "WDJB-MJHT", verificationURI: URL(string: "https://github.com/login/device")!))
        XCTAssertEqual(signedIn, 0)

        flow.resolve(.success("gho_approved"))
        await eventually("signed in") { signedIn == 1 }
        XCTAssertEqual(credentials.githubToken, "gho_approved")
        XCTAssertEqual(secrets.secret(.githubToken), "gho_approved")
    }

    func testAnExpiredCodeSaysToStartAgain() async {
        let flow = StubDeviceFlow()
        flow.resolve(.failure(GitHubSignInError.expired))
        let model = model(flow: flow)
        await model.signInWithGitHub()
        XCTAssertEqual(model.step, .failed("The sign-in code expired. Start again."))
        XCTAssertNil(credentials.githubToken)
        XCTAssertEqual(signedIn, 0)
    }

    func testADeniedSignInSaysItWasCancelled() async {
        let flow = StubDeviceFlow()
        flow.resolve(.failure(GitHubSignInError.denied))
        let model = model(flow: flow)
        await model.signInWithGitHub()
        XCTAssertEqual(model.step, .failed("Sign-in was cancelled on GitHub."))
        XCTAssertNil(credentials.githubToken)
    }

    func testCancellingGoesBackToTheChoice() async {
        let model = model()
        model.begin()
        await eventually("the code") { if case .showingCode = model.step { true } else { false } }
        model.cancel()
        XCTAssertEqual(model.step, .choosing)
        XCTAssertNil(credentials.githubToken)
    }

    func testACancelledRequestCountsAsCancelling() async {
        let flow = StubDeviceFlow()
        flow.resolve(.failure(URLError(.cancelled)))
        let model = model(flow: flow)
        await model.signInWithGitHub()
        XCTAssertEqual(model.step, .choosing)
    }

    func testAFailureAfterCancelLeavesTheChoice() async throws {
        let flow = StubDeviceFlow()
        let model = model(flow: flow)
        model.begin()
        await eventually("the code") { if case .showingCode = model.step { true } else { false } }
        let running = try XCTUnwrap(model.running)
        model.cancel()
        flow.resolve(.failure(GitHubSignInError.failed("The operation couldn't be completed.")))
        await running.value
        XCTAssertEqual(model.step, .choosing)
        XCTAssertNil(credentials.githubToken)
    }

    func testAPastedTokenIsTrimmedAndStored() {
        let model = model()
        model.pastedToken = "  ghp_pasted\n"
        model.usePastedToken()
        XCTAssertEqual(credentials.githubToken, "ghp_pasted")
        XCTAssertEqual(signedIn, 1)
        XCTAssertEqual(model.pastedToken, "", "the field no longer holds the token")
        XCTAssertNil(model.pasteError)
    }

    func testAPastedTokenWorksWithoutADeviceFlow() {
        let model = model(flow: nil)
        XCTAssertFalse(model.canUseDeviceFlow)
        model.pastedToken = "ghp_pasted"
        model.usePastedToken()
        XCTAssertEqual(credentials.githubToken, "ghp_pasted")
    }

    func testAnEmptyOrBrokenPasteIsRefused() {
        let model = model()
        model.usePastedToken()
        XCTAssertEqual(model.pasteError, "Paste a GitHub token first.")
        model.pastedToken = "ghp_one ghp_two"
        model.usePastedToken()
        XCTAssertEqual(model.pasteError, "That doesn't look like a GitHub token. Copy it again.")
        XCTAssertNil(credentials.githubToken)
        XCTAssertEqual(signedIn, 0)
    }

    func testTheDeviceFlowIsHiddenWithoutAClientID() {
        XCTAssertNil(AppConfiguration(info: [:]).deviceFlow)
        XCTAssertNil(AppConfiguration(info: ["GuildGitHubClientID": ""]).deviceFlow)
        XCTAssertNil(AppConfiguration(info: ["GuildGitHubClientID": "  \n"]).deviceFlow)
        let configured = AppConfiguration(info: ["GuildGitHubClientID": " Iv1.0123456789abcdef "])
        XCTAssertEqual(configured.githubClientID, "Iv1.0123456789abcdef")
        XCTAssertNotNil(configured.deviceFlow)
    }

    func testTheAppOffersOnlyPastingWhenTheClientIDIsEmpty() {
        let app = GuildApp(credentials: credentials, deviceFlow: AppConfiguration(info: ["GuildGitHubClientID": ""]).deviceFlow,
                           deviceName: "iPhone", pair: { _, _, _ in fatalError("not pairing") },
                           connect: { _, _ in StubTransport() }, wait: WaitRecorder().wait)
        guard case .signIn(let model) = app.screen else { return XCTFail("expected sign in, got \(app.screen)") }
        XCTAssertFalse(model.canUseDeviceFlow)
        XCTAssertNil(model.notice)
    }
}
