import AgentKit
import Foundation
import Observation

/// What the app reads from its Info.plist.
public struct AppConfiguration: Equatable, Sendable {
    /// The Guild GitHub App's client id, for the device flow. It is public.
    public let githubClientID: String
    /// The cloud address that ships with the app, so nobody types it; empty until the first deploy,
    /// when the sign-in screen asks for it.
    public let cloudURL: String

    public init(info: [String: Any]) {
        func value(_ key: String) -> String { (info[key] as? String ?? "").trimmingCharacters(in: .whitespacesAndNewlines) }
        githubClientID = value("GuildGitHubClientID")
        cloudURL = value("GuildCloudURL")
    }

    /// The device flow for the client id; nil without one.
    public var auth: (any GitHubAuth)? { githubClientID.isEmpty ? nil : GitHubDeviceFlow(clientID: githubClientID) }
}

/// The app as a whole: which screen shows (sign in, or the repos' work) and what sends the person
/// back to signing in.
@MainActor
@Observable
public final class GuildApp {
    public enum Screen {
        case signIn(SignInModel)
        case home(HomeModel)
    }

    public private(set) var screen: Screen
    /// The phone's own settings, kept through signing out.
    public let settings: SettingsModel

    @ObservationIgnored let credentials: CredentialStore
    @ObservationIgnored private let configuration: AppConfiguration
    @ObservationIgnored private let auth: (any GitHubAuth)?
    @ObservationIgnored private let makeClient: ClientMaker
    @ObservationIgnored private let now: @Sendable () -> Date

    init(credentials: CredentialStore, settings: SettingsModel, configuration: AppConfiguration, auth: (any GitHubAuth)?,
         makeClient: @escaping ClientMaker, now: @escaping @Sendable () -> Date = { Date() }) {
        self.credentials = credentials
        self.settings = settings
        self.configuration = configuration
        self.auth = auth
        self.makeClient = makeClient
        self.now = now
        screen = Self.screen(credentials: credentials, configuration: configuration, auth: auth, makeClient: makeClient,
                             now: now, notice: nil)
        attach(screen)
    }

    /// The app on a phone: the Keychain, UserDefaults, GitHub and the cloud.
    public static func live(info: [String: Any]) -> GuildApp {
        let configuration = AppConfiguration(info: info)
        return GuildApp(credentials: CredentialStore(secrets: KeychainStore(), defaults: .standard),
                        settings: SettingsModel(defaults: .standard), configuration: configuration, auth: configuration.auth,
                        makeClient: { url, token in CloudClient(baseURL: url.absoluteString, token: token) })
    }

    /// Moves to the screen that fits what is stored. notice says why the person is back.
    private func route(notice: String?) {
        if case .home(let home) = screen { home.stop() }
        screen = Self.screen(credentials: credentials, configuration: configuration, auth: auth, makeClient: makeClient,
                             now: now, notice: notice)
        attach(screen)
    }

    /// The screen for what is stored: the tokens, the cloud's address and a way to renew the
    /// tokens mean Home; anything less means signing in.
    private static func screen(credentials: CredentialStore, configuration: AppConfiguration, auth: (any GitHubAuth)?,
                               makeClient: @escaping ClientMaker, now: @escaping @Sendable () -> Date,
                               notice: String?) -> Screen {
        guard let auth, credentials.tokens != nil, credentials.cloudURL != nil else {
            return .signIn(SignInModel(auth: auth, credentials: credentials, defaultAddress: configuration.cloudURL,
                                       notice: notice))
        }
        return .home(HomeModel(link: CloudLink(credentials: credentials, auth: auth, makeClient: makeClient, now: now)))
    }

    /// Points the screen's way out back at the app.
    private func attach(_ screen: Screen) {
        switch screen {
        case .signIn(let model): model.onSignedIn = { [weak self] in self?.route(notice: nil) }
        case .home(let home): home.link.onSignedOut = { [weak self] in self?.route(notice: $0) }
        }
    }

    /// The app came back to the foreground or the network changed: the feeds may be dead
    /// without knowing it, so open them again and catch up.
    public func resume() async {
        guard case .home(let home) = screen else { return }
        await home.resume()
    }

    /// Signs out: forgets the tokens, the cloud's address and the added repos.
    public func signOut() {
        credentials.signOut()
        route(notice: nil)
    }
}

/// A page Home opens, with its model made for the audience Settings holds.
enum OpenPage {
    case commission(CommissionModel)
    case errand(ChatModel)
}

extension GuildApp {
    /// The page destination opens over home, showing as much technical detail as the person's
    /// audience asks for.
    func page(_ destination: Destination, in home: HomeModel) -> OpenPage {
        switch destination {
        case .commission(let repo, let id):
            return .commission(CommissionModel(repo: repo, id: id, home: home, audience: settings.audience))
        case .errand(let repo, let id):
            return .errand(ChatModel(repo: repo, sessionID: id, home: home, audience: settings.audience))
        }
    }
}
