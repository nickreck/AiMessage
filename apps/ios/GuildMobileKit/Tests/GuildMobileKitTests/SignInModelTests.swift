import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class SignInModelTests: XCTestCase {
    private var rig: Rig!
    private var signedIn = 0

    override func setUp() async throws {
        rig = Rig(self, signedIn: false)
        signedIn = 0
    }

    private func model(auth: (any GitHubAuth)? = nil, defaultAddress: String = Samples.cloudURL.absoluteString) -> SignInModel {
        let model = SignInModel(auth: auth ?? rig.auth, credentials: rig.credentials, defaultAddress: defaultAddress, notice: nil)
        model.onSignedIn = { [unowned self] in signedIn += 1 }
        return model
    }

    private var tokens: GitHubTokens {
        GitHubTokens(accessToken: "ghu_approved", refreshToken: "ghr_approved", expiresAt: Date(timeIntervalSince1970: 1_900_000_000))
    }

    func testTheDeviceFlowShowsTheCodeThenStoresTheTokensAndTheAddress() async {
        let model = model()
        model.cloudAddress = " https://d111111abcdef8.cloudfront.net/ "
        model.begin()
        await eventually("the code") { model.step != .choosing && model.step != .starting }
        XCTAssertEqual(model.step, .showingCode(userCode: "WDJB-MJHT", verificationURI: URL(string: "https://github.com/login/device")!))
        XCTAssertEqual(signedIn, 0)
        XCTAssertNil(rig.credentials.cloudURL, "nothing is stored before GitHub approves")

        rig.auth.resolve(.success(tokens))
        await eventually("signed in") { self.signedIn == 1 }
        XCTAssertEqual(rig.credentials.tokens, tokens)
        XCTAssertEqual(rig.credentials.cloudURL, Samples.cloudURL)
    }

    func testAnAddressThatIsNoCloudAddressIsRefusedBeforeGitHub() {
        let model = model()
        for address in ["", "d111111abcdef8.cloudfront.net", "http://d111111abcdef8.cloudfront.net", "https://x.net/v1"] {
            model.cloudAddress = address
            model.begin()
            XCTAssertEqual(model.addressError, "Enter the Guild cloud address from your Mac's Cloud sync settings. It starts with https://.",
                           address)
            XCTAssertNil(model.running, "\(address): GitHub is not asked")
            XCTAssertEqual(model.step, .choosing)
        }
        model.cloudAddress = "https://d111111abcdef8.cloudfront.net"
        model.begin()
        XCTAssertNil(model.addressError)
        XCTAssertNotNil(model.running)
    }

    func testTheAddressStartsAsTheStoredOneElseTheDefault() {
        XCTAssertEqual(model(defaultAddress: "https://default.example").cloudAddress, "https://default.example")
        rig.credentials.saveCloudURL(Samples.cloudURL)
        XCTAssertEqual(model(defaultAddress: "https://default.example").cloudAddress, Samples.cloudURL.absoluteString)
    }

    func testTheScreenAsksForTheAddressOnlyWhenNoneShipsWithTheApp() {
        XCTAssertFalse(model(defaultAddress: "https://default.example").asksForAddress, "an address ships: nobody types it")
        XCTAssertTrue(model(defaultAddress: "").asksForAddress)
        XCTAssertTrue(model(defaultAddress: "not an address").asksForAddress)
    }

    func testAnExpiredCodeSaysToStartAgain() async {
        rig.auth.resolve(.failure(GitHubSignInError.expired))
        let model = model()
        await model.signIn(to: Samples.cloudURL)
        XCTAssertEqual(model.step, .failed("The sign-in code expired. Start again."))
        XCTAssertNil(rig.credentials.tokens)
        XCTAssertNil(rig.credentials.cloudURL)
        XCTAssertEqual(signedIn, 0)
    }

    func testADeniedSignInSaysItWasCancelled() async {
        rig.auth.resolve(.failure(GitHubSignInError.denied))
        let model = model()
        await model.signIn(to: Samples.cloudURL)
        XCTAssertEqual(model.step, .failed("Sign-in was cancelled on GitHub."))
        XCTAssertNil(rig.credentials.tokens)
    }

    func testCancellingGoesBackToTheChoice() async {
        let model = model()
        model.begin()
        await eventually("the code") { if case .showingCode = model.step { true } else { false } }
        model.cancel()
        XCTAssertEqual(model.step, .choosing)
        XCTAssertNil(rig.credentials.tokens)
    }

    func testACancelledRequestCountsAsCancelling() async {
        rig.auth.resolve(.failure(URLError(.cancelled)))
        let model = model()
        await model.signIn(to: Samples.cloudURL)
        XCTAssertEqual(model.step, .choosing)
    }

    func testAFailureAfterCancelLeavesTheChoice() async throws {
        let model = model()
        model.begin()
        await eventually("the code") { if case .showingCode = model.step { true } else { false } }
        let running = try XCTUnwrap(model.running)
        model.cancel()
        rig.auth.resolve(.failure(GitHubSignInError.failed("The operation couldn't be completed.")))
        await running.value
        XCTAssertEqual(model.step, .choosing)
        XCTAssertNil(rig.credentials.tokens)
    }

    func testWithoutAClientIDNobodyCanSignIn() {
        XCTAssertNil(AppConfiguration(info: [:]).auth)
        XCTAssertNil(AppConfiguration(info: ["GuildGitHubClientID": "  \n"]).auth)
        let configured = AppConfiguration(info: ["GuildGitHubClientID": " Iv23liRJvDpNLEYhmX3p ", "GuildCloudURL": " https://c.example "])
        XCTAssertEqual(configured.githubClientID, "Iv23liRJvDpNLEYhmX3p")
        XCTAssertEqual(configured.cloudURL, "https://c.example")
        XCTAssertNotNil(configured.auth)

        let model = SignInModel(auth: nil, credentials: rig.credentials, defaultAddress: "", notice: nil)
        XCTAssertFalse(model.canSignIn)
        XCTAssertTrue(self.model().canSignIn)
    }
}
