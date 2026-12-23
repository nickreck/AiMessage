import AgentKit
import AppKit
import UserNotifications

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate, UNUserNotificationCenterDelegate {
    private var model: AppModel { AppModel.shared }

    func applicationDidFinishLaunching(_ notification: Notification) {
        LayoutLoopWatch.install()
        if Bundle.main.bundleIdentifier != nil {
            let center = UNUserNotificationCenter.current()
            center.delegate = self
            NotifyCategories.shared.restore()
            center.requestAuthorization(options: [.alert, .sound, .badge]) { _, _ in }
        }
        let nc = NotificationCenter.default
        // Anything that changes whether the user can see a session: focus, hide, and window state.
        for name in [NSApplication.didBecomeActiveNotification, NSApplication.didResignActiveNotification,
                     NSApplication.didHideNotification, NSApplication.didUnhideNotification,
                     NSWindow.willCloseNotification, NSWindow.didMiniaturizeNotification,
                     NSWindow.didDeminiaturizeNotification, NSWindow.didChangeOcclusionStateNotification] {
            nc.addObserver(forName: name, object: nil, queue: .main) { _ in
                MainActor.assumeIsolated { AppModel.shared.appActivityChanged() }
            }
        }
        KeyGate.install()
        Task { await model.boot() }
        Snapshot.runIfAsked()
    }

    /// Closing the last window always quits (asking first if sessions are running); Guild
    /// only stays in the background when the user picks "Quit When Finished".
    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool { true }

    func applicationShouldHandleReopen(_ sender: NSApplication, hasVisibleWindows flag: Bool) -> Bool {
        if !flag { showMainWindow() }
        return true
    }

    private var prompting = false

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        if model.daemonQuit { return .terminateNow }
        // Another Guild app shares this daemon: leave it running rather than closing that app too.
        let me = ProcessInfo.processInfo.processIdentifier
        let others = NSRunningApplication.runningApplications(withBundleIdentifier: "com.nickreck.guild")
            .filter { $0.processIdentifier != me && !$0.isTerminated }.count
        if !QuitPolicy.stopsDaemon(otherGuildApps: others) { return .terminateNow }
        if prompting { return .terminateCancel }
        let busy = model.busySessions
        if busy.isEmpty {
            model.quitDaemon { NSApp.reply(toApplicationShouldTerminate: true) }
            return .terminateLater
        }
        prompting = true
        QuitPrompt.show(busy: busy) { [weak self] choice in
            self?.prompting = false
            switch choice {
            case .whenFinished:
                AppModel.shared.quitDaemon(whenIdle: true) { NSApp.reply(toApplicationShouldTerminate: true) }
            case .now:
                AppModel.shared.quitDaemon { NSApp.reply(toApplicationShouldTerminate: true) }
            case .cancel:
                NSApp.reply(toApplicationShouldTerminate: false)
            }
        }
        return .terminateLater
    }

    func showMainWindow() {
        NSApp.activate()
        if let window = NSApp.windows.first(where: { $0.canBecomeMain && $0.identifier?.rawValue.hasPrefix("main") == true }) {
            window.makeKeyAndOrderFront(nil)
        } else {
            model.openWindow?()
        }
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter, willPresent notification: UNNotification
    ) async -> UNNotificationPresentationOptions {
        [.banner, .sound]
    }

    nonisolated func userNotificationCenter(
        _ center: UNUserNotificationCenter, didReceive response: UNNotificationResponse
    ) async {
        let content = response.notification.request.content
        let info = content.userInfo
        let id = info["session"] as? String ?? ""
        let work = info["work"] as? String ?? ""
        let prompt = (info["prompt"] as? [String: Any]).flatMap { NotifyPrompt(userInfo: $0) }
        let title = content.title
        let typed = (response as? UNTextInputNotificationResponse)?.userText
        let action = response.actionIdentifier
        switch action {
        case UNNotificationDismissActionIdentifier:
            return
        case UNNotificationDefaultActionIdentifier:
            await MainActor.run {
                self.showMainWindow()
                AppModel.shared.openNoticeTarget(workID: work, sessionID: id)
            }
        default:
            // One of our buttons: answer in place, and leave the window alone.
            guard let prompt else { return }
            await AppModel.shared.answerFromNotification(prompt, action: action, text: typed, title: title)
        }
    }
}
