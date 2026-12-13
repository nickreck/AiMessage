import AgentKit
import AppKit

/// Window delegate proxy: when the last main window's close button (or Cmd-W) is used and
/// "Closing the window quits agentctl" is on, quit instead of hiding. Everything else is
/// forwarded to SwiftUI's own delegate.
@MainActor
final class CloseGuard: NSObject, NSWindowDelegate {
    private static var guards: [ObjectIdentifier: CloseGuard] = [:]

    nonisolated(unsafe) private weak var original: NSWindowDelegate?
    private weak var window: NSWindow?

    static func install(on window: NSWindow) {
        guard window.identifier?.rawValue.hasPrefix("main") == true else { return }
        let key = ObjectIdentifier(window)
        if guards[key] != nil, window.delegate is CloseGuard { return }
        let g = CloseGuard()
        g.original = window.delegate
        g.window = window
        guards[key] = g
        window.delegate = g
        NotificationCenter.default.addObserver(forName: NSWindow.willCloseNotification, object: window, queue: .main) { _ in
            MainActor.assumeIsolated { _ = guards.removeValue(forKey: key) }
        }
    }

    nonisolated override func responds(to aSelector: Selector!) -> Bool {
        super.responds(to: aSelector) || (original?.responds(to: aSelector) ?? false)
    }

    nonisolated override func forwardingTarget(for aSelector: Selector!) -> Any? {
        if let original, original.responds(to: aSelector) { return original }
        return super.forwardingTarget(for: aSelector)
    }

    private func isLastMainWindow(_ window: NSWindow) -> Bool {
        !NSApp.windows.contains { other in
            other !== window && !(other is NSPanel) && !other.title.isEmpty
                && other.identifier?.rawValue.hasPrefix("main") == true
                && (other.isVisible || other.isMiniaturized)
        }
    }

    func windowShouldClose(_ sender: NSWindow) -> Bool {
        if AppDelegate.closeQuits, isLastMainWindow(sender) {
            NSApp.terminate(nil)
            return false
        }
        return original?.windowShouldClose?(sender) ?? true
    }
}

enum QuitPrompt {
    enum Choice { case whenFinished, now, cancel }

    @MainActor
    static func show(busy: [Session], completion: @escaping @MainActor (Choice) -> Void) {
        let alert = NSAlert()
        alert.alertStyle = .warning
        alert.messageText = QuitPolicy.title(names: busy.map(\.name))
        alert.informativeText = QuitPolicy.detail(items: busy.map { (name: $0.name, status: $0.status) })
        alert.addButton(withTitle: "Quit When Finished")
        let now = alert.addButton(withTitle: "Quit Now")
        now.hasDestructiveAction = true
        let cancel = alert.addButton(withTitle: "Cancel")
        cancel.keyEquivalent = "\u{1b}"
        func choice(_ response: NSApplication.ModalResponse) -> Choice {
            switch response {
            case .alertFirstButtonReturn: return .whenFinished
            case .alertSecondButtonReturn: return .now
            default: return .cancel
            }
        }
        var host = NSApp.windows.first { $0.identifier?.rawValue.hasPrefix("main") == true && $0.isVisible }
        while let sheet = host?.attachedSheet { host = sheet }
        if let host {
            alert.beginSheetModal(for: host) { response in
                MainActor.assumeIsolated { completion(choice(response)) }
            }
        } else {
            NSApp.activate()
            let response = alert.runModal()
            completion(choice(response))
        }
    }
}
