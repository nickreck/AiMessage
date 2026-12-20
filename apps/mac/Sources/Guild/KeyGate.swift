import AgentKit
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
        // A domain expert's menus leave out the items that only show keys (Keyboard Shortcuts), and their
        // ⌘ shortcuts with them; the keys still work, so they are run here.
        if !suspended, event.window != nil, let binding = Keymap.binding(from: event),
           let action = KeyHints.hiddenMenuAction(binding, keymap: AppModel.shared.keymap, audience: AppModel.shared.audience) {
            if action == "help", AppModel.shared.sheet != .help { AppModel.shared.present(.help) }
            return true
        }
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

        // The key hints (;), the palette (:) and :q. ":" waits for a q; it opens the palette when the wait runs
        // out or the next key is another one.
        if model.sheet != .palette || command.waiting, event.timestamp != lastStamp {
            lastStamp = event.timestamp
            let keys = ownKeys(map)
            let fired = command.feed(key, in: keys)
            if command.waiting {
                armTimeout(window, keys)
                return true
            }
            commandTimeout?.cancel()
            if !fired.isEmpty {
                fired.forEach { run($0, in: window) }
                return true
            }
        }
        return scroll(key, in: window, map: map)
    }

    // MARK: Hints, palette and :q

    /// The actions the gate runs itself, in every window outside a text box and a terminal.
    static let ownActions = ["hints", "command"]
    private static var command = KeySequencer()
    private static var commandTimeout: DispatchWorkItem?
    /// The list monitors call `route` too: a key already seen is not fed twice.
    private static var lastStamp: TimeInterval = -1

    /// The gate's bindings: the hints and the palette, plus the quit sequences (:q). A single-key quit
    /// (Classic's q) stays the list's, so it never quits from a sheet.
    private static func ownKeys(_ map: [String: [String]]) -> [String: [String]] {
        var keys: [String: [String]] = [:]
        for action in ownActions { keys[action] = map[action] }
        keys["quit"] = (map["quit"] ?? []).filter(KeyNames.isSequence)
        return keys
    }

    private static func armTimeout(_ window: NSWindow, _ keys: [String: [String]]) {
        commandTimeout?.cancel()
        let work = DispatchWorkItem { [weak window] in
            MainActor.assumeIsolated {
                guard let window, let action = command.timeout(in: keys) else { return }
                run(action, in: window)
            }
        }
        commandTimeout = work
        DispatchQueue.main.asyncAfter(deadline: .now() + KeySequencer.waitSeconds, execute: work)
    }

    private static func run(_ action: String, in window: NSWindow) {
        switch action {
        case "hints": Hints.shared.begin(in: window)
        case "command": if AppModel.shared.sheet != .palette { AppModel.shared.present(.palette) }
        case "quit": NSApp.terminate(nil)
        default: break
        }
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
