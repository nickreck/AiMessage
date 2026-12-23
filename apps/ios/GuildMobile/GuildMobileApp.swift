import GuildMobileKit
import SwiftUI
import UserNotifications

/// Hosts GuildMobileKit's RootView; everything else lives in the package.
@main
struct GuildMobileApp: App {
    @UIApplicationDelegateAdaptor(PushDelegate.self) private var delegate

    var body: some Scene {
        WindowGroup {
            RootView(app: delegate.app)
        }
    }
}

/// Hands iOS's push callbacks to the app: the token, a notification arriving while the app is
/// open, and a tap on one.
final class PushDelegate: NSObject, UIApplicationDelegate, UNUserNotificationCenterDelegate {
    @MainActor let app = GuildApp.live(info: Bundle.main.infoDictionary ?? [:])

    func application(_ application: UIApplication, didFinishLaunchingWithOptions options: [UIApplication.LaunchOptionsKey: Any]? = nil) -> Bool {
        UNUserNotificationCenter.current().delegate = self
        return true
    }

    func application(_ application: UIApplication, didRegisterForRemoteNotificationsWithDeviceToken token: Data) {
        Task { @MainActor in await app.push.didRegister(deviceToken: token) }
    }

    /// iOS calls the notification delegate on the main thread.
    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, willPresent notification: UNNotification,
                                            withCompletionHandler completionHandler: @escaping (UNNotificationPresentationOptions) -> Void) {
        nonisolated(unsafe) let done = completionHandler
        nonisolated(unsafe) let info = notification.request.content.userInfo
        MainActor.assumeIsolated { done(app.push.showsBanner(info) ? [.banner, .sound] : []) }
    }

    nonisolated func userNotificationCenter(_ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse,
                                            withCompletionHandler completionHandler: @escaping () -> Void) {
        nonisolated(unsafe) let done = completionHandler
        nonisolated(unsafe) let info = response.notification.request.content.userInfo
        MainActor.assumeIsolated {
            app.push.tapped(info)
            done()
        }
    }
}
