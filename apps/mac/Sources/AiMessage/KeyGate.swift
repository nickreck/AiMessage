import AppKit
import SwiftUI

/// The one place keys are routed first, in every window (main, sheets, Settings): key hints while
/// they are up, Vim inside text boxes, then the keys that work anywhere outside a text box
/// (hints, the command palette, scrolling where there is no list to move in).
/// The list monitors call `route` too, so the order never depends on which monitor runs first.
@MainActor
enum KeyGate {
    private static var token: Any?
    private static var pending = ""
    /// True while Settings records a new binding: every key is the recorder's.
    static var suspended = false
    /// True while a popover with a text box is open (Quick start): its window may not be key, and
    /// letters typed into it must never reach the single-key shortcuts of the main window.
    static var textPopoverOpen = false
    /// Windows where a list owns j and k, so scrolling must not.
    private static var listWindows: [ObjectIdentifier: Int] = [:]

    static func install() {
        guard token == nil else { return }
        token = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            MainActor.assumeIsolated { route(event) } ? nil : event
        }
    }

    static func listAppeared(_ w: NSWindow?) { if let w { listWindows[ObjectIdentifier(w), default: 0] += 1 } }
    static func listGone(_ w: NSWindow?) {
        guard let w else { return }
        let id = ObjectIdentifier(w)
        listWindows[id] = max((listWindows[id] ?? 1) - 1, 0)
    }

    static func route(_ event: NSEvent) -> Bool {
        guard !suspended, !textPopoverOpen, let window = event.window, window.isKeyWindow, let key = ListKeys.name(event) else { return false }
        let model = AppModel.shared
        let map = model.keymap

        if Hints.shared.active { return Hints.shared.handle(key) }

        let typing = window.firstResponder.map { $0 is NSText || $0 is NSTextField } ?? false
        if typing {
            // Vim handles the text box. The search box in the list has its own Esc and arrows.
            return VimText.shared.handle(event, key: key, map: map)
        }
        if VimText.shared.label != "" { VimText.shared.blurred() }

        // Inside a session the terminal gets every key except the one that leaves it.
        let inTerminal = model.open != nil && window.attachedSheet == nil && model.sheet == nil && window.isMainWindow
        if inTerminal { return false }

        if map["hints"]?.contains(key) == true {
            Hints.shared.begin(in: window)
            return true
        }
        if map["command"]?.contains(key) == true, model.sheet != .palette {
            model.present(.palette)
            return true
        }
        return scroll(key, in: window, map: map)
    }

    // MARK: Scrolling

    private static func scroll(_ key: String, in window: NSWindow, map: [String: [String]]) -> Bool {
        // The session list owns the keys in the main window; so does any list on screen.
        if (listWindows[ObjectIdentifier(window)] ?? 0) > 0 { return false }
        if window.isMainWindow && window.attachedSheet == nil && AppModel.shared.sheet == nil { return false }
        guard let sv = bestScrollView(in: window) else { return false }

        for action in ["top"] {
            let s = Keymap.step(action, key: key, pending: pending, in: map)
            if s.hit { pending = ""; scrollTo(sv, top: true); return true }
            if !s.pending.isEmpty { pending = s.pending; return true }
        }
        pending = ""
        let h = sv.contentView.bounds.height
        if map["down"]?.contains(key) == true { scrollBy(sv, 48) }
        else if map["up"]?.contains(key) == true { scrollBy(sv, -48) }
        else if map["half_down"]?.contains(key) == true { scrollBy(sv, h / 2) }
        else if map["half_up"]?.contains(key) == true { scrollBy(sv, -h / 2) }
        else if map["bottom"]?.contains(key) == true { scrollTo(sv, top: false) }
        else { return false }
        return true
    }

    private static func bestScrollView(in window: NSWindow) -> NSScrollView? {
        var best: NSScrollView?
        var area: CGFloat = 0
        func walk(_ v: NSView) {
            if let s = v as? NSScrollView, !s.isHidden, s.documentView != nil {
                let a = s.bounds.width * s.bounds.height
                let scrollable = (s.documentView?.bounds.height ?? 0) > s.contentView.bounds.height + 1
                if scrollable, a > area { best = s; area = a }
            }
            v.subviews.forEach(walk)
        }
        if let c = window.contentView { walk(c) }
        return best
    }

    private static func scrollBy(_ sv: NSScrollView, _ dy: CGFloat) {
        guard let doc = sv.documentView else { return }
        let clip = sv.contentView
        let flipped = doc.isFlipped
        let maxY = max(doc.bounds.height - clip.bounds.height, 0)
        var y = clip.bounds.origin.y + (flipped ? dy : -dy)
        y = min(max(y, 0), maxY)
        clip.scroll(to: NSPoint(x: clip.bounds.origin.x, y: y))
        sv.reflectScrolledClipView(clip)
    }

    private static func scrollTo(_ sv: NSScrollView, top: Bool) {
        guard let doc = sv.documentView else { return }
        let clip = sv.contentView
        let maxY = max(doc.bounds.height - clip.bounds.height, 0)
        let y: CGFloat = (top == doc.isFlipped) ? 0 : maxY
        clip.scroll(to: NSPoint(x: clip.bounds.origin.x, y: y))
        sv.reflectScrolledClipView(clip)
    }
}
