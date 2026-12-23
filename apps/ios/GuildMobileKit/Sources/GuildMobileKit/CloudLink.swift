import AgentKit
import Foundation

/// The Guild cloud's calls, as the phone makes them. CloudClient is the real one; tests answer
/// from a table.
public protocol CloudAPI: Sendable {
    func machines() async throws -> [CloudMachine]
    func records(_ repo: CloudRepo, after: Int64, limit: Int) async throws -> CloudRecordPage
    func send(_ action: CloudAction, to target: String, in repo: CloudRepo, idemKey: String) async throws -> CloudCommand
    func command(_ id: String, in repo: CloudRepo) async throws -> CloudCommand
    func reply(_ commandID: String) async throws -> CloudReply?
    func feed(_ repo: CloudRepo, machineID: String, after lastEventID: String) -> AsyncStream<CloudFeedEvent>
    func me() async throws -> CloudMe
    func putPresence(_ repo: CloudRepo, deviceID: String, device: CloudDevice, items: [CloudPresenceItem]) async throws -> [CloudViewer]
    func registerPush(_ repo: CloudRepo, _ device: CloudPushDevice) async throws
    func unregisterPush(_ repo: CloudRepo, deviceID: String) async throws
}

extension CloudClient: CloudAPI {}

/// GitHub's device flow, as the phone uses it: signing in, and renewing the 8-hour access token
/// with the refresh token. GitHubDeviceFlow is the real one.
public protocol GitHubAuth: Sendable {
    func start() async throws -> GitHubDeviceCode
    func tokens(for code: GitHubDeviceCode) async throws -> GitHubTokens
    func refresh(_ refreshToken: String) async throws -> GitHubTokens
}

extension GitHubDeviceFlow: GitHubAuth {}

/// Makes the client for a cloud address and an access token; nil when the address is no cloud
/// address.
typealias ClientMaker = @Sendable (URL, String) -> (any CloudAPI)?

/// The phone's way to the cloud: the client for the stored address and tokens, renewing the
/// access token when it is due or when the cloud says GitHub refused it. When GitHub ends the
/// sign-in for good, it forgets the tokens and sends the person back to signing in.
@MainActor
public final class CloudLink {
    let credentials: CredentialStore
    private let auth: any GitHubAuth
    private let makeClient: ClientMaker
    private let now: @Sendable () -> Date
    /// Runs once, when the sign-in has ended, with the words saying why.
    var onSignedOut: (String) -> Void = { _ in }

    /// A client and the access token it signs with.
    struct Client {
        let accessToken: String
        let api: any CloudAPI
    }

    /// The client for the stored access token; made again when the token changes.
    private var current: Client?
    /// The refresh under way, which every call that needs one waits on, so a burst of refused
    /// calls costs one refresh.
    private var refreshing: Task<GitHubTokens, Error>?
    /// Set once the sign-in ended or the app let go of this link: nothing it does afterwards
    /// touches the stored sign-in or sends the person anywhere.
    private(set) var ended = false

    init(credentials: CredentialStore, auth: any GitHubAuth, makeClient: @escaping ClientMaker,
         now: @escaping @Sendable () -> Date = { Date() }) {
        self.credentials = credentials
        self.auth = auth
        self.makeClient = makeClient
        self.now = now
    }

    /// Runs work with the client, refreshing the access token first when it is due. When the
    /// cloud says GitHub refused the token, it refreshes once and runs work again.
    func call<T: Sendable>(_ work: (any CloudAPI) async throws -> T) async throws -> T {
        let used = try await client()
        do {
            return try await work(used.api)
        } catch CloudError.signInAgain {
            let fresh = try await renewed(after: used)
            do {
                return try await work(fresh.api)
            } catch CloudError.signInAgain {
                // Refused with a token GitHub just handed out: only signing in again helps.
                throw endSignIn()
            }
        }
    }

    /// The client to use now and the access token it signs with, refreshing a token that is
    /// due first.
    func client() async throws -> Client {
        guard let tokens = credentials.tokens else { throw endSignIn() }
        if tokens.needsRefresh(at: now()), !tokens.refreshToken.isEmpty {
            return try client(for: try await refresh(tokens))
        }
        return try client(for: tokens)
    }

    /// A client with a renewed token, for a call the cloud refused with refused's token. Another
    /// call may have renewed it meanwhile; that token is used then, with no second refresh.
    func renewed(after refused: Client) async throws -> Client {
        guard let tokens = credentials.tokens else { throw endSignIn() }
        if tokens.accessToken != refused.accessToken { return try client(for: tokens) }
        guard !tokens.refreshToken.isEmpty else { throw endSignIn() }
        return try client(for: try await refresh(tokens))
    }

    /// The words to show for a failed call.
    static func text(_ error: Error) -> String {
        (error as? LocalizedError)?.errorDescription ?? error.localizedDescription
    }

    /// Lets go: the app moved on, so nothing this link does afterwards sends the person anywhere.
    func stop() { ended = true }

    // MARK: Internals

    private func client(for tokens: GitHubTokens) throws -> Client {
        if let current, current.accessToken == tokens.accessToken { return current }
        guard let url = credentials.cloudURL, let api = makeClient(url, tokens.accessToken) else {
            throw endSignIn()
        }
        let made = Client(accessToken: tokens.accessToken, api: api)
        current = made
        return made
    }

    /// Trades the refresh token for new tokens and stores them; one refresh at a time. A refresh
    /// GitHub turns down ends the sign-in; one that fails on the way (no network) is only an error.
    private func refresh(_ tokens: GitHubTokens) async throws -> GitHubTokens {
        if let refreshing { return try await refreshing.value }
        let auth = self.auth
        let task = Task { try await auth.refresh(tokens.refreshToken) }
        refreshing = task
        defer { refreshing = nil }
        do {
            let fresh = try await task.value
            // The app may have signed out, and someone in again, while GitHub answered.
            guard !ended else { throw CancellationError() }
            try credentials.saveTokens(fresh)
            return fresh
        } catch GitHubSignInError.refreshRejected {
            throw endSignIn(GitHubSignInError.refreshRejected)
        }
    }

    /// Ends the sign-in: forgets the tokens and sends the person back to signing in, once.
    /// Returns error, for throwing.
    @discardableResult
    func endSignIn(_ error: Error = CloudError.signInAgain) -> Error {
        guard !ended else { return error }
        ended = true
        credentials.forgetTokens()
        current = nil
        onSignedOut(Self.text(error))
        return error
    }
}

extension CloudLink.Client: SecretRedacting {
    public var redactedFields: [(String, Any)] { [("accessToken", redacted(accessToken))] }
}

extension CloudLink: @MainActor SecretRedacting {
    public var redactedFields: [(String, Any)] { [("credentials", credentials), ("ended", ended)] }
}
