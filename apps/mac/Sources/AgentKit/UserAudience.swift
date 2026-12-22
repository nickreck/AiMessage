import Foundation

/// Who the user is, from the `audience` setting. An engineer sees every key hint and gets the technical
/// detail; a domain expert sees no key hints (every key still works) and gets plain business questions.
public enum UserAudience: String, CaseIterable, Sendable {
    case engineer
    case domainExpert = "domain_expert"

    /// The audience a setting names. Empty or unknown means engineer, as in the daemon.
    public init(setting: String) {
        self = UserAudience(rawValue: setting) ?? .engineer
    }

    /// The value saved in the `audience` setting.
    public var setting: String { rawValue }

    /// Whether key hints are shown: in tooltips, the hint bar, menus, the palette, the Keys tab and the keyboard help.
    public var showsKeys: Bool { self == .engineer }

    public var title: String {
        switch self {
        case .engineer: return "Engineer"
        case .domainExpert: return "Domain expert"
        }
    }

    /// One line under the choice, in the setup wizard and Settings.
    public var detail: String {
        switch self {
        case .engineer:
            return "I want the technical details: architecture, tests, design decisions, and keyboard shortcuts."
        case .domainExpert:
            return "I know the business; keep the technical detail out of my way."
        }
    }
}

/// Key hint text, the one place it is made: empty for a domain expert, so they never see a key.
public enum KeyHints {
    /// The labels of an action's bindings, space separated: "o ⌘N". Empty for a domain expert.
    public static func keys(_ bindings: [String], for audience: UserAudience) -> String {
        guard audience.showsKeys else { return "" }
        return bindings.map(KeyNames.label).joined(separator: " ")
    }

    /// The label of an action's first binding, or "". Empty for a domain expert.
    public static func firstKey(_ bindings: [String], for audience: UserAudience) -> String {
        guard audience.showsKeys else { return "" }
        return bindings.first.map(KeyNames.label) ?? ""
    }

    /// A key written out by hand ("⌘P", "⏎", "esc goes back"). Empty for a domain expert.
    public static func literal(_ text: String, for audience: UserAudience) -> String {
        audience.showsKeys ? text : ""
    }

    /// Menu items a domain expert does not see, because they only show keys. Their ⌘ shortcuts must still work.
    public static let hiddenMenuActions = ["help"]

    /// The action a ⌘ (or ⌃, ⌥) key press runs when its menu item is hidden from `audience`; nil when the menu
    /// shows the item (it handles the key) or the key is not one of them. Plain keys are the key monitors'.
    public static func hiddenMenuAction(_ binding: String, keymap: [String: [String]], audience: UserAudience) -> String? {
        guard !audience.showsKeys, !KeyNames.isPlain(binding) else { return nil }
        return hiddenMenuActions.first { keymap[$0]?.contains(binding) == true }
    }

    /// Tooltip text: the control's name, then its keys in brackets when they are shown.
    public static func tip(_ name: String, keys bindings: [String], for audience: UserAudience) -> String {
        bracketed(name, keys(bindings, for: audience))
    }

    /// Tooltip text for a control whose key is written out by hand: the name, then the key in brackets when keys are shown.
    public static func tip(_ name: String, literalKeys text: String, for audience: UserAudience) -> String {
        bracketed(name, literal(text, for: audience))
    }

    /// A caption: the plain sentence, then the hand-written key sentence after it when keys are shown.
    public static func caption(_ sentence: String, keys text: String, for audience: UserAudience) -> String {
        let shown = literal(text, for: audience)
        return shown.isEmpty ? sentence : sentence + " " + shown
    }

    private static func bracketed(_ name: String, _ shown: String) -> String {
        shown.isEmpty ? name : "\(name) (\(shown))"
    }
}

/// The key hints along the bottom of the window, for what is on screen. Empty for a domain expert.
public enum HintBarItems {
    public enum Place: Sendable {
        /// The list, the start box or the work page: nothing open.
        case list
        /// An open task's chat or terminal.
        case session
        /// An open job's page.
        case job
        /// Something else open (a closed task's page).
        case other
    }

    public struct Item: Equatable, Sendable {
        /// The key labels, shown as chips: one chip each.
        public let keys: [String]
        public let word: String
    }

    /// The hints for `place` with the keys of `keymap`. An action with no key is left out.
    public static func items(_ place: Place, keymap: [String: [String]], audience: UserAudience) -> [Item] {
        guard audience.showsKeys else { return [] }
        func one(_ action: String, _ word: String) -> Item? {
            keymap[action]?.first.map { Item(keys: [KeyNames.label($0)], word: word) }
        }
        func pair(_ a: String, _ b: String, _ word: String) -> Item? {
            guard let x = keymap[a]?.first, let y = keymap[b]?.first else { return nil }
            return Item(keys: [KeyNames.label(x), KeyNames.label(y)], word: word)
        }
        /// Moving between items from an open page: a page keeps its plain keys, so the ⌘ binding when there is one.
        func cycle() -> Item? {
            let next = keymap["next"] ?? [], prev = keymap["prev"] ?? []
            guard let n = next.first(where: { !KeyNames.isPlain($0) }) ?? next.first,
                  let p = prev.first(where: { !KeyNames.isPlain($0) }) ?? prev.first else { return nil }
            return Item(keys: [KeyNames.label(p), KeyNames.label(n)], word: "previous · next")
        }
        let list: [Item?]
        switch place {
        case .session:
            list = [one("back", "overview"), one("palette", "go to…"), one("new", "new errand"), cycle()]
        case .job:
            list = [one("palette", "go to…"), one("new", "new errand"), one("new_job", "new commission"), cycle()]
        case .other:
            list = [one("back", "overview"), one("palette", "go to…")]
        case .list:
            list = [pair("down", "up", "move"), one("open", "open"), one("new", "new errand"), one("new_job", "new commission"),
                    one("search", "search"), one("command", "everything")]
        }
        return list.compactMap { $0 } + [one("hints", "click anything"), one("help", "help")].compactMap { $0 }
    }
}
