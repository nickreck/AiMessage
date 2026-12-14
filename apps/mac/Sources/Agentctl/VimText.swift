import AgentKit
import AppKit
import SwiftUI

/// Vim for every text box in the app. A box opens in insert mode (type as usual); the `text_normal`
/// key (Esc) goes to normal mode, where h j k l w b e 0 $ gg G d c y p u v and the rest edit it.
/// Esc in normal mode is left alone, so it still closes the sheet or clears the search.
@MainActor
final class VimText: ObservableObject {
    static let shared = VimText()

    static let enabledKey = "vimText"
    static let remapKey = "vimRemap"

    static var enabled: Bool { UserDefaults.standard.object(forKey: enabledKey) as? Bool ?? true }

    /// "NORMAL", "VISUAL" and so on while a text box is in a Vim mode; empty otherwise (insert mode shows nothing).
    @Published private(set) var label = ""

    private struct State {
        var engine = VimEngine()
        var lastSelection = NSRange(location: 0, length: 0)
    }
    private var states: [ObjectIdentifier: State] = [:]
    private weak var current: NSTextView?
    private weak var owner: AnyObject?

    /// "H=^, L=$": normal-mode keys that act as other keys.
    static func remap() -> [String: String] {
        let raw = UserDefaults.standard.string(forKey: remapKey) ?? ""
        var out: [String: String] = [:]
        for pair in raw.split(whereSeparator: { $0 == "," || $0 == "\n" }) {
            let kv = pair.split(separator: "=", maxSplits: 1).map { $0.trimmingCharacters(in: .whitespaces) }
            if kv.count == 2, !kv[0].isEmpty, !kv[1].isEmpty { out[kv[0]] = kv[1] }
        }
        return out
    }

    /// The text view being typed in, if it is one we handle.
    private func target(in window: NSWindow?) -> NSTextView? {
        guard let tv = window?.firstResponder as? NSTextView, tv.isEditable else { return nil }
        return tv
    }

    /// Returns true when the key was ours.
    func handle(_ event: NSEvent, key: String, map: [String: [String]]) -> Bool {
        guard Self.enabled, let tv = target(in: event.window) else {
            if label != "" { label = "" }
            return false
        }
        let id = ObjectIdentifier(tv)
        var st = states[id] ?? State()
        // The window shares one field editor between its text fields, so tell boxes apart by owner.
        let owner = tv.isFieldEditor ? (tv.delegate as AnyObject?) : tv
        if current !== tv || self.owner !== owner {
            current = tv
            self.owner = owner
            // A new box starts in insert mode so typing works at once.
            st.engine.mode = .insert
            st.engine.reset(cursor: tv.selectedRange().location)
        }
        let text = tv.string
        let sel = tv.selectedRange()
        st.engine.singleLine = tv.isFieldEditor

        // The mouse or the system moved the cursor: follow it.
        if sel != st.lastSelection {
            if st.engine.mode == .insert || sel.length == 0 {
                st.engine.reset(cursor: sel.location)
            } else if st.engine.mode == .normal {
                st.engine.reset(cursor: sel.location)
            }
        }

        // In a one-line box up and down belong to whatever list sits beside it.
        if st.engine.singleLine, key == "up" || key == "down", st.engine.mode == .normal { states[id] = st; return false }
        var name = key
        let leave = map["text_normal"] ?? ["esc"]
        if st.engine.mode == .insert {
            if leave.contains(key) { name = "esc" } else { states[id] = st; return false }
        } else {
            if leave.contains(key) && key != "esc" { name = "esc" }
            // Esc in normal mode with nothing pending belongs to the app (close the sheet).
            if name == "esc", st.engine.mode == .normal, st.engine.pendingDescription.isEmpty {
                states[id] = st
                return false
            }
            if let to = Self.remap()[name], st.engine.pendingDescription.isEmpty { name = to }
        }
        if name.hasPrefix("ctrl+") && !["ctrl+r", "ctrl+d", "ctrl+u", "ctrl+["].contains(name) {
            states[id] = st
            return false
        }
        if name == "tab" || name.hasPrefix("cmd+") { states[id] = st; return false }

        let result = st.engine.handle(name == "ctrl+[" ? "esc" : name, in: text)
        guard result.handled else { states[id] = st; return false }

        if result.undo { tv.undoManager?.undo() }
        if result.redo { tv.undoManager?.redo() }
        // One undo step per command.
        tv.undoManager?.beginUndoGrouping()
        for e in result.edits {
            let r = NSRange(location: min(e.range.location, (tv.string as NSString).length),
                            length: min(e.range.length, max((tv.string as NSString).length - e.range.location, 0)))
            tv.insertText(e.text, replacementRange: r)
        }
        tv.undoManager?.endUndoGrouping()
        if let y = result.yank {
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(y, forType: .string)
        }
        render(tv, &st)
        states[id] = st
        label = Self.title(st.engine)
        return true
    }

    /// Normal mode shows a block (the character under the cursor selected); visual shows the span.
    private func render(_ tv: NSTextView, _ st: inout State) {
        let len = (tv.string as NSString).length
        let e = st.engine
        var range: NSRange
        switch e.mode {
        case .insert:
            range = NSRange(location: min(e.cursor, len), length: 0)
        case .normal:
            let c = min(e.cursor, len)
            range = NSRange(location: c, length: c < len && !isBreak(tv.string, c) ? 1 : 0)
        case .visual, .visualLine:
            let (lo, hi) = e.visualRange(Array(tv.string.utf16))
            range = NSRange(location: min(lo, len), length: max(min(hi, len) - min(lo, len), 0))
        }
        tv.setSelectedRange(range)
        tv.scrollRangeToVisible(range)
        st.lastSelection = range
    }

    private func isBreak(_ s: String, _ i: Int) -> Bool {
        let u = Array(s.utf16)
        return i < u.count && u[i] == 10
    }

    static func title(_ e: VimEngine) -> String {
        let pending = e.pendingDescription
        switch e.mode {
        case .insert: return ""
        case .normal: return "NORMAL" + (pending.isEmpty ? "" : "  " + pending)
        case .visual: return "VISUAL"
        case .visualLine: return "V-LINE"
        }
    }

    /// Called when keyboard focus leaves any text box.
    func blurred() { current = nil; owner = nil; label = "" }
}
