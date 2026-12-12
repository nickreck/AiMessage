import SwiftUI

/// Action names and default bindings mirror config.DefaultKeymap so the CLI and app share one keymap.
enum Keymap {
    static let defaults: [String: [String]] = [
        "new": ["n", "cmd+n"],
        "new_background": ["N", "shift+cmd+n"],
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
        "search": ["/"],
    ]

    static let titles: [String: String] = [
        "new": "New session", "new_background": "New session in background", "compare": "Compare Claude and Grok",
        "open": "Open session", "ship": "Ship", "model": "Change model", "rename": "Rename", "close": "Close session",
        "history": "History", "retry": "Retry", "budget": "Budget", "usage": "Usage", "analytics": "Analytics",
        "settings": "Settings", "refresh": "Refresh", "help": "Help", "quit": "Quit", "feedback": "Report issue",
        "memory": "Memory", "todos": "To-dos", "doctor": "Doctor", "palette": "Command palette",
        "sidebar": "Toggle sidebar", "back": "Back to list", "next": "Next session", "prev": "Previous session",
        "search": "Search",
    ]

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
