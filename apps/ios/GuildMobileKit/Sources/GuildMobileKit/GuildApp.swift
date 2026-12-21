import AgentKit
import Foundation
import Observation

/// What the app reads from its Info.plist.
public struct AppConfiguration: Equatable, Sendable {
    /// The GitHub OAuth App's client id for the device flow. Empty in the repo: the owner fills
    /// it in, and until then only pasting a token is offered.
    public let githubClientID: String

    public init(info: [String: Any]) {
        githubClientID = (info["GuildGitHubClientID"] as? String ?? "").trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// The device flow for the client id; nil without one.
    public var deviceFlow: (any DeviceSignIn)? { githubClientID.isEmpty ? nil : GitHubDeviceFlow(clientID: githubClientID) }
}

/// Opens the transport to a paired Mac with the GitHub token.
public typealias Connector = (Pairing, String) -> any DaemonTransport

/// The app as a whole: which screen shows (sign in, pair, or the Mac's work) and what sends the
/// person back to signing in or pairing.
@MainActor
@Observable
public final class GuildApp {
    public enum Screen {
        case signIn(SignInModel)
        case pair(PairModel)
        case home(HomeModel)
    }

    public private(set) var screen: Screen

    @ObservationIgnored let credentials: CredentialStore
    @ObservationIgnored private let deviceFlow: (any DeviceSignIn)?
    @ObservationIgnored private let deviceName: String
    @ObservationIgnored private let pair: Pairer
    @ObservationIgnored private let connect: Connector
    @ObservationIgnored private let wait: Wait

    init(credentials: CredentialStore, deviceFlow: (any DeviceSignIn)?, deviceName: String, pair: @escaping Pairer,
         connect: @escaping Connector, wait: @escaping Wait) {
        self.credentials = credentials
        self.deviceFlow = deviceFlow
        self.deviceName = deviceName
        self.pair = pair
        self.connect = connect
        self.wait = wait
        screen = Self.screen(credentials: credentials, deviceFlow: deviceFlow, deviceName: deviceName, pair: pair,
                             connect: connect, wait: wait, notice: nil)
        attach(screen)
    }

    /// The app on a phone: the Keychain, UserDefaults, GitHub and the pinned remote client.
    public static func live(info: [String: Any], deviceName: String) -> GuildApp {
        GuildApp(
            credentials: CredentialStore(secrets: KeychainStore(), defaults: .standard),
            deviceFlow: AppConfiguration(info: info).deviceFlow,
            deviceName: deviceName,
            pair: { link, name, token in try await RemoteDaemonClient.pair(link, deviceName: name, githubToken: token) },
            connect: { pairing, token in
                RemoteDaemonClient(hosts: pairing.mac.hosts, port: pairing.mac.port, deviceToken: pairing.deviceToken,
                                   githubToken: token, fingerprint: pairing.mac.fingerprint)
            },
            wait: { try await Task.sleep(for: $0) })
    }

    /// The connection to the Mac while Home shows.
    public var connection: MacConnection? {
        if case .home(let home) = screen { return home.connection }
        return nil
    }

    /// The paired Mac, for the Mac screen.
    public var pairedMac: PairedMac? { credentials.pairing?.mac }

    /// Moves to the screen that fits what is stored. notice says why the person is back.
    private func route(notice: String?) {
        connection?.stop()
        screen = Self.screen(credentials: credentials, deviceFlow: deviceFlow, deviceName: deviceName, pair: pair,
                             connect: connect, wait: wait, notice: notice)
        attach(screen)
    }

    /// The screen for what is stored: no GitHub token means signing in, no pairing means pairing,
    /// and both mean following the Mac.
    private static func screen(credentials: CredentialStore, deviceFlow: (any DeviceSignIn)?, deviceName: String,
                               pair: @escaping Pairer, connect: Connector, wait: @escaping Wait, notice: String?) -> Screen {
        guard let token = credentials.githubToken else {
            return .signIn(SignInModel(flow: deviceFlow, credentials: credentials, notice: notice))
        }
        guard let pairing = credentials.pairing else {
            return .pair(PairModel(credentials: credentials, githubToken: token, deviceName: deviceName, notice: notice,
                                   pair: pair))
        }
        return .home(HomeModel(connection: MacConnection(transport: connect(pairing, token), wait: wait)))
    }

    /// Points the screen's way out back at the app, and starts following the Mac on Home.
    private func attach(_ screen: Screen) {
        switch screen {
        case .signIn(let model):
            model.onSignedIn = { [weak self] in self?.route(notice: nil) }
        case .pair(let model):
            model.onPaired = { [weak self] in self?.route(notice: nil) }
            model.onRefused = { [weak self] in self?.refused($0) }
        case .home(let home):
            home.connection.onRefused = { [weak self] in self?.refused($0) }
            home.connection.start()
        }
    }

    /// The Mac refused a sign-in. A refused GitHub token means signing in again, and the pairing
    /// stays; a refused device token means this phone's pairing is gone, so it pairs again.
    func refused(_ part: RemoteAuthPart) {
        switch part {
        case .github: credentials.forgetGitHubToken()
        case .device: credentials.forgetPairing()
        }
        route(notice: RemoteError.unauthorized(part: part).errorDescription)
    }

    /// The app came back to the foreground or the network changed: the stream may be dead
    /// without knowing it, so open it again and refresh Home.
    public func resume() async {
        guard case .home(let home) = screen else { return }
        home.connection.reconnect()
        await home.reload()
    }

    /// A guild://pair link opened from outside the app, such as the Camera app scanning the Mac's
    /// QR code. It pairs when the app is waiting to pair, and is ignored otherwise.
    public func open(_ url: URL) async {
        guard case .pair(let model) = screen else { return }
        await model.pair(with: url.absoluteString)
    }

    /// Unpairs this phone from its Mac. The Mac still lists it until it is revoked there.
    public func forgetMac() {
        credentials.forgetPairing()
        route(notice: nil)
    }

    /// Signs out of GitHub; the pairing stays.
    public func signOut() {
        credentials.forgetGitHubToken()
        route(notice: nil)
    }
}
