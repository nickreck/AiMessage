import AgentKit
import Foundation
import Observation
import os
import UIKit
import UserNotifications

/// Whether the phone may show notifications.
public enum PushPermission: Equatable, Sendable {
    /// iOS has not been asked yet.
    case notAsked
    case granted
    case denied
    /// There is no notification centre to ask (previews and tests).
    case unavailable
}

/// What the phone's notification centre does for push: say whether Guild may notify, ask, and
/// have iOS hand over this phone's token.
@MainActor
public protocol NotificationCentre {
    func permission() async -> PushPermission
    /// Asks iOS; true when the person allowed notifications.
    func requestPermission() async -> Bool
    /// Asks iOS for this phone's token; it arrives through PushRegistrar.didRegister.
    func registerForRemote()
}

/// The cloud as push needs it: the repos followed and the two calls.
protocol PushCloud: Sendable {
    @MainActor var repos: [CloudRepo] { get }
    func register(_ repo: CloudRepo, _ device: CloudPushDevice) async throws
    func unregister(_ repo: CloudRepo, deviceID: String) async throws
}

/// A notification centre that does nothing, for an app with no push.
struct NoNotifications: NotificationCentre {
    func permission() async -> PushPermission { .unavailable }
    func requestPermission() async -> Bool { false }
    func registerForRemote() {}
}

/// iOS's own notification centre.
struct SystemNotifications: NotificationCentre {
    func permission() async -> PushPermission {
        switch await UNUserNotificationCenter.current().notificationSettings().authorizationStatus {
        case .notDetermined: return .notAsked
        case .denied: return .denied
        default: return .granted
        }
    }

    func requestPermission() async -> Bool {
        (try? await UNUserNotificationCenter.current().requestAuthorization(options: [.alert, .sound])) ?? false
    }

    func registerForRemote() { UIApplication.shared.registerForRemoteNotifications() }
}

/// The commission or errand a notification is about, from its payload.
struct PushTarget: Equatable {
    let destination: Destination

    /// Nil for a payload without a followable repo, a known kind and an id.
    init?(userInfo: [AnyHashable: Any]) {
        guard let slug = userInfo["repo"] as? String, let repo = CloudRepo(slug),
              let kind = userInfo["kind"] as? String, let id = userInfo["id"] as? String, !id.isEmpty
        else { return nil }
        switch kind {
        case CloudKind.work: destination = .commission(repo: repo, id: id)
        case CloudKind.session: destination = .errand(repo: repo, id: id)
        default: return nil
        }
    }
}

/// Keeps this phone's push registration in every repo followed, and routes what a notification
/// opens. The cloud forgets a registration 30 days after its last put, so it puts again at every
/// launch, every return to the foreground, every new token and every change of repos or of the
/// teammates setting.
@MainActor
@Observable
public final class PushRegistrar {
    /// Whether iOS lets Guild notify; Settings says so when the person turned it off.
    public private(set) var permission: PushPermission = .unavailable
    /// Whether the plain explanation was answered, so iOS is asked only from Settings after it.
    public private(set) var explained: Bool
    /// Whether the plain explanation shows, before iOS asks. Once answered it never shows again.
    public var explaining = false

    /// Opens the destination a tapped notification names.
    @ObservationIgnored var onOpen: (Destination) -> Void = { _ in }
    /// The item on screen, so a notification about it shows no banner.
    @ObservationIgnored var viewing: () -> Destination? = { nil }

    @ObservationIgnored private let cloud: any PushCloud
    @ObservationIgnored private let centre: any NotificationCentre
    @ObservationIgnored private let defaults: UserDefaults
    @ObservationIgnored private let deviceID: () -> String
    @ObservationIgnored private let environment: CloudPushDevice.Environment
    @ObservationIgnored private let timeout: Duration
    @ObservationIgnored private let wait: @Sendable (Duration) async throws -> Void
    /// This phone's APNs token in hex, once iOS has handed it over.
    @ObservationIgnored private var token: String?
    @ObservationIgnored private var teammates: Bool
    private nonisolated static let log = Logger(subsystem: "dev.guild.mobile", category: "push")

    /// The UserDefaults key: set once the explanation was answered.
    static let explainedKey = "guild.pushExplained"

    init(cloud: any PushCloud, centre: any NotificationCentre, defaults: UserDefaults, deviceID: @escaping () -> String,
         teammates: Bool, environment: CloudPushDevice.Environment = PushRegistrar.buildEnvironment,
         timeout: Duration = .seconds(3), wait: @escaping @Sendable (Duration) async throws -> Void = { try await Task.sleep(for: $0) }) {
        self.cloud = cloud
        self.centre = centre
        self.defaults = defaults
        explained = defaults.bool(forKey: Self.explainedKey)
        self.deviceID = deviceID
        self.teammates = teammates
        self.environment = environment
        self.timeout = timeout
        self.wait = wait
    }

    /// The APNs server this build's tokens belong to.
    static var buildEnvironment: CloudPushDevice.Environment {
        #if DEBUG
        return .sandbox
        #else
        return .production
        #endif
    }

    /// The app launched or came to the foreground: asks to explain the first time, asks iOS for
    /// the token again and puts the registrations again.
    public func becameActive() async {
        permission = await centre.permission()
        if permission == .notAsked, !explained { explaining = true }
        if permission == .granted { centre.registerForRemote() }
        await register()
    }

    /// The person answered the explanation: iOS asks only after a yes, and nothing asks again.
    public func answerExplanation(allow: Bool) async {
        explaining = false
        explained = true
        defaults.set(true, forKey: Self.explainedKey)
        if allow { _ = await centre.requestPermission() }
        permission = await centre.permission()
        if permission == .granted { centre.registerForRemote() }
    }

    /// Whether Settings offers to ask iOS: the person said "Not now" and iOS was never asked.
    public var canAskFromSettings: Bool { permission == .notAsked && explained }

    /// What Settings says when iOS has notifications off for Guild; nil otherwise.
    public var deniedNotice: String? {
        permission == .denied ? "Notifications are off for Guild. Turn them on in iOS Settings." : nil
    }

    /// iOS handed over this phone's token.
    public func didRegister(deviceToken: Data) async {
        token = deviceToken.map { String(format: "%02x", $0) }.joined()
        await register()
    }

    /// The teammates setting changed.
    public func setTeammates(_ on: Bool) async {
        teammates = on
        await register()
    }

    /// Puts this phone's registration in every repo followed. A repo that fails is logged and
    /// the next put tries again.
    func register() async {
        guard let token else { return }
        let device = CloudPushDevice(deviceID: deviceID(), token: token, environment: environment, teammates: teammates)
        for repo in cloud.repos {
            do { try await cloud.register(repo, device) } catch {
                Self.log.warning("Push registration in \(repo.slug, privacy: .public) failed: \(error.localizedDescription, privacy: .public)")
            }
        }
    }

    /// Stops notifications in every repo followed, before the sign-in goes. All the calls share one
    /// short deadline, and a failure is logged: signing out must not hang on the network.
    func unregister() async {
        let id = deviceID()
        let repos = cloud.repos, cloud = self.cloud, wait = self.wait, limit = timeout
        await withTaskGroup(of: Bool.self) { group in
            for repo in repos {
                group.addTask {
                    do { try await cloud.unregister(repo, deviceID: id) } catch {
                        Self.log.warning("Push unregistration in \(repo.slug, privacy: .public) failed: \(error.localizedDescription, privacy: .public)")
                    }
                    return true
                }
            }
            group.addTask {
                try? await wait(limit)
                return false
            }
            var left = repos.count
            for await finished in group {
                if !finished { Self.log.warning("Push unregistration gave up after the deadline") }
                left -= finished ? 1 : 0
                if left == 0 || !finished { break }
            }
            group.cancelAll()
        }
    }

    /// Whether a notification that arrives while the app is open shows a banner: not when its
    /// item is the one on screen.
    public func showsBanner(_ userInfo: [AnyHashable: Any]) -> Bool {
        guard let target = PushTarget(userInfo: userInfo) else { return true }
        return NotifyRoute.route(enabled: true, windowShowing: false, viewingTarget: target.destination == viewing()) == .system
    }

    /// The person tapped a notification: its item opens. A payload that names none does nothing.
    public func tapped(_ userInfo: [AnyHashable: Any]) {
        guard let target = PushTarget(userInfo: userInfo) else { return }
        onOpen(target.destination)
    }
}
