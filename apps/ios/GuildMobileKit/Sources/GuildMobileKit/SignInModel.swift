import AgentKit
import Foundation
import Observation

/// GitHub's device flow, as the sign-in screen uses it. GitHubDeviceFlow is the real one.
public protocol DeviceSignIn: Sendable {
    func start() async throws -> GitHubDeviceCode
    func token(for code: GitHubDeviceCode) async throws -> String
}

extension GitHubDeviceFlow: DeviceSignIn {}

/// The sign-in screen: GitHub's device flow when the app has an OAuth client id, and pasting a
/// token either way. The token goes to the Keychain.
@MainActor
@Observable
public final class SignInModel {
    public enum Step: Equatable {
        /// The two ways in, and nothing started.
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
    /// What the person pasted into "Use a token instead".
    public var pastedToken = ""
    public private(set) var pasteError: String?

    @ObservationIgnored private let flow: (any DeviceSignIn)?
    @ObservationIgnored private let credentials: CredentialStore
    /// Runs once the token is stored.
    @ObservationIgnored var onSignedIn: () -> Void = {}
    /// The device flow under way, if any; tests wait on it.
    @ObservationIgnored private(set) var running: Task<Void, Never>?

    /// flow is nil when the app has no GitHub client id: only pasting a token is offered then.
    init(flow: (any DeviceSignIn)?, credentials: CredentialStore, notice: String?) {
        self.flow = flow
        self.credentials = credentials
        self.notice = notice
    }

    /// Whether "Sign in with GitHub" is offered.
    public var canUseDeviceFlow: Bool { flow != nil }

    /// Starts the device flow in the background; begin again or cancel to stop it.
    public func begin() {
        running?.cancel()
        running = Task { await signInWithGitHub() }
    }

    public func cancel() {
        running?.cancel()
        running = nil
        step = .choosing
    }

    /// Runs the device flow to the end: shows the code, then waits for the person to approve it.
    func signInWithGitHub() async {
        guard let flow else { return }
        step = .starting
        do {
            let code = try await flow.start()
            step = .showingCode(userCode: code.userCode, verificationURI: code.verificationURI)
            try finish(try await flow.token(for: code))
        } catch where Self.isCancellation(error) {
            step = .choosing
        } catch {
            step = .failed(MacConnection.text(error))
        }
    }

    /// Whether error only means the sign-in was cancelled: URLSession reports a cancelled request
    /// as its own error, and anything that fails once the task is cancelled is the cancel too.
    static func isCancellation(_ error: Error) -> Bool {
        error is CancellationError || (error as? URLError)?.code == .cancelled || Task.isCancelled
    }

    /// Signs in with the pasted token. The Mac checks it with GitHub at pairing and on every request.
    public func usePastedToken() {
        let token = pastedToken.trimmingCharacters(in: .whitespacesAndNewlines)
        if token.isEmpty {
            pasteError = "Paste a GitHub token first."
        } else if token.contains(where: \.isWhitespace) {
            pasteError = "That doesn't look like a GitHub token. Copy it again."
        } else {
            do {
                try finish(token)
            } catch {
                pasteError = MacConnection.text(error)
            }
        }
    }

    private func finish(_ token: String) throws {
        try credentials.saveGitHubToken(token)
        pastedToken = ""
        pasteError = nil
        onSignedIn()
    }
}

extension SignInModel: @MainActor SecretRedacting {
    public var redactedFields: [(String, Any)] { [("step", step), ("pastedToken", redacted(pastedToken))] }
}
