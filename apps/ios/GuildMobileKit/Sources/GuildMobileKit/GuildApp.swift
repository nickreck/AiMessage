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
    /// This phone's push registration and what a notification opens.
    public let push: PushRegistrar
    /// The item a tapped notification names, until Home opens it.
    public var opening: Destination?
    /// Where Mend a PR reads a repo's open pull requests: GitHub, asked by the phone itself.
    @ObservationIgnored let pulls: any GitHubPulls

    @ObservationIgnored let credentials: CredentialStore
    @ObservationIgnored private let configuration: AppConfiguration
    @ObservationIgnored private let auth: (any GitHubAuth)?
    @ObservationIgnored private let makeClient: ClientMaker
    @ObservationIgnored private let now: @Sendable () -> Date
    @ObservationIgnored private let cloud: HomePushCloud

    init(credentials: CredentialStore, settings: SettingsModel, configuration: AppConfiguration, auth: (any GitHubAuth)?,
         makeClient: @escaping ClientMaker, pulls: any GitHubPulls = GitHubGraphQLPulls(),
         centre: any NotificationCentre = NoNotifications(), defaults: UserDefaults = .standard,
         now: @escaping @Sendable () -> Date = { Date() }) {
        self.credentials = credentials
        self.pulls = pulls
        self.settings = settings
        self.configuration = configuration
        self.auth = auth
        self.makeClient = makeClient
        self.now = now
        let cloud = HomePushCloud()
        push = PushRegistrar(cloud: cloud, centre: centre, defaults: defaults, deviceID: { credentials.phoneID },
                             teammates: settings.notifyTeammates)
        self.cloud = cloud
        screen = Self.screen(credentials: credentials, configuration: configuration, auth: auth, makeClient: makeClient,
                             now: now, notice: nil)
        attach(screen)
        wirePush()
    }

    /// The app on a phone: the Keychain, UserDefaults, GitHub and the cloud.
    public static func live(info: [String: Any]) -> GuildApp {
        let configuration = AppConfiguration(info: info)
        return GuildApp(credentials: CredentialStore(secrets: KeychainStore(), defaults: .standard),
                        settings: SettingsModel(defaults: .standard), configuration: configuration, auth: configuration.auth,
                        makeClient: { url, token in CloudClient(baseURL: url.absoluteString, token: token) },
                        pulls: GitHubGraphQLPulls(), centre: SystemNotifications())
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
        case .home(let home):
            home.link.onSignedOut = { [weak self] in self?.route(notice: $0) }
            cloud.home = home
            Task { await push.becameActive() }
            followRepos(of: home)
        }
    }

    /// Connects push to the app: what a tap opens, what is on screen, and the teammates setting.
    private func wirePush() {
        push.onOpen = { [weak self] destination in
            if case .home = self?.screen { self?.opening = destination }
        }
        push.viewing = { [weak self] in
            guard case .home(let home) = self?.screen, let target = home.reporter.target else { return nil }
            return Destination(target)
        }
        settings.onNotifyTeammatesChange = { [push] on in Task { await push.setTeammates(on) } }
    }

    /// Puts the push registrations again whenever the repos followed change.
    private func followRepos(of home: HomeModel) {
        withObservationTracking {
            _ = home.repos
        } onChange: { [weak self, weak home] in
            Task { @MainActor in
                guard let self, let home, case .home(let current) = self.screen, current === home else { return }
                await self.push.register()
                self.followRepos(of: home)
            }
        }
    }

    /// The app came back to the foreground or the network changed: the feeds may be dead
    /// without knowing it, so open them again and catch up.
    public func resume() async {
        guard case .home(let home) = screen else { return }
        async let active: Void = push.becameActive()
        await home.resume()
        await active
    }

    /// Signs out: puts away what the phone showed and stops its notifications while the sign-in
    /// still holds, then forgets the tokens, the cloud's address and the added repos.
    public func signOut() async {
        if case .home(let home) = screen {
            await home.stopAndSettle()
            await push.unregister()
        }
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

/// Push's way to the cloud: the repos of the Home on screen, and its link.
@MainActor
final class HomePushCloud: PushCloud {
    weak var home: HomeModel?

    var repos: [CloudRepo] { home?.repos ?? [] }

    func register(_ repo: CloudRepo, _ device: CloudPushDevice) async throws {
        try await home?.link.call { try await $0.registerPush(repo, device) }
    }

    func unregister(_ repo: CloudRepo, deviceID: String) async throws {
        try await home?.link.call { try await $0.unregisterPush(repo, deviceID: deviceID) }
    }
}

extension Destination {
    /// The page a presence target names.
    init?(_ target: PresenceReporter.Target) {
        switch target.kind {
        case CloudKind.work: self = .commission(repo: target.repo, id: target.id)
        case CloudKind.session: self = .errand(repo: target.repo, id: target.id)
        default: return nil
        }
    }
}
