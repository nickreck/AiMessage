import Foundation

/// A small Vim for text fields: pure logic, no UI. Offsets are UTF-16 units, like NSTextView's.
/// Feed it keys with `handle`; it returns the edits to apply and where the cursor goes.
public struct VimEngine {
    public enum Mode: Equatable, Sendable { case insert, normal, visual, visualLine }

    public struct Edit: Equatable, Sendable {
        public var range: NSRange
        public var text: String
        public init(range: NSRange, text: String) { self.range = range; self.text = text }
    }

    public struct Result: Equatable, Sendable {
        /// Edits to apply in order (each one's range is in the text as left by the one before).
        public var edits: [Edit] = []
        /// Cursor after the edits (normal/insert), or the moving end of the selection (visual).
        public var cursor: Int
        public var handled: Bool
        public var undo = false
        public var redo = false
        /// Text to put on the clipboard.
        public var yank: String?
    }

    public var mode: Mode = .insert
    public var cursor = 0
    /// The fixed end of a visual selection.
    public var anchor = 0
    /// True when the text has a single line, so j/k and o/O make no sense.
    public var singleLine = false

    private var count = ""
    private var pendingOp: Character?
    private var pendingOpCount = 1
    private var pendingPrefix: Character?  // g, f, F, t, T, r, i, a (text object), " (register)
    private var lastFind: (key: Character, ch: UInt16)?
    private var wantColumn: Int?
    private var register = ""
    private var registerLines = false
    private var lastChange: [String] = []
    private var recording: [String] = []
    private var replaying = false

    public init() {}

    public var pendingDescription: String {
        count + (pendingOp.map { String($0) } ?? "") + (pendingPrefix.map { String($0) } ?? "")
    }

    public mutating func reset(cursor: Int) {
        self.cursor = cursor
        count = ""; pendingOp = nil; pendingPrefix = nil
    }

    public mutating func enterInsert() { mode = .insert; clearPending() }

    private mutating func clearPending() {
        count = ""; pendingOp = nil; pendingPrefix = nil; pendingOpCount = 1
    }

    // MARK: Keys

    /// `key` is one typed character ("h", "W", "$"), or a name: "esc", "enter", "ctrl+r", "ctrl+d", "ctrl+u",
    /// "left", "right", "up", "down", "backspace".
    public mutating func handle(_ key: String, in text: String) -> Result {
        let t = Array(text.utf16)
        cursor = min(max(cursor, 0), t.count)
        var r = Result(cursor: cursor, handled: true)

        if mode == .insert {
            if key == "esc" || key == "ctrl+[" {
                if !replaying { recording.append("esc"); lastChange = recording; recording = [] }
                mode = .normal
                if cursor > lineStart(t, cursor) { cursor -= 1 }
                clearPending()
                r.cursor = cursor
                return r
            }
            // Everything else is typed into the field by the system.
            if !replaying { recording.append(key) }
            r.handled = false
            return r
        }

        let idle = pendingOp == nil && pendingPrefix == nil && count.isEmpty
        if !replaying {
            if idle { recording = [] }
            recording.append(key)
        }
        r = normal(key, t, &r)
        r.cursor = cursor
        return r
    }

    /// Marks the command just finished as the one `.` repeats.
    private mutating func commit() {
        if !replaying { lastChange = recording }
    }

    // MARK: Normal and visual

    private mutating func normal(_ key: String, _ t: [UInt16], _ r: inout Result) -> Result {
        let visual = mode == .visual || mode == .visualLine

        if key == "esc" || key == "ctrl+[" {
            let had = pendingOp != nil || pendingPrefix != nil || !count.isEmpty || visual
            clearPending()
            recording = []
            if visual { mode = .normal; cursor = clampNormal(cursor, t) }
            r.handled = had
            return r
        }
        if key == "ctrl+r" { r.redo = true; recording = []; return r }

        guard key.count == 1, let ch = key.first else {
            return namedKey(key, t, &r)
        }

        // Pending two-key commands.
        if let p = pendingPrefix {
            pendingPrefix = nil
            return prefixed(p, ch, t, &r)
        }

        // Counts: 1-9 start one, 0 continues one (otherwise 0 is a motion).
        if let d = ch.wholeNumberValue, ch.isASCII, d > 0 || !count.isEmpty {
            count.append(ch)
            return r
        }

        let n = Int(count) ?? 1
        let hadCount = !count.isEmpty

        // Operators.
        if "dcy".contains(ch) && !visual {
            if pendingOp == ch {  // dd, cc, yy
                let total = pendingOpCount * n
                clearPending()
                lineOperator(ch, lines: total, t, &r)
                return r
            }
            if pendingOp == nil {
                pendingOp = ch
                pendingOpCount = n
                count = ""
                return r
            }
            clearPending()
            recording = []
            return r
        }
        if visual, "dcyxXDCsSY".contains(ch) {
            visualOperator(ch, t, &r)
            return r
        }
        if ch == "~" && visual {
            let (lo, hi) = visualRange(t)
            let s = String(utf16CodeUnits: Array(t[lo..<hi]), count: hi - lo)
            let sw = String(s.map { $0.isUppercase ? Character($0.lowercased()) : Character($0.uppercased()) })
            r.edits = [Edit(range: NSRange(location: lo, length: hi - lo), text: sw)]
            mode = .normal; cursor = lo
            return r
        }

        // Motions (also targets of a pending operator).
        if let m = motion(ch, count: n * (pendingOp == nil ? 1 : pendingOpCount), hadCount: hadCount || pendingOpCount > 1, t) {
            if let p = pendingOp {
                let from = cursor
                var lo = min(from, m.to), hi = max(from, m.to)
                if m.inclusive { hi = min(hi + 1, t.count) }
                if m.linewise {
                    lo = lineStart(t, min(from, m.to))
                    hi = min(lineEnd(t, max(from, m.to)) + 1, t.count)
                }
                clearPending()
                apply(op: p, range: NSRange(location: lo, length: hi - lo), linewise: m.linewise, t, &r)
            } else {
                if !m.keepColumn { wantColumn = nil }
                cursor = visual ? min(m.to, t.count) : clampNormal(m.to, t)
                count = ""
                recording = []
            }
            return r
        }

        switch ch {
        case "g", "f", "F", "t", "T", "r", "\"", "z":
            if ch == "r" && visual { return r }
            pendingPrefix = ch
            return r
        case "i", "a":
            if pendingOp != nil || visual { pendingPrefix = ch; return r }
            if ch == "a", cursor < t.count, !(lineStart(t, cursor) == cursor && lineEnd(t, cursor) == cursor) { cursor += 1 }
            startInsert(&r)
        case "I":
            cursor = firstNonBlank(t, cursor)
            startInsert(&r)
        case "A":
            cursor = lineEnd(t, cursor)
            startInsert(&r)
        case "o" where visual:
            swap(&anchor, &cursor)
        case "o", "O":
            if singleLine { return r }
            let ls = lineStart(t, cursor), le = lineEnd(t, cursor)
            if ch == "o" {
                r.edits = [Edit(range: NSRange(location: le, length: 0), text: "\n")]
                cursor = le + 1
            } else {
                r.edits = [Edit(range: NSRange(location: ls, length: 0), text: "\n")]
                cursor = ls
            }
            startInsert(&r)
        case "v":
            if mode == .visual { mode = .normal; cursor = clampNormal(cursor, t) } else { mode = .visual; anchor = cursor }
            count = ""
        case "V":
            if mode == .visualLine { mode = .normal; cursor = clampNormal(cursor, t) } else { mode = .visualLine; anchor = cursor }
            count = ""
        case "x", "X", "D", "C", "s", "S", "Y":
            let le = lineEnd(t, cursor), ls = lineStart(t, cursor)
            switch ch {
            case "x":
                let hi = min(cursor + n, le)
                clearPending()
                if hi > cursor { apply(op: "d", range: NSRange(location: cursor, length: hi - cursor), linewise: false, t, &r) }
            case "X":
                let lo = max(cursor - n, ls)
                clearPending()
                if lo < cursor { apply(op: "d", range: NSRange(location: lo, length: cursor - lo), linewise: false, t, &r) }
            case "D":
                clearPending()
                apply(op: "d", range: NSRange(location: cursor, length: le - cursor), linewise: false, t, &r)
            case "C":
                clearPending()
                apply(op: "c", range: NSRange(location: cursor, length: le - cursor), linewise: false, t, &r)
            case "s":
                let hi = min(cursor + n, le)
                clearPending()
                apply(op: "c", range: NSRange(location: cursor, length: max(hi - cursor, 0)), linewise: false, t, &r)
            case "S":
                clearPending()
                lineOperator("c", lines: n, t, &r)
            default:  // Y
                clearPending()
                lineOperator("y", lines: n, t, &r)
            }
        case "p", "P":
            clearPending()
            paste(after: ch == "p", times: n, t, &r)
            commit()
        case "J":
            clearPending()
            joinLines(n, t, &r)
        case "u":
            clearPending(); recording = []
            r.undo = true
        case ".":
            clearPending()
            recording = []
            repeatLast(t, &r)
        case ";", ",":
            if let f = lastFind {
                let back = ch == ","
                let key = back ? Self.reverse(f.key) : f.key
                if let to = find(key, f.ch, from: cursor, count: n, t, repeating: true) {
                    cursor = to
                }
            }
            count = ""
        case "~":
            let le = lineEnd(t, cursor)
            let hi = min(cursor + n, le)
            commit()
            if hi > cursor {
                let s = String(utf16CodeUnits: Array(t[cursor..<hi]), count: hi - cursor)
                let sw = String(s.map { $0.isUppercase ? Character($0.lowercased()) : Character($0.uppercased()) })
                r.edits = [Edit(range: NSRange(location: cursor, length: hi - cursor), text: sw)]
                cursor = min(hi, max(le - 1, 0))
            }
            clearPending()
        default:
            clearPending()
            recording = []
            r.handled = true  // swallow stray keys in normal mode, as Vim does
        }
        return r
    }

    private mutating func namedKey(_ key: String, _ t: [UInt16], _ r: inout Result) -> Result {
        let n = Int(count) ?? 1
        switch key {
        case "left", "backspace": return normal("h", t, &r)
        case "right": return normal("l", t, &r)
        case "up": return normal("k", t, &r)
        case "down": return normal("j", t, &r)
        case "enter":
            if singleLine { r.handled = false; return r }
            return normal("j", t, &r)
        case "ctrl+d":
            for _ in 0..<(10 * n) { cursor = lineMove(t, cursor, 1) }
            cursor = clampNormal(cursor, t)
            count = ""
        case "ctrl+u":
            for _ in 0..<(10 * n) { cursor = lineMove(t, cursor, -1) }
            cursor = clampNormal(cursor, t)
            count = ""
        default:
            r.handled = false
        }
        return r
    }

    // MARK: Two-key commands

    private mutating func prefixed(_ p: Character, _ ch: Character, _ t: [UInt16], _ r: inout Result) -> Result {
        let n = Int(count) ?? 1
        let hadCount = !count.isEmpty
        switch p {
        case "g":
            var to: Int?
            var linewise = false
            switch ch {
            case "g":
                to = hadCount ? lineOffset(t, line: n - 1) : 0
                linewise = true
                to = firstNonBlank(t, to!)
            case "e":
                to = wordEndBack(t, cursor, big: false, count: n)
            case "E":
                to = wordEndBack(t, cursor, big: true, count: n)
            case "_":
                to = lastNonBlank(t, lineMove(t, cursor, n - 1))
            case "0": to = lineStart(t, cursor)
            case "$": to = lineEnd(t, cursor)
            case "u", "U":
                if pendingOp == nil { clearPending(); return r }
                clearPending()
                return r
            default: break
            }
            guard let to else { clearPending(); recording = []; return r }
            if let op = pendingOp {
                var lo = min(cursor, to), hi = max(cursor, to)
                if linewise {
                    lo = lineStart(t, lo); hi = min(lineEnd(t, hi) + 1, t.count)
                } else if ch == "e" || ch == "E" || ch == "_" { hi = min(hi + 1, t.count) }
                clearPending()
                apply(op: op, range: NSRange(location: lo, length: hi - lo), linewise: linewise, t, &r)
            } else {
                cursor = (mode == .visual || mode == .visualLine) ? to : clampNormal(to, t)
                count = ""
            }
        case "f", "F", "t", "T":
            guard let u = String(ch).utf16.first else { clearPending(); return r }
            lastFind = (p, u)
            if let to = find(p, u, from: cursor, count: n, t, repeating: false) {
                if let op = pendingOp {
                    var lo = min(cursor, to), hi = max(cursor, to)
                    if p == "f" || p == "t" { hi = min(hi + 1, t.count) } else { hi = min(cursor, t.count) ; lo = to }
                    clearPending()
                    apply(op: op, range: NSRange(location: lo, length: max(hi - lo, 0)), linewise: false, t, &r)
                } else {
                    cursor = to
                    count = ""
                }
            } else {
                clearPending(); recording = []
            }
        case "r":
            let le = lineEnd(t, cursor)
            guard cursor + n <= le, let u = String(ch).utf16.first else { clearPending(); recording = []; return r }
            r.edits = [Edit(range: NSRange(location: cursor, length: n), text: String(repeating: String(utf16CodeUnits: [u], count: 1), count: n))]
            cursor = cursor + n - 1
            clearPending()
            commit()
        case "i", "a":
            guard let range = textObject(ch, inner: p == "i", t) else { clearPending(); recording = []; return r }
            if let op = pendingOp {
                clearPending()
                apply(op: op, range: range, linewise: false, t, &r)
            } else {  // visual
                anchor = range.location
                cursor = max(range.location + range.length - 1, range.location)
                count = ""
            }
        case "z":
            clearPending()  // zz, zt, zb: scrolling is the view's business
        default:
            clearPending()
        }
        return r
    }

    // MARK: Operators

    private mutating func apply(op: Character, range: NSRange, linewise: Bool, _ t: [UInt16], _ r: inout Result) {
        let s = String(utf16CodeUnits: Array(t[range.location..<(range.location + range.length)]), count: range.length)
        wantColumn = nil
        let wasVisual = mode == .visual || mode == .visualLine
        switch op {
        case "y":
            register = s; registerLines = linewise; r.yank = s
            cursor = clampNormal(range.location, t)
            recording = []
            if wasVisual { mode = .normal }
        case "d":
            register = s; registerLines = linewise; r.yank = s
            var rng = range
            if linewise, rng.location + rng.length >= t.count, rng.location > 0 {
                rng = NSRange(location: rng.location - 1, length: rng.length + 1)  // last line: take the break before it
            }
            r.edits = [Edit(range: rng, text: "")]
            var after = t
            after.removeSubrange(rng.location..<(rng.location + rng.length))
            let at = min(rng.location, after.count)
            cursor = linewise ? firstNonBlank(after, at) : clampNormal(at, after)
            if wasVisual { mode = .normal } else { commit() }
        case "c":
            register = s; registerLines = linewise; r.yank = s
            r.edits = [Edit(range: range, text: "")]
            cursor = range.location
            mode = .insert
        default: break
        }
    }

    private mutating func lineOperator(_ op: Character, lines: Int, _ t: [UInt16], _ r: inout Result) {
        let ls = lineStart(t, cursor)
        var le = lineEnd(t, cursor)
        for _ in 1..<max(lines, 1) {
            guard le < t.count else { break }
            le = lineEnd(t, le + 1)
        }
        let hi = min(le + 1, t.count)
        if singleLine && op != "y" && op != "c" {
            apply(op: op, range: NSRange(location: 0, length: t.count), linewise: false, t, &r)
            return
        }
        if op == "c" {
            // Replace the lines' text but keep the final line break.
            apply(op: "c", range: NSRange(location: ls, length: le - ls), linewise: false, t, &r)
            registerLines = true
            return
        }
        apply(op: op, range: NSRange(location: ls, length: hi - ls), linewise: true, t, &r)
    }

    private mutating func visualOperator(_ ch: Character, _ t: [UInt16], _ r: inout Result) {
        var (lo, hi) = visualRange(t)
        var linewise = mode == .visualLine
        var op: Character = "d"
        switch ch {
        case "y": op = "y"
        case "d", "x": op = "d"
        case "c", "s": op = "c"
        case "X", "D": op = "d"; linewise = true
        case "C", "S": op = "c"; linewise = true
        case "Y": op = "y"; linewise = true
        default: break
        }
        if linewise {
            lo = lineStart(t, lo)
            hi = min(lineEnd(t, max(hi - 1, lo)) + 1, t.count)
        }
        mode = .normal
        clearPending()
        apply(op: op, range: NSRange(location: lo, length: hi - lo), linewise: linewise, t, &r)
        if op == "y" { cursor = lo }
    }

    /// The selected span, end-exclusive, for the current visual mode.
    public func visualRange(_ t: [UInt16]) -> (Int, Int) {
        let lo = min(anchor, cursor), hi = min(max(anchor, cursor) + 1, t.count)
        if mode == .visualLine { return (lineStart(t, lo), min(lineEnd(t, max(hi - 1, lo)) + 1, t.count)) }
        return (lo, max(hi, lo))
    }

    private mutating func paste(after: Bool, times: Int, _ t: [UInt16], _ r: inout Result) {
        guard !register.isEmpty else { return }
        var text = String(repeating: register, count: times)
        if registerLines {
            if !text.hasSuffix("\n") { text += "\n" }
            if after {
                let le = lineEnd(t, cursor)
                if le >= t.count {  // last line has no trailing newline
                    r.edits = [Edit(range: NSRange(location: t.count, length: 0), text: "\n" + String(text.dropLast()))]
                    cursor = t.count + 1
                } else {
                    r.edits = [Edit(range: NSRange(location: le + 1, length: 0), text: text)]
                    cursor = le + 1
                }
            } else {
                let ls = lineStart(t, cursor)
                r.edits = [Edit(range: NSRange(location: ls, length: 0), text: text)]
                cursor = ls
            }
            return
        }
        let at = after && cursor < t.count && !(lineStart(t, cursor) == lineEnd(t, cursor)) ? cursor + 1 : cursor
        r.edits = [Edit(range: NSRange(location: at, length: 0), text: text)]
        cursor = at + text.utf16.count - 1
    }

    private mutating func joinLines(_ n: Int, _ t: [UInt16], _ r: inout Result) {
        guard !singleLine else { return }
        var work = t
        var edits: [Edit] = []
        var pos = cursor
        for _ in 0..<max(n, 1) {
            let le = lineEnd(work, pos)
            guard le < work.count else { break }
            var end = le + 1
            while end < work.count, work[end] == 32 || work[end] == 9 { end += 1 }
            let hasText = end < work.count && work[end] != 10
            let before = le > 0 && (work[le - 1] == 32 || work[le - 1] == 9)
            let glue = (hasText && !before) ? " " : ""
            edits.append(Edit(range: NSRange(location: le, length: end - le), text: glue))
            work.replaceSubrange(le..<end, with: Array(glue.utf16))
            pos = le
        }
        r.edits = edits
        cursor = pos
        commit()
    }

    private mutating func startInsert(_ r: inout Result) {
        mode = .insert
        clearPending()
    }

    private mutating func repeatLast(_ t: [UInt16], _ r: inout Result) {
        guard !lastChange.isEmpty, !replaying else { return }
        replaying = true
        defer { replaying = false }
        var text = t
        var all: [Edit] = []
        for k in lastChange {
            var step: Result
            if mode == .insert {
                // Typed text: insert it ourselves.
                if k.count == 1 {
                    all.append(Edit(range: NSRange(location: cursor, length: 0), text: k))
                    cursor += k.utf16.count
                    text.insert(contentsOf: Array(k.utf16), at: min(cursor - k.utf16.count, text.count))
                }
                if k == "backspace", cursor > 0 {
                    all.append(Edit(range: NSRange(location: cursor - 1, length: 1), text: ""))
                    text.remove(at: cursor - 1); cursor -= 1
                }
                if k == "enter" {
                    all.append(Edit(range: NSRange(location: cursor, length: 0), text: "\n"))
                    text.insert(10, at: min(cursor, text.count)); cursor += 1
                }
                if k == "esc" { _ = handle("esc", in: String(utf16CodeUnits: text, count: text.count)) }
                continue
            }
            step = handle(k, in: String(utf16CodeUnits: text, count: text.count))
            for e in step.edits {
                all.append(e)
                let lo = e.range.location, hi = min(e.range.location + e.range.length, text.count)
                text.replaceSubrange(lo..<hi, with: Array(e.text.utf16))
            }
        }
        if mode == .insert {
            _ = handle("esc", in: String(utf16CodeUnits: text, count: text.count))
        }
        r.edits = all
        cursor = min(cursor, text.count)
    }

    // MARK: Motions

    struct Motion {
        var to: Int
        var inclusive = false
        var linewise = false
        var keepColumn = false
        var record = false
    }

    private mutating func motion(_ ch: Character, count n: Int, hadCount: Bool, _ t: [UInt16]) -> Motion? {
        let visual = mode == .visual || mode == .visualLine
        switch ch {
        case "h":
            let ls = lineStart(t, cursor)
            return Motion(to: max(cursor - n, ls))
        case "l", " ":
            let limit = visual ? lineEnd(t, cursor) : max(lineEnd(t, cursor) - 1, lineStart(t, cursor))
            if pendingOp != nil { return Motion(to: min(cursor + n, lineEnd(t, cursor))) }
            return Motion(to: min(cursor + n, max(limit, cursor)))
        case "j", "k":
            if singleLine && pendingOp == nil { return Motion(to: cursor, keepColumn: true) }
            let col = wantColumn ?? (cursor - lineStart(t, cursor))
            wantColumn = col
            var line = cursor
            for _ in 0..<n { line = lineMove(t, line, ch == "j" ? 1 : -1) }
            let ls = lineStart(t, line), le = lineEnd(t, line)
            let to = min(ls + col, visual || pendingOp != nil ? le : max(le - 1, ls))
            if pendingOp != nil {
                // j and k take whole lines with them.
                return Motion(to: ch == "j" ? line : line, linewise: true, keepColumn: true)
            }
            return Motion(to: to, keepColumn: true)
        case "0": return Motion(to: lineStart(t, cursor))
        case "^": return Motion(to: firstNonBlank(t, cursor))
        case "$":
            var line = cursor
            for _ in 1..<max(n, 1) { line = lineMove(t, line, 1) }
            let le = lineEnd(t, line)
            let to = pendingOp != nil || visual ? le : max(le - 1, lineStart(t, line))
            return Motion(to: pendingOp != nil ? le : to)
        case "|": return Motion(to: min(lineStart(t, cursor) + n - 1, lineEnd(t, cursor)))
        case "w", "W":
            if pendingOp == "c" {  // cw acts like ce
                return Motion(to: wordEnd(t, cursor, big: ch == "W", count: n, stay: true), inclusive: true)
            }
            var to = wordForward(t, cursor, big: ch == "W", count: n)
            if pendingOp != nil, to > lineEnd(t, cursor), lineEnd(t, cursor) > cursor, !(n > 1) { to = lineEnd(t, cursor) }
            return Motion(to: to)
        case "b", "B": return Motion(to: wordBack(t, cursor, big: ch == "B", count: n))
        case "e", "E": return Motion(to: wordEnd(t, cursor, big: ch == "E", count: n, stay: false), inclusive: true)
        case "G":
            let to = hadCount ? lineOffset(t, line: n - 1) : lineStartOfLast(t)
            return Motion(to: firstNonBlank(t, to), linewise: true)
        case "{": return Motion(to: paragraph(t, cursor, -n))
        case "}": return Motion(to: paragraph(t, cursor, n))
        case "%":
            guard let to = matchBracket(t, cursor) else { return nil }
            return Motion(to: to, inclusive: true)
        default:
            return nil
        }
    }

    private func find(_ key: Character, _ u: UInt16, from: Int, count: Int, _ t: [UInt16], repeating: Bool) -> Int? {
        var i = from
        let ls = lineStart(t, from), le = lineEnd(t, from)
        let forward = key == "f" || key == "t"
        let till = key == "t" || key == "T"
        for k in 0..<count {
            var j = forward ? i + 1 : i - 1
            // A repeated t/T would stay put; skip the char we are next to.
            if repeating && till && k == 0 { j += forward ? 1 : -1 }
            var found = -1
            while j >= ls && j < le {
                if t[j] == u { found = j; break }
                j += forward ? 1 : -1
            }
            if found < 0 { return nil }
            i = found
        }
        if till { return forward ? i - 1 : i + 1 }
        return i
    }

    private static func reverse(_ k: Character) -> Character {
        switch k { case "f": return "F"; case "F": return "f"; case "t": return "T"; default: return "t" }
    }

    // MARK: Text geometry

    private func clampNormal(_ i: Int, _ t: [UInt16]) -> Int {
        let ls = lineStart(t, min(i, t.count)), le = lineEnd(t, min(i, t.count))
        return min(max(i, ls), max(le - 1, ls))
    }

    func lineStart(_ t: [UInt16], _ i: Int) -> Int {
        var j = min(i, t.count)
        while j > 0, t[j - 1] != 10 { j -= 1 }
        return j
    }

    func lineEnd(_ t: [UInt16], _ i: Int) -> Int {
        var j = min(i, t.count)
        while j < t.count, t[j] != 10 { j += 1 }
        return j
    }

    private func lineStartOfLast(_ t: [UInt16]) -> Int { lineStart(t, t.count) }

    private func lineOffset(_ t: [UInt16], line: Int) -> Int {
        var i = 0, l = 0
        while l < line, i < t.count {
            i = lineEnd(t, i) + 1
            l += 1
        }
        return min(i, t.count)
    }

    /// The offset `by` lines away, at the start of that line; stops at the first and last lines.
    private func lineMove(_ t: [UInt16], _ i: Int, _ by: Int) -> Int {
        var pos = lineStart(t, i)
        if by > 0 {
            for _ in 0..<by {
                let le = lineEnd(t, pos)
                if le >= t.count { break }
                pos = le + 1
            }
        } else {
            for _ in 0..<(-by) {
                if pos == 0 { break }
                pos = lineStart(t, pos - 1)
            }
        }
        return pos
    }

    private func firstNonBlank(_ t: [UInt16], _ i: Int) -> Int {
        var j = lineStart(t, i)
        let le = lineEnd(t, i)
        while j < le, t[j] == 32 || t[j] == 9 { j += 1 }
        return j >= le ? max(le - 1, lineStart(t, i)) : j
    }

    private func lastNonBlank(_ t: [UInt16], _ i: Int) -> Int {
        let ls = lineStart(t, i)
        var j = lineEnd(t, i)
        while j > ls, t[j - 1] == 32 || t[j - 1] == 9 { j -= 1 }
        return max(j - 1, ls)
    }

    // MARK: Words

    private enum Kind { case blank, newline, word, punct }

    private func kind(_ c: UInt16, big: Bool) -> Kind {
        if c == 10 { return .newline }
        if c == 32 || c == 9 || c == 13 || c == 160 { return .blank }
        if big { return .word }
        if c == 95 || (c >= 48 && c <= 57) || (c >= 65 && c <= 90) || (c >= 97 && c <= 122) || c >= 128 { return .word }
        return .punct
    }

    private func wordForward(_ t: [UInt16], _ from: Int, big: Bool, count: Int) -> Int {
        var i = from
        for _ in 0..<max(count, 1) {
            guard i < t.count else { break }
            let k = kind(t[i], big: big)
            if k == .word || k == .punct {
                while i < t.count, kind(t[i], big: big) == k { i += 1 }
            } else if k == .newline {
                i += 1
                if i < t.count, kind(t[i], big: big) == .newline { continue }  // an empty line is a word
            }
            while i < t.count {
                let kk = kind(t[i], big: big)
                if kk == .blank { i += 1 } else if kk == .newline {
                    // Stop on an empty line, else step over the break.
                    if i > 0, t[i - 1] == 10 { break }
                    i += 1
                } else { break }
            }
        }
        return min(i, t.count)
    }

    private func wordBack(_ t: [UInt16], _ from: Int, big: Bool, count: Int) -> Int {
        var i = from
        for _ in 0..<max(count, 1) {
            guard i > 0 else { break }
            i -= 1
            while i > 0, kind(t[i], big: big) == .blank || (kind(t[i], big: big) == .newline && t[i - 1] != 10) { i -= 1 }
            let k = kind(t[i], big: big)
            if k == .word || k == .punct {
                while i > 0, kind(t[i - 1], big: big) == k { i -= 1 }
            }
        }
        return i
    }

    private func wordEnd(_ t: [UInt16], _ from: Int, big: Bool, count: Int, stay: Bool) -> Int {
        var i = from
        for c in 0..<max(count, 1) {
            guard i < t.count else { break }
            var j = i
            if !(stay && c == 0) { j += 1 }
            while j < t.count, kind(t[j], big: big) == .blank || kind(t[j], big: big) == .newline { j += 1 }
            guard j < t.count else { i = max(t.count - 1, 0); break }
            let k = kind(t[j], big: big)
            while j + 1 < t.count, kind(t[j + 1], big: big) == k { j += 1 }
            i = j
        }
        return i
    }

    private func wordEndBack(_ t: [UInt16], _ from: Int, big: Bool, count: Int) -> Int {
        var i = from
        for _ in 0..<max(count, 1) {
            guard i > 0 else { break }
            let k = kind(t[min(i, t.count - 1)], big: big)
            var j = i - 1
            if k == .word || k == .punct {
                while j >= 0, kind(t[j], big: big) == k { j -= 1 }
            }
            while j > 0, kind(t[j], big: big) == .blank || kind(t[j], big: big) == .newline { j -= 1 }
            i = max(j, 0)
        }
        return i
    }

    private func paragraph(_ t: [UInt16], _ from: Int, _ by: Int) -> Int {
        var i = from
        for _ in 0..<abs(by) {
            if by > 0 {
                var l = lineEnd(t, i)
                // Skip blank lines, then find the next blank one.
                while l < t.count, lineStart(t, l) == lineEnd(t, l) { l = lineEnd(t, l + 1) ; if l >= t.count { break } }
                var found = t.count
                var s = l
                while s < t.count {
                    let ls = lineStart(t, s), le = lineEnd(t, s)
                    if ls == le, ls > i { found = ls; break }
                    s = le + 1
                }
                i = found
            } else {
                var s = lineStart(t, i)
                if s > 0 { s = lineStart(t, s - 1) }
                var found = 0
                while s > 0 {
                    let ls = lineStart(t, s), le = lineEnd(t, s)
                    if ls == le, ls < i { found = ls; break }
                    if ls == 0 { break }
                    s = lineStart(t, ls - 1)
                }
                i = found
            }
        }
        return i
    }

    private func matchBracket(_ t: [UInt16], _ from: Int) -> Int? {
        let pairs: [(UInt16, UInt16)] = [(40, 41), (91, 93), (123, 125)]
        var i = from
        let le = lineEnd(t, from)
        while i < le, !pairs.contains(where: { $0.0 == t[i] || $0.1 == t[i] }) { i += 1 }
        guard i < le, let p = pairs.first(where: { $0.0 == t[i] || $0.1 == t[i] }) else { return nil }
        let forward = t[i] == p.0
        var depth = 0
        var j = i
        while j >= 0 && j < t.count {
            if t[j] == p.0 { depth += forward ? 1 : -1 }
            if t[j] == p.1 { depth += forward ? -1 : 1 }
            if depth == 0 { return j }
            j += forward ? 1 : -1
        }
        return nil
    }

    // MARK: Text objects

    private func textObject(_ ch: Character, inner: Bool, _ t: [UInt16]) -> NSRange? {
        switch ch {
        case "w", "W":
            guard cursor <= t.count else { return nil }
            let big = ch == "W"
            guard cursor < t.count else { return nil }
            var lo = cursor, hi = cursor
            let k = kind(t[cursor], big: big)
            while lo > 0, kind(t[lo - 1], big: big) == k { lo -= 1 }
            while hi < t.count, kind(t[hi], big: big) == k { hi += 1 }
            if !inner {
                if k != .blank {  // a word plus the blanks after it, else the blanks before it
                    var h2 = hi
                    while h2 < t.count, kind(t[h2], big: big) == .blank { h2 += 1 }
                    if h2 > hi { hi = h2 } else {
                        while lo > 0, kind(t[lo - 1], big: big) == .blank { lo -= 1 }
                    }
                }
            }
            return NSRange(location: lo, length: hi - lo)
        case "\"", "'", "`":
            guard let q = String(ch).utf16.first else { return nil }
            let ls = lineStart(t, cursor), le = lineEnd(t, cursor)
            var positions: [Int] = []
            for i in ls..<le where t[i] == q { positions.append(i) }
            var open = -1, close = -1
            var k = 0
            while k + 1 < positions.count {
                if cursor >= positions[k], cursor <= positions[k + 1] { open = positions[k]; close = positions[k + 1]; break }
                k += 2
            }
            if open < 0 {  // before the first pair on the line
                guard let first = positions.first(where: { $0 > cursor }), let idx = positions.firstIndex(of: first),
                      idx + 1 < positions.count else { return nil }
                open = first; close = positions[idx + 1]
            }
            return inner ? NSRange(location: open + 1, length: close - open - 1)
                : NSRange(location: open, length: close - open + 1)
        case "(", ")", "b": return pairObject(40, 41, inner, t)
        case "[", "]": return pairObject(91, 93, inner, t)
        case "{", "}", "B": return pairObject(123, 125, inner, t)
        case "<", ">": return pairObject(60, 62, inner, t)
        default: return nil
        }
    }

    private func pairObject(_ o: UInt16, _ c: UInt16, _ inner: Bool, _ t: [UInt16]) -> NSRange? {
        var depth = 0
        var open = -1
        var i = min(cursor, t.count - 1)
        if i < 0 { return nil }
        if t[i] == c, i > 0 { i -= 1; depth = 0; if t[i] == c { depth = 1 } }
        while i >= 0 {
            if t[i] == c, i != cursor { depth += 1 }
            if t[i] == o {
                if depth == 0 { open = i; break }
                depth -= 1
            }
            i -= 1
        }
        guard open >= 0 else { return nil }
        depth = 0
        var j = open + 1
        while j < t.count {
            if t[j] == o { depth += 1 }
            if t[j] == c {
                if depth == 0 {
                    return inner ? NSRange(location: open + 1, length: j - open - 1)
                        : NSRange(location: open, length: j - open + 1)
                }
                depth -= 1
            }
            j += 1
        }
        return nil
    }
}
