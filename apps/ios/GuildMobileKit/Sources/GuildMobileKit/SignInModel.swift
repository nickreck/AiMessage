import AgentKit
import Foundation
import Observation

/// The sign-in screen: the Guild cloud's address (only when none ships with the app), then GitHub's device flow for
/// the Guild GitHub App. The tokens go to the Keychain, the address to UserDefaults.
@MainActor
@Observable
public final class SignInModel {
    public enum Step: Equatable {
        /// Nothing started.
        case choosing
        /// Asking GitHub for a code.
        case starting
        /// Waiting for the person to enter userCode on GitHub's page.
        case showingCode(userCode: String, verificationURI: URL)
        case failed(String)
    }

    public private(set) var step: Step = .choosing
    /// Why the person is here again, e.g. "Sign in with GitHub again."; nil the first time.
    public let notice: String?
    /// The cloud's address as typed, such as https://d111111abcdef8.cloudfront.net.
    public var cloudAddress: String
    /// Whether the screen asks for the address: not when one ships with the app.
    public let asksForAddress: Bool
    public private(set) var addressError: String?

    @ObservationIgnored private let auth: (any GitHubAuth)?
    @ObservationIgnored private let credentials: CredentialStore
    /// Runs once the tokens and the address are stored.
    @ObservationIgnored var onSignedIn: () -> Void = {}
    /// The device flow under way, if any; tests wait on it.
    @ObservationIgnored private(set) var running: Task<Void, Never>?

    /// auth is nil when the app has no GitHub App client id: nobody can sign in then.
    /// defaultAddress is the cloud that ships with the app (Info.plist); it fills the address when none is stored,
    /// and the screen does not ask for an address when it is set.
    init(auth: (any GitHubAuth)?, credentials: CredentialStore, defaultAddress: String, notice: String?) {
        self.auth = auth
        self.credentials = credentials
        self.notice = notice
        cloudAddress = credentials.cloudURL?.absoluteString ?? defaultAddress
        asksForAddress = CloudClient.address(defaultAddress) == nil
    }

    /// Whether signing in is possible: this build has the GitHub App's client id.
    public var canSignIn: Bool { auth != nil }

    /// Checks the address, then starts the device flow in the background; begin again or cancel
    /// to stop it.
    public func begin() {
        running?.cancel()
        guard let url = CloudClient.address(cloudAddress) else {
            addressError = "Enter the Guild cloud address from your Mac's Cloud sync settings. It starts with https://."
            return
        }
        addressError = nil
        running = Task { await signIn(to: url) }
    }

    public func cancel() {
        running?.cancel()
        running = nil
        step = .choosing
    }

    /// Runs the device flow to the end: shows the code, then waits for the person to approve it.
    func signIn(to url: URL) async {
        guard let auth else { return }
        step = .starting
        do {
            let code = try await auth.start()
            step = .showingCode(userCode: code.userCode, verificationURI: code.verificationURI)
            let tokens = try await auth.tokens(for: code)
            try credentials.saveTokens(tokens)
            credentials.saveCloudURL(url)
            step = .choosing
            onSignedIn()
        } catch where Self.isCancellation(error) {
            step = .choosing
        } catch {
            step = .failed(CloudLink.text(error))
        }
    }

    /// Whether error only means the sign-in was cancelled: URLSession reports a cancelled request
    /// as its own error, and anything that fails once the task is cancelled is the cancel too.
    static func isCancellation(_ error: Error) -> Bool {
        error is CancellationError || (error as? URLError)?.code == .cancelled || Task.isCancelled
    }
}
