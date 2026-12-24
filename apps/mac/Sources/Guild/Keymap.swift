import AgentKit
import AppKit
import SwiftUI

/// Action names, titles and bindings. The bindings are the shared presets (AgentKit KeyPresets, the same
/// as internal/config/keymap_vim.json and keymap_classic.json), so the CLI and the app share one keymap.
enum Keymap {
    /// The Vim preset: the keys of a new install.
    static let defaults: [String: [String]] = KeyPresets.vim

    static let titles = KeyTitles.byAction

    /// One line under each action in Settings.
    static let details: [String: String] = [
        "new": "Start an errand in a project: one agent works on it straight away.",
        "new_job": "Describe a commission. A master makes the plan, you approve it, then it is built, reviewed and tested.",
        "new_background": "Start an errand without opening it.",
        "quick": "Describe a problem, attach screenshots or a recording, and let an agent solve it in the background.",
        "compare": "Run Claude and Grok on the same prompt.", "open": "Open the highlighted row.",
        "ship": "Commit, push and open a pull request.", "model": "Switch the model of the highlighted errand.",
        "rename": "Rename the highlighted errand.", "close": "Close the highlighted errand.",
        "history": "Past and closed errands.", "retry": "Restart a stopped errand.",
        "budget": "Open spend and limits.", "usage": "Open usage.", "analytics": "Spend, usage and hours.",
        "settings": "Open Settings.", "refresh": "Reload everything from the daemon.", "help": "List the keys.",
        "quit": "Quit Guild. :q is typed like in Vim.", "feedback": "Report an issue.", "memory": "Search shared memory.",
        "todos": "Open the to-do list.", "doctor": "Check the setup.", "palette": "Go to or do anything.",
        "sidebar": "Back out of a page to the Work page, with every commission and errand.",
        "back": "Switch between an errand's chat or terminal and its overview. Also detaches the CLI.",
        "next": "Open the next commission or errand.", "prev": "Open the previous commission or errand.",
        "work_page_next": "On a commission, jump to the next section: what needs you, deliverables, agents, plan, pieces, activity and so on.",
        "work_page_prev": "On a commission, jump to the previous section.",
        "search": "Search the list you are in.",
        "search_next": "Go to the next row that matches the search.",
        "search_prev": "Go to the previous row that matches the search.",
        "insert": "Put the cursor in the box to type a new commission or errand.",
        "down": "Next row, or scroll down.",
        "up": "Previous row, or scroll up.", "top": "First row, or scroll to the top.",
        "bottom": "Last row, or scroll to the bottom.", "half_down": "Half a page down.",
        "half_up": "Half a page up.", "hints": "Label every control in the window; type a label to click it.",
        "command": "Opens the command palette, like : in Vim.",
        "text_normal": "In a text box, go from typing to Vim's normal mode.",
    ]

    /// The sections of the Keys pane, in order.
    static let groups: [(title: String, icon: String, actions: [String])] = [
        ("Move", "arrow.up.and.down", ["down", "up", "top", "bottom", "half_down", "half_up", "sidebar", "open",
                                       "search", "search_next", "search_prev"]),
        ("Items", "list.bullet.clipboard", ["next", "prev", "new", "new_job", "insert", "close", "ship", "rename", "retry",
                                            "new_background", "quick", "compare", "model", "work_page_next", "work_page_prev"]),
        ("Panels", "rectangle.stack", ["analytics", "todos", "memory", "history", "settings", "budget", "usage", "doctor",
                                       "feedback", "back"]),
        ("Commands", "command", ["command", "palette", "quit", "help", "hints", "refresh"]),
        ("Typing", "keyboard", ["text_normal"]),
    ]

    /// Used by lists and scrolling for one action at a time. `pending` is the keys typed so far toward a
    /// sequence; returns whether `key` finishes a binding of `action`, and the new pending text (empty
    /// unless `key` continues a sequence of `action`).
    static func step(_ action: String, key: String, pending: String, in map: [String: [String]]) -> (hit: Bool, pending: String) {
        let typed = pending + key
        var partial = false
        for b in map[action] ?? [] {
            if b == typed { return (true, "") }
            if KeyNames.isSequence(b), b.count > typed.count, b.hasPrefix(typed) { partial = true }
        }
        return (false, partial ? typed : "")
    }

    /// A plain one-character key, like j, as opposed to an arrow or a modifier combination.
    static func isPlainLetter(_ key: String) -> Bool { key.count == 1 }

    static var names: Set<String> { KeyNames.named }

    /// The binding a key press makes, in keymap notation ("n", "N", "shift+cmd+n", "ctrl+\\", "pgdown").
    static func binding(from event: NSEvent) -> String? {
        let named: [UInt16: String] = [36: "enter", 76: "enter", 53: "esc", 48: "tab", 126: "up", 125: "down", 123: "left",
                                       124: "right", 115: "home", 119: "end", 116: "pgup", 121: "pgdown", 49: "space", 51: "backspace"]
        let mods = event.modifierFlags.intersection([.command, .shift, .control, .option])
        var key: String
        if let n = named[event.keyCode] { key = n } else {
            guard let c = event.charactersIgnoringModifiers, c.count == 1, let ch = c.first, !ch.isNewline else { return nil }
            key = String(ch).lowercased()
            // A shifted plain letter or symbol is its own key ("N", "?"): no modifier shown.
            if mods == [.shift] || mods.isEmpty, let typed = event.characters, typed.count == 1 { key = typed }
        }
        var out: [String] = []
        let plainShift = mods == [.shift] && key.count == 1 && named[event.keyCode] == nil
        if mods.contains(.control) { out.append("ctrl") }
        if mods.contains(.option) { out.append("alt") }
        if mods.contains(.shift) && !plainShift { out.append("shift") }
        if mods.contains(.command) { out.append("cmd") }
        if mods.contains(.control) || mods.contains(.command) || mods.contains(.option) { key = key.lowercased() }
        return (out + [key]).joined(separator: "+")
    }

    /// Single keys pressed in the list, without command/option.
    static func isListKey(_ binding: String) -> Bool { KeyNames.isPlain(binding) }

    static func label(_ binding: String) -> String { KeyNames.label(binding) }

    static func shortcut(_ binding: String) -> KeyboardShortcut? {
        guard !isListKey(binding) else { return nil }
        var parts = binding.split(separator: "+").map(String.init)
        guard let key = parts.popLast(), key.count == 1, let ch = key.first else { return nil }
        var mods: EventModifiers = []
        if parts.contains("cmd") { mods.insert(.command) }
        if parts.contains("shift") { mods.insert(.shift) }
        if parts.contains("ctrl") { mods.insert(.control) }
        if parts.contains("alt") || parts.contains("opt") { mods.insert(.option) }
        return KeyboardShortcut(KeyEquivalent(Character(ch.lowercased())), modifiers: mods)
    }
}

extension View {
    /// Attaches the keymap's modifier shortcut for an action, if it has one.
    @ViewBuilder
    func shortcut(_ action: String, in keymap: [String: [String]]) -> some View {
        if let sc = keymap[action]?.lazy.compactMap(Keymap.shortcut).first {
            keyboardShortcut(sc)
        } else {
            self
        }
    }
}
