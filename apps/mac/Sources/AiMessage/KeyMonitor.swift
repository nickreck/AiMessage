import AgentKit
import AppKit
import SwiftUI

/// Single-key shortcuts for the session list, plus Ctrl-\ to leave a terminal.
/// Keys only act in the main window, with no sheet up and no text field being typed in.
@MainActor
final class ListKeyMonitor {
    private var token: Any?
    private weak var window: NSWindow?

    func install(window: NSWindow?, model: AppModel) {
        guard let window, window !== self.window else { return }
        self.window = window
        if let token { NSEvent.removeMonitor(token) }
        token = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { [weak self] event in
            let handled = MainActor.assumeIsolated { self?.handle(event, model: model) ?? false }
            return handled ? nil : event
        }
    }

    private func handle(_ event: NSEvent, model: AppModel) -> Bool {
        if KeyGate.textPopoverOpen { return false }
        // ⌘= (the unshifted + key) and the keypad's ⌘+ zoom in too; the menu only matches ⌘⇧=. ⌘+ and ⌘− themselves come from the menu.
        let zoomMods = event.modifierFlags.intersection([.command, .shift, .option, .control])
        if zoomMods == .command, event.charactersIgnoringModifiers == "=" || event.keyCode == 69 {
            model.zoomIn()
            return true
        }
        if KeyGate.route(event) { return true }
        guard let window, event.window === window, window.attachedSheet == nil, model.sheet == nil else { return false }
        guard let key = Self.name(event) else { return false }
        let map = model.keymap

        if map["back"]?.contains(key) == true, model.open != nil || model.selectedID != nil {
            model.toggleOverview()
            return true
        }
        guard model.open == nil else { return false }

        if let responder = window.firstResponder, responder is NSText || responder is NSTextField {
            // A page that has its own text boxes (Home answers decisions inline, a request has a message box) keeps the typing.
            if !model.developerView, !model.searchActive, !SidebarID.isSession(model.selectedID) {
                if key == "esc" {
                    window.makeFirstResponder(nil)
                    return true
                }
                return false
            }
            if model.searchActive {
                if key == "esc" {
                    model.query = ""
                    window.makeFirstResponder(nil)
                    return true
                }
                if map["down"]?.contains(key) == true && !Keymap.isPlainLetter(key) || key == "down" { model.move(1); return true }
                if map["up"]?.contains(key) == true && !Keymap.isPlainLetter(key) || key == "up" { model.move(-1); return true }
                return false
            }
            window.makeFirstResponder(nil)
        }

        if key == "esc" {
            guard !model.query.isEmpty else { return false }
            model.query = ""
            return true
        }
        if let moved = move(key, model: model, map: map) { return moved }
        guard let action = map.first(where: { Keymap.isListKey(key) && $0.value.contains(key) })?.key else { return false }
        return perform(action, model: model)
    }

    private var pendingKeys = ""

    /// Row movement from the keymap: down, up, top, bottom and the half pages. nil when the key is none of them.
    private func move(_ key: String, model: AppModel, map: [String: [String]]) -> Bool? {
        let typed = pendingKeys
        pendingKeys = ""
        for action in ["top", "bottom", "half_down", "half_up", "down", "up"] {
            let s = Keymap.step(action, key: key, pending: typed, in: map)
            if s.hit {
                switch action {
                case "top": model.selectEdge(first: true)
                case "bottom": model.selectEdge(first: false)
                case "half_down": model.move(6)
                case "half_up": model.move(-6)
                case "down": model.move(1)
                default: model.move(-1)
                }
                return true
            }
            if !s.pending.isEmpty { pendingKeys = s.pending; return true }
        }
        return nil
    }

    private func perform(_ action: String, model: AppModel) -> Bool {
        let current = model.selected
        switch action {
        case "open": if let id = model.selectedID { model.openItem(id) }
        case "new": if model.developerView { model.present(.newSession(background: false, compare: false)) } else { model.newRequest() }
        case "new_background": if model.developerView { model.present(.newSession(background: true, compare: false)) } else { return false }
        case "quick": if model.developerView { model.openQuick() } else { return false }
        case "developer": model.toggleViewMode()
        case "compare": if model.developerView { model.present(.newSession(background: false, compare: true)) } else { return false }
        case "ship": if let id = current?.id { model.present(.ship(id)) }
        case "model": if let s = current, s.canChangeModel { model.present(.changeModel(s.id)) }
        case "rename": if let id = current?.id { model.present(.rename(id)) }
        case "close": if let id = current?.id { model.close(id) }
        case "retry": if let id = current?.id { model.retry(id) }
        case "history": model.present(.history)
        case "analytics", "budget", "usage": model.present(.analytics)
        case "memory": model.present(.memory)
        case "todos": model.present(.todos)
        case "doctor": model.present(.doctor)
        case "help": model.present(.help)
        case "palette": model.present(.palette)
        case "feedback": model.present(.issue)
        case "refresh": Task { await model.reload() }
        case "search": model.focusSearch = true
        case "sidebar": model.showPage()
        case "settings": model.openSettings?()
        case "quit": NSApp.terminate(nil)
        default: return false
        }
        return true
    }

    /// The key in keymap notation: "j", "N", "enter", "ctrl+\\".
    static func name(_ event: NSEvent) -> String? {
        let mods = event.modifierFlags.intersection([.command, .option, .control])
        if mods.contains(.command) || mods.contains(.option) { return nil }
        switch event.keyCode {
        case 36, 76: return mods.isEmpty ? "enter" : nil
        case 53: return "esc"
        case 125: return "down"
        case 126: return "up"
        case 123: return mods.isEmpty ? "left" : nil
        case 124: return mods.isEmpty ? "right" : nil
        case 51: return mods.isEmpty ? "backspace" : nil
        default: break
        }
        if mods.contains(.control) {
            guard let c = event.charactersIgnoringModifiers?.lowercased(), !c.isEmpty else { return nil }
            return "ctrl+" + c
        }
        guard let c = event.characters, c.count == 1 else { return nil }
        return c
    }
}

/// Hands a SwiftUI view its NSWindow.
struct WindowAccessor: NSViewRepresentable {
    let found: (NSWindow?) -> Void

    func makeNSView(context: Context) -> NSView {
        let v = NSView()
        DispatchQueue.main.async { [weak v] in found(v?.window) }
        return v
    }

    func updateNSView(_ v: NSView, context: Context) {
        DispatchQueue.main.async { [weak v] in found(v?.window) }
    }
}
