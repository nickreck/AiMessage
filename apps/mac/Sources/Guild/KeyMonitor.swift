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
            sequence.reset()
            model.toggleOverview()
            return true
        }
        // An open job page keeps its keys (its involvement slider takes h and l); ⌘\ backs out of it from the menu.
        guard model.open == nil else { sequence.reset(); return false }
        let typing = window.firstResponder.map { $0 is NSText || $0 is NSTextField } ?? false

        if typing {
            sequence.reset()
            // A focused text box (the start box, a job's message box, an inline answer) keeps its keys; Esc leaves it.
            if !model.searchActive, !SidebarID.isSession(model.selectedID) {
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
            sequence.reset()
            guard !model.query.isEmpty else { return false }
            model.query = ""
            return true
        }
        let keys = Self.listKeys(map)
        let fired = sequence.feed(key, in: keys)
        if sequence.waiting {
            armTimeout(model: model, keys: keys)
            return true
        }
        timeout?.cancel()
        var handled = false
        for action in fired where perform(action, model: model) { handled = true }
        return handled
    }

    /// Multi-key bindings (gg, gt, dd, cw, ga…) under way; a lone g, d or c fires nothing.
    private var sequence = KeySequencer()
    private var timeout: DispatchWorkItem?

    /// The bindings the list acts on. The palette (:), :q and the key hints (;) are KeyGate's, which sees
    /// every key first in every window.
    static func listKeys(_ map: [String: [String]]) -> [String: [String]] {
        var keys = map
        for action in KeyGate.ownActions { keys[action] = nil }
        if let quit = keys["quit"] { keys["quit"] = quit.filter { !KeyNames.isSequence($0) } }
        return keys
    }

    private func armTimeout(model: AppModel, keys: [String: [String]]) {
        timeout?.cancel()
        let work = DispatchWorkItem { [weak self, weak model] in
            MainActor.assumeIsolated {
                guard let self, let model else { return }
                if let action = self.sequence.timeout(in: keys) { _ = self.perform(action, model: model) }
            }
        }
        timeout = work
        DispatchQueue.main.asyncAfter(deadline: .now() + KeySequencer.waitSeconds, execute: work)
    }

    private func perform(_ action: String, model: AppModel) -> Bool {
        let current = model.selected
        switch action {
        case "down": model.move(1)
        case "up": model.move(-1)
        case "top": model.selectEdge(first: true)
        case "bottom": model.selectEdge(first: false)
        case "half_down": model.move(6)
        case "half_up": model.move(-6)
        case "next": model.cycleOpen(1)
        case "prev": model.cycleOpen(-1)
        case "work_page_next", "work_page_prev":
            guard model.shownWorkID != nil else { return false }
            model.stepWorkSection(action == "work_page_next" ? 1 : -1)
        case "search_next", "search_prev":
            guard let id = KeyPresets.searchStep(model.navIDs, from: model.selectedID, forward: action == "search_next",
                                                 query: model.query) else { return false }
            model.selectedID = id
        case "open": if let id = model.selectedID { model.openItem(id) }
        case "new": model.newTask()
        case "new_job": model.newRequest()
        case "insert": model.startTyping()
        case "new_background": model.present(.newSession(background: true, compare: false))
        case "quick": model.openQuick()
        case "compare": model.present(.newSession(background: false, compare: true))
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
