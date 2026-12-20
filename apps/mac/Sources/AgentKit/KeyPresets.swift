import Foundation

/// The two keymap presets, Vim (the default) and Classic, and the keymap in force.
///
/// The presets are copies of internal/config/keymap_vim.json and keymap_classic.json, the files the
/// daemon and the CLI read. KeyPresetTests compares them with those files, so the app and the CLI
/// cannot drift apart: change a preset in the JSON file and here together.
public enum KeyPresets {
    public static let vimStyle = "vim"
    public static let classicStyle = "classic"

    /// Vim: hjkl, gg/G, ctrl+d/u, sequences like gt, dd, cw and ga, : for the palette and :q to quit.
    public static let vim: [String: [String]] = [
        "analytics": ["ga", "shift+cmd+t"],
        "back": ["ctrl+\\"],
        "bottom": ["G", "end"],
        "budget": ["gb"],
        "close": ["dd"],
        "command": [":"],
        "compare": ["alt+cmd+n"],
        "doctor": ["shift+cmd+o"],
        "down": ["j", "down"],
        "feedback": ["!"],
        "half_down": ["ctrl+d", "pgdown"],
        "half_up": ["ctrl+u", "pgup"],
        "help": ["?", "cmd+/"],
        "hints": [";"],
        "history": ["gh", "shift+cmd+y"],
        "insert": ["i"],
        "memory": ["gm"],
        "model": ["shift+cmd+m"],
        "new": ["o", "cmd+n"],
        "new_background": ["shift+cmd+n"],
        "new_job": ["O", "shift+cmd+j"],
        "next": ["gt", "cmd+]"],
        "open": ["enter", "l"],
        "palette": ["cmd+k"],
        "prev": ["gT", "cmd+["],
        "quick": ["shift+cmd+k"],
        "quit": [":q", "cmd+q"],
        "refresh": ["r"],
        "rename": ["cw"],
        "retry": ["."],
        "search": ["/"],
        "search_next": ["n"],
        "search_prev": ["N"],
        "settings": ["gs", "cmd+,"],
        "ship": ["p", "shift+cmd+g"],
        "sidebar": ["h", "\\", "cmd+\\"],
        "text_normal": ["esc", "ctrl+["],
        "todos": ["gd", "shift+cmd+d"],
        "top": ["gg", "home"],
        "up": ["k", "up"],
        "usage": ["gu"],
        "work_page_next": ["alt+cmd+]"],
        "work_page_prev": ["alt+cmd+["],
    ]

    /// Classic: the single letters the app had before Vim became the default.
    public static let classic: [String: [String]] = [
        "analytics": ["t", "shift+cmd+t"],
        "back": ["ctrl+\\"],
        "bottom": ["G", "end"],
        "budget": ["b"],
        "close": ["x"],
        "command": [":"],
        "compare": ["v", "alt+cmd+n"],
        "doctor": ["shift+cmd+o"],
        "down": ["j", "down"],
        "feedback": ["!"],
        "half_down": ["ctrl+d", "pgdown"],
        "half_up": ["ctrl+u", "pgup"],
        "help": ["?", "cmd+/"],
        "hints": [";"],
        "history": ["h", "shift+cmd+y"],
        "memory": ["m"],
        "model": ["c", "shift+cmd+m"],
        "new": ["n", "cmd+n"],
        "new_background": ["N", "shift+cmd+n"],
        "new_job": ["shift+cmd+j"],
        "next": ["cmd+]"],
        "open": ["enter", "l"],
        "palette": ["cmd+k"],
        "prev": ["cmd+["],
        "quick": ["a", "shift+cmd+k"],
        "quit": ["q", "cmd+q"],
        "refresh": ["r"],
        "rename": ["e"],
        "retry": ["f"],
        "search": ["/", "i"],
        "settings": ["s", "cmd+,"],
        "ship": ["p", "shift+cmd+g"],
        "sidebar": ["\\", "cmd+\\"],
        "text_normal": ["esc", "ctrl+["],
        "todos": ["d", "shift+cmd+d"],
        "top": ["gg", "home"],
        "up": ["k", "up"],
        "usage": ["u"],
        "work_page_next": ["alt+cmd+]"],
        "work_page_prev": ["alt+cmd+["],
    ]

    /// The preset of a key style: "classic" is Classic, anything else (empty included) is Vim, as in the daemon.
    public static func preset(_ style: String) -> [String: [String]] {
        style == classicStyle ? classic : vim
    }

    /// The key style a setting names: "classic" or "vim" (the default).
    public static func style(_ setting: String) -> String {
        setting == classicStyle ? classicStyle : vimStyle
    }

    /// The keymap in force: the preset of `style` with the user's overrides laid over it.
    public static func effective(style: String, overrides: [String: [String]]) -> [String: [String]] {
        mergeKeymap(preset(style), overrides.filter { !$0.value.isEmpty })
    }

    /// Bindings two or more actions of `map` share, each with its actions sorted. Empty when none clash.
    public static func clashes(_ map: [String: [String]]) -> [String: [String]] {
        var owners: [String: Set<String>] = [:]
        for (action, keys) in map { for k in keys { owners[k, default: []].insert(action) } }
        return owners.filter { $0.value.count > 1 }.mapValues { $0.sorted() }
    }

    /// Vim's n and N: the row after (or before) `current` in `ids`, going round at the ends. The list
    /// shows only the rows that match the search, so every row is a match. nil when nothing is searched.
    public static func searchStep(_ ids: [String], from current: String?, forward: Bool, query: String) -> String? {
        guard !query.trimmingCharacters(in: .whitespaces).isEmpty, !ids.isEmpty else { return nil }
        guard let current, let i = ids.firstIndex(of: current) else { return forward ? ids.first : ids.last }
        return ids[(i + (forward ? 1 : ids.count - 1)) % ids.count]
    }
}

/// Key names and labels in keymap notation ("j", "N", "gg", "enter", "shift+cmd+n", "ctrl+\\").
public enum KeyNames {
    /// Keys with a name of more than one letter, which are single keys, not sequences.
    public static let named: Set<String> = ["enter", "esc", "tab", "up", "down", "left", "right", "home", "end",
                                            "pgup", "pgdown", "space", "backspace"]

    /// True for a key pressed without ⌘, ⌃ or ⌥: a letter, a symbol or a named key.
    public static func isPlain(_ binding: String) -> Bool {
        !binding.contains("cmd+") && !binding.contains("ctrl+") && !binding.contains("alt+") && !binding.contains("opt+")
    }

    /// True for a binding of two or more plain keys typed in a row, like gg, gt, dd or :q.
    public static func isSequence(_ binding: String) -> Bool {
        binding.count > 1 && !binding.contains("+") && !named.contains(binding)
    }

    /// How a binding is shown: "⏎", "j", "gg", "⇧⌘N", "⌃\\".
    public static func label(_ binding: String) -> String {
        if binding == "enter" { return "⏎" }
        if isPlain(binding) { return binding }
        var parts = binding.split(separator: "+", omittingEmptySubsequences: false).map(String.init)
        var key = parts.popLast() ?? ""
        // "ctrl++" would split into an empty last part; the key is the "+" itself.
        if key.isEmpty, binding.hasSuffix("+") { key = "+"; parts = parts.filter { !$0.isEmpty } }
        var out = ""
        if parts.contains("ctrl") { out += "⌃" }
        if parts.contains("alt") || parts.contains("opt") { out += "⌥" }
        if parts.contains("shift") { out += "⇧" }
        if parts.contains("cmd") { out += "⌘" }
        return out + (key.count == 1 ? key.uppercased() : key)
    }
}

/// Multi-key bindings: gg, gt, dd, cw, ga, :q. A key that begins a longer binding waits for the next
/// key and fires nothing on its own. If it is a binding too (":" opens the palette, ":q" quits), it
/// fires when the wait times out or when the next key does not continue the sequence.
///
/// Pure: the caller runs the timer and calls `timeout` when it fires.
public struct KeySequencer: Sendable {
    /// The keys typed so far toward a sequence; empty when none is under way.
    public private(set) var pending = ""

    /// How long a started sequence waits for its next key, in seconds.
    public static let waitSeconds: Double = 0.9

    public init() {}

    /// True while a started sequence waits for its next key: the caller arms the timer.
    public var waiting: Bool { !pending.isEmpty }

    /// Feeds one key (keymap notation) and returns the actions it fires, in order. Empty while a
    /// sequence waits, and when the key is bound to nothing. When a key breaks a waiting sequence, the
    /// sequence's own action (if it has one) comes first, then the key is read afresh.
    public mutating func feed(_ key: String, in map: [String: [String]]) -> [String] {
        let typed = pending + key
        let canExtend = key.count == 1 && KeyNames.isPlain(key)
        if canExtend, Self.continues(typed, in: map) {
            pending = typed
            return []
        }
        if pending.isEmpty || canExtend, let action = Self.action(for: typed, in: map) {
            pending = ""
            return [action]
        }
        guard !pending.isEmpty else { return [] }
        let broken = pending
        pending = ""
        return (Self.action(for: broken, in: map).map { [$0] } ?? []) + feed(key, in: map)
    }

    /// The wait ran out: the waiting keys fire their own action, if they have one, and the sequence ends.
    public mutating func timeout(in map: [String: [String]]) -> String? {
        let typed = pending
        pending = ""
        return typed.isEmpty ? nil : Self.action(for: typed, in: map)
    }

    /// Drops a waiting sequence without firing anything (a sheet opened, the focus moved).
    public mutating func reset() { pending = "" }

    /// The action bound to exactly `typed`. When two actions share it (a clash the Keys pane warns
    /// about), the first by name wins, so the choice never depends on dictionary order.
    public static func action(for typed: String, in map: [String: [String]]) -> String? {
        map.filter { $0.value.contains(typed) }.keys.sorted().first
    }

    /// True when some binding is a longer sequence that starts with `typed`.
    public static func continues(_ typed: String, in map: [String: [String]]) -> Bool {
        map.values.contains { $0.contains { KeyNames.isSequence($0) && $0.count > typed.count && $0.hasPrefix(typed) } }
    }
}
