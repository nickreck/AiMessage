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
        guard let window, event.window === window, window.attachedSheet == nil, model.sheet == nil else { return false }
        guard let key = Self.name(event) else { return false }
        let map = model.keymap

        if map["back"]?.contains(key) == true, model.open != nil {
            model.back()
            return true
        }
        guard model.open == nil else { return false }

        if let responder = window.firstResponder, responder is NSText || responder is NSTextField {
            if model.searchActive {
                if key == "esc" {
                    model.query = ""
                    window.makeFirstResponder(nil)
                    return true
                }
                if key == "down" || key == "up" {
                    model.move(key == "down" ? 1 : -1)
                    return true
                }
                return false
            }
            window.makeFirstResponder(nil)
        }

        switch key {
        case "j", "down": model.move(1); return true
        case "k", "up": model.move(-1); return true
        case "esc":
            guard !model.query.isEmpty else { return false }
            model.query = ""
            return true
        default:
            break
        }
        guard let action = map.first(where: { Keymap.isListKey(key) && $0.value.contains(key) })?.key else { return false }
        return perform(action, model: model)
    }

    private func perform(_ action: String, model: AppModel) -> Bool {
        let current = model.selected
        switch action {
        case "open": if let id = current?.id { model.openSession(id) }
        case "new": model.present(.newSession(background: false, compare: false))
        case "new_background": model.present(.newSession(background: true, compare: false))
        case "compare": model.present(.newSession(background: false, compare: true))
        case "ship": if let id = current?.id { model.present(.ship(id)) }
        case "model": if let id = current?.id { model.present(.changeModel(id)) }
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
        case "search":
            model.columns = .all
            model.focusSearch = true
        case "sidebar": model.columns = model.columns == .detailOnly ? .all : .detailOnly
        case "settings": NSApp.sendAction(Selector(("showSettingsWindow:")), to: nil, from: nil)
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
