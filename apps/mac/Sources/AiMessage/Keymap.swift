import AppKit
import SwiftUI

/// Action names and default bindings mirror config.DefaultKeymap so the CLI and app share one keymap.
enum Keymap {
    static let defaults: [String: [String]] = [
        "new": ["n", "cmd+n"],
        "new_background": ["N", "shift+cmd+n"],
        "quick": ["a", "shift+cmd+k"],
        "developer": ["shift+cmd+u"],
        "compare": ["v"],
        "open": ["enter", "l"],
        "ship": ["p", "shift+cmd+g"],
        "model": ["c", "shift+cmd+m"],
        "rename": ["e"],
        "close": ["x"],
        "history": ["h", "shift+cmd+y"],
        "retry": ["f"],
        "budget": ["b"],
        "usage": ["u"],
        "analytics": ["t", "shift+cmd+t"],
        "settings": ["s", "cmd+,"],
        "refresh": ["r"],
        "help": ["?", "cmd+/"],
        "quit": ["q", "cmd+q"],
        "feedback": ["!"],
        "memory": ["m"],
        "todos": ["d", "shift+cmd+d"],
        "doctor": ["shift+cmd+o"],
        "palette": ["cmd+k"],
        "sidebar": ["\\", "cmd+\\"],
        "back": ["ctrl+\\"],
        "next": ["cmd+]"],
        "prev": ["cmd+["],
        "search": ["/", "i"],
        "down": ["j", "down"],
        "up": ["k", "up"],
        "top": ["gg", "home"],
        "bottom": ["G", "end"],
        "half_down": ["ctrl+d", "pgdown"],
        "half_up": ["ctrl+u", "pgup"],
        "hints": [";"],
        "command": [":"],
        "text_normal": ["esc", "ctrl+["],
    ]

    static let titles: [String: String] = [
        "new": "New job (Factory) or new session (Developer)", "new_background": "New session in background (Developer)",
        "quick": "Quick task (Developer)", "developer": "Switch between Factory and Developer view", "compare": "Compare Claude and Grok (Developer)",
        "open": "Open", "ship": "Ship", "model": "Change model", "rename": "Rename", "close": "Close",
        "history": "History", "retry": "Retry", "budget": "Budget", "usage": "Usage", "analytics": "Analytics",
        "settings": "Settings", "refresh": "Refresh", "help": "Help", "quit": "Quit", "feedback": "Report issue",
        "memory": "Memory", "todos": "To-dos", "doctor": "Doctor", "palette": "Command palette",
        "sidebar": "Jobs or sessions page", "back": "Session overview", "next": "Next item", "prev": "Previous item",
        "search": "Search",
        "down": "Move down", "up": "Move up", "top": "Jump to top", "bottom": "Jump to bottom",
        "half_down": "Half page down", "half_up": "Half page up", "hints": "Show key hints",
        "command": "Command palette (Vim style)", "text_normal": "Leave typing mode",
    ]

    /// One line under each action in Settings.
    static let details: [String: String] = [
        "new": "Factory view: describe what you want. A planner makes the plan, you approve it, builders do the work. Developer view: start a session in a repo.",
        "new_background": "Developer view: start a session without opening it.",
        "quick": "Developer view: describe a problem, attach screenshots or a recording, and let an agent solve it in the background.",
        "developer": "Switch the window between the Factory view and the Developer view.",
        "compare": "Developer view: run Claude and Grok on the same prompt.", "open": "Open the highlighted row.",
        "ship": "Developer view: commit, push and open a pull request.", "model": "Developer view: switch the model of the highlighted session.",
        "rename": "Developer view: rename the highlighted session.", "close": "Developer view: close the highlighted session.",
        "history": "Past and closed sessions.", "retry": "Developer view: restart a stopped session.",
        "budget": "Open spend and limits.", "usage": "Open usage.", "analytics": "Spend, usage and hours.",
        "settings": "Open Settings.", "refresh": "Reload everything from the daemon.", "help": "List the keys.",
        "quit": "Quit AiMessage.", "feedback": "Report an issue.", "memory": "Search shared memory.",
        "todos": "Open the to-do list.", "doctor": "Check the setup.", "palette": "Go to or do anything.",
        "sidebar": "Go to the Jobs page (Factory) or the Sessions page (Developer).", "back": "Switch between a session's chat or terminal and its overview. Also detaches the CLI.",
        "next": "Switch to the next row of the sidebar.", "prev": "Switch to the previous row of the sidebar.",
        "search": "Search the list you are in.", "down": "Next row, or scroll down.",
        "up": "Previous row, or scroll up.", "top": "First row, or scroll to the top. Two keys in a row.",
        "bottom": "Last row, or scroll to the bottom.", "half_down": "Half a page down.",
        "half_up": "Half a page up.", "hints": "Label every control in the window; type a label to click it.",
        "command": "Opens the command palette, like : in Vim.",
        "text_normal": "In a text box, go from typing to Vim's normal mode.",
    ]

    /// The sections of the Keys pane, in order.
    static let groups: [(title: String, icon: String, actions: [String])] = [
        ("Open and new", "list.bullet.clipboard", ["open", "new"]),
        ("View and Developer view", "terminal", ["developer", "new_background", "quick", "compare", "ship", "model", "rename", "close", "retry"]),
        ("Panels", "rectangle.stack", ["history", "todos", "memory", "analytics", "budget", "usage", "doctor", "feedback", "help", "settings", "palette", "command"]),
        ("Move", "arrow.up.and.down", ["down", "up", "top", "bottom", "half_down", "half_up", "search", "hints"]),
        ("Window", "macwindow", ["sidebar", "back", "next", "prev", "refresh", "quit"]),
        ("Typing", "keyboard", ["text_normal"]),
    ]

    /// The actions a sequence like "gg" or a single key can trigger; used by lists and scrolling.
    /// `pending` is the keys typed so far toward a sequence; returns whether `key` finishes a binding
    /// of `action`, and the new pending text (empty unless `key` starts one).
    static func step(_ action: String, key: String, pending: String, in map: [String: [String]]) -> (hit: Bool, pending: String) {
        let typed = pending + key
        var partial = false
        for b in map[action] ?? [] {
            if b == typed { return (true, "") }
            if b.count > typed.count, b.hasPrefix(typed), isListKey(b) { partial = true }
        }
        return (false, partial ? typed : "")
    }

    /// True when `key` could begin a multi-key binding of any action.
    static func startsSequence(_ key: String, in map: [String: [String]]) -> Bool {
        map.values.contains { $0.contains { $0.count > 1 && $0.hasPrefix(key) && !$0.contains("+") && !names.contains($0) } }
    }

    /// A plain one-character key, like j, as opposed to an arrow or a modifier combination.
    static func isPlainLetter(_ key: String) -> Bool { key.count == 1 }

    static let names: Set<String> = ["enter", "esc", "tab", "up", "down", "left", "right", "home", "end", "pgup", "pgdown", "space", "backspace"]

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
    static func isListKey(_ binding: String) -> Bool {
        !binding.contains("cmd+") && !binding.contains("ctrl+") && !binding.contains("alt+") && !binding.contains("opt+")
    }

    static func label(_ binding: String) -> String {
        if binding == "enter" { return "⏎" }
        if isListKey(binding) { return binding }
        var parts = binding.split(separator: "+").map(String.init)
        let key = parts.popLast() ?? ""
        var out = ""
        if parts.contains("ctrl") { out += "⌃" }
        if parts.contains("alt") || parts.contains("opt") { out += "⌥" }
        if parts.contains("shift") { out += "⇧" }
        if parts.contains("cmd") { out += "⌘" }
        return out + (key.count == 1 ? key.uppercased() : key)
    }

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
