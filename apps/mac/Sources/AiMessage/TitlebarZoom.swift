import AppKit

/// Double-clicking empty titlebar/toolbar space zooms the window, like every other Mac app.
/// The toolbar's hosted SwiftUI content and the titlebar accessory swallow the system's own
/// handling, so a local monitor does it for any double-click in the titlebar band that
/// didn't land on a real control. Honours the "Double-click a window's title bar to" setting.
@MainActor
final class TitlebarZoom {
    static let shared = TitlebarZoom()
    private var monitor: Any?
    private var windows = Set<ObjectIdentifier>()

    func install(on window: NSWindow) {
        windows.insert(ObjectIdentifier(window))
        guard monitor == nil else { return }
        monitor = NSEvent.addLocalMonitorForEvents(matching: .leftMouseDown) { [weak self] event in
            guard event.clickCount == 2, let self, let window = event.window,
                  self.windows.contains(ObjectIdentifier(window)), Self.inTitlebar(event, window),
                  !Self.onControl(event, window) else { return event }
            switch UserDefaults.standard.string(forKey: "AppleActionOnDoubleClick") {
            case "None": break
            case "Minimize": window.performMiniaturize(nil)
            default: window.performZoom(nil)
            }
            return nil
        }
    }

    private static func inTitlebar(_ event: NSEvent, _ window: NSWindow) -> Bool {
        event.locationInWindow.y >= window.contentLayoutRect.maxY
    }

    /// True when the click is on a real AppKit control (toolbar button, menu, field).
    private static func onControl(_ event: NSEvent, _ window: NSWindow) -> Bool {
        guard let frame = window.contentView?.superview,
              var view = frame.hitTest(frame.convert(event.locationInWindow, from: nil)) else { return false }
        while true {
            if view is NSControl || view is NSTextView { return true }
            guard let up = view.superview else { return false }
            view = up
        }
    }
}
