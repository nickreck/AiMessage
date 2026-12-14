import Foundation
import Testing

@testable import AgentKit

/// Runs keys through the engine against a text, the way the text view adapter does.
private struct Sim {
    var text: String
    var vim = VimEngine()
    var clip = ""

    init(_ text: String, at cursor: Int = 0, insert: Bool = false, singleLine: Bool = false) {
        self.text = text
        vim.mode = insert ? .insert : .normal
        vim.cursor = cursor
        vim.singleLine = singleLine
    }

    /// `keys` is a string of single characters; "<esc>", "<cr>", "<c-r>", "<bs>" are the named ones.
    mutating func keys(_ keys: String) {
        var rest = Substring(keys)
        while !rest.isEmpty {
            var key = String(rest.removeFirst())
            if key == "<", let end = rest.firstIndex(of: ">") {
                let name = String(rest[rest.startIndex..<end])
                rest = rest[rest.index(after: end)...]
                switch name {
                case "esc": key = "esc"
                case "cr": key = "enter"
                case "bs": key = "backspace"
                case "c-r": key = "ctrl+r"
                case "c-d": key = "ctrl+d"
                case "c-u": key = "ctrl+u"
                default: key = "<" + name + ">"
                }
            }
            let r = vim.handle(key, in: text)
            if !r.handled {  // typed into the field by the system
                let u = Array(text.utf16)
                let c = min(vim.cursor, u.count)
                var out = u
                switch key {
                case "backspace": if c > 0 { out.remove(at: c - 1); vim.cursor = c - 1 }
                case "enter": out.insert(10, at: c); vim.cursor = c + 1
                default:
                    let add = Array(key.utf16)
                    out.insert(contentsOf: add, at: c); vim.cursor = c + add.count
                }
                text = String(utf16CodeUnits: out, count: out.count)
                continue
            }
            for e in r.edits {
                var u = Array(text.utf16)
                u.replaceSubrange(e.range.location..<(e.range.location + e.range.length), with: Array(e.text.utf16))
                text = String(utf16CodeUnits: u, count: u.count)
            }
            vim.cursor = r.cursor
            if let y = r.yank { clip = y }
        }
    }

    var mode: VimEngine.Mode { vim.mode }
    var at: Int { vim.cursor }
}

@Suite struct VimTests {
    @Test func startsInInsertAndEscMovesLeft() {
        var s = Sim("hello", at: 5, insert: true)
        s.keys("<esc>")
        #expect(s.mode == .normal)
        #expect(s.at == 4)
    }

    @Test func hjklMove() {
        var s = Sim("abc\ndefg\nhi")
        s.keys("l")
        #expect(s.at == 1)
        s.keys("j")
        #expect(s.at == 5)
        s.keys("$")
        #expect(s.at == 7)
        s.keys("j")
        #expect(s.at == 10)  // clamped to the shorter line's last char
        s.keys("k")
        #expect(s.at == 7)  // remembers the column
        s.keys("0")
        #expect(s.at == 4)
        s.keys("h")
        #expect(s.at == 4)  // h stops at the line start
    }

    @Test func wordMotions() {
        var s = Sim("foo bar.baz  qux")
        s.keys("w"); #expect(s.at == 4)
        s.keys("w"); #expect(s.at == 7)
        s.keys("w"); #expect(s.at == 8)
        s.keys("W"); #expect(s.at == 13)
        s.keys("b"); #expect(s.at == 8)
        s.keys("e"); #expect(s.at == 10)
        s.keys("B"); #expect(s.at == 4)
        s.keys("$"); #expect(s.at == 15)
        s.keys("0"); #expect(s.at == 0)
    }

    @Test func gAndG() {
        var s = Sim("one\ntwo\nthree")
        s.keys("G"); #expect(s.at == 8)
        s.keys("gg"); #expect(s.at == 0)
        s.keys("2G"); #expect(s.at == 4)
    }

    @Test func countedMotion() {
        var s = Sim("a b c d e f")
        s.keys("3w"); #expect(s.at == 6)
        s.keys("2h"); #expect(s.at == 4)
    }

    @Test func deleteCharAndWord() {
        var s = Sim("hello world")
        s.keys("x"); #expect(s.text == "ello world")
        s.keys("dw"); #expect(s.text == "world")
        s.keys("$x"); #expect(s.text == "worl")
        #expect(s.at == 3)
    }

    @Test func deleteLine() {
        var s = Sim("one\ntwo\nthree")
        s.keys("jdd")
        #expect(s.text == "one\nthree")
        s.keys("dd")
        #expect(s.text == "one")
        s.keys("dd")
        #expect(s.text == "")
    }

    @Test func deleteLastLineTakesPreviousBreak() {
        var s = Sim("one\ntwo")
        s.keys("jdd")
        #expect(s.text == "one")
        #expect(s.at == 0)
    }

    @Test func changeWordAndLine() {
        var s = Sim("foo bar baz")
        s.keys("cwX<esc>")
        #expect(s.text == "X bar baz")
        s.keys("wC!!<esc>")
        #expect(s.text == "X !!")
        var l = Sim("one\n  two\nthree")
        l.keys("jccnew<esc>")
        #expect(l.text == "one\nnew\nthree")
    }

    @Test func yankPaste() {
        var s = Sim("ab cd")
        s.keys("yw$p")
        #expect(s.text == "ab cdab ")
        var l = Sim("one\ntwo")
        l.keys("yyjp")
        #expect(l.text == "one\ntwo\none")
        l.keys("ggP")
        #expect(l.text == "one\none\ntwo\none")
    }

    @Test func insertCommands() {
        var s = Sim("abc")
        s.keys("Axyz<esc>"); #expect(s.text == "abcxyz")
        s.keys("Iq<esc>"); #expect(s.text == "qabcxyz")
        s.keys("ax<esc>"); #expect(s.text == "qxabcxyz")
        s.keys("ob<esc>"); #expect(s.text == "qxabcxyz\nb")
        s.keys("Oa<esc>"); #expect(s.text == "qxabcxyz\na\nb")
    }

    @Test func singleLineIgnoresOpen() {
        var s = Sim("abc", singleLine: true)
        s.keys("o")
        #expect(s.text == "abc")
    }

    @Test func findMotions() {
        var s = Sim("a,b,c,d")
        s.keys("f,"); #expect(s.at == 1)
        s.keys(";"); #expect(s.at == 3)
        s.keys(","); #expect(s.at == 1)
        s.keys("t,"); #expect(s.at == 2)
        var d = Sim("a,b,c")
        d.keys("df,")
        #expect(d.text == "b,c")
        var u = Sim("a,b,c")
        u.keys("dt,")
        #expect(u.text == ",b,c")
    }

    @Test func textObjects() {
        var s = Sim("say \"hello there\" now", at: 6)
        s.keys("di\"")
        #expect(s.text == "say \"\" now")
        var p = Sim("f(a, b)", at: 3)
        p.keys("ci(x<esc>")
        #expect(p.text == "f(x)")
        var w = Sim("one two three", at: 5)
        w.keys("daw")
        #expect(w.text == "one three")
        var i = Sim("one two three", at: 5)
        i.keys("diw")
        #expect(i.text == "one  three")
    }

    @Test func replaceAndTilde() {
        var s = Sim("abc")
        s.keys("rx"); #expect(s.text == "xbc")
        s.keys("~"); #expect(s.text == "XBc".replacingOccurrences(of: "B", with: "b") )
    }

    @Test func joinLines() {
        var s = Sim("one\n  two\nthree")
        s.keys("J")
        #expect(s.text == "one two\nthree")
    }

    @Test func visualDeleteAndYank() {
        var s = Sim("hello world")
        s.keys("vlld")
        #expect(s.text == "lo world")
        #expect(s.mode == .normal)
        var y = Sim("hello world")
        y.keys("vey$p")
        #expect(y.text == "hello worldhello")
        var l = Sim("one\ntwo\nthree")
        l.keys("Vjd")
        #expect(l.text == "three")
    }

    @Test func visualChange() {
        var s = Sim("hello world")
        s.keys("vecbye<esc>")
        #expect(s.text == "bye world")
    }

    @Test func escLeavesPendingOperator() {
        var s = Sim("abc def")
        s.keys("d<esc>w")
        #expect(s.text == "abc def")
        #expect(s.at == 4)
    }

    @Test func dotRepeats() {
        var s = Sim("a b c d")
        s.keys("dw.")
        #expect(s.text == "c d")
        var t = Sim("x")
        t.keys("Aab<esc>.")
        #expect(t.text == "xabab")
    }

    @Test func deleteToEndAndStart() {
        var s = Sim("hello world", at: 6)
        s.keys("D")
        #expect(s.text == "hello ")
        var d = Sim("hello world", at: 6)
        d.keys("d0")
        #expect(d.text == "world")
        var e = Sim("hello world", at: 6)
        e.keys("d$")
        #expect(e.text == "hello ")
    }

    @Test func undoAndRedoAreRequested() {
        var s = Sim("a")
        let u = s.vim.handle("u", in: s.text)
        #expect(u.undo)
        let r = s.vim.handle("ctrl+r", in: s.text)
        #expect(r.redo)
    }

    @Test func enterInSingleLineFallsThrough() {
        var s = Sim("abc", singleLine: true)
        let r = s.vim.handle("enter", in: s.text)
        #expect(!r.handled)
    }

    @Test func bracketAndParagraph() {
        var s = Sim("(a [b] c)")
        s.keys("%"); #expect(s.at == 8)
        var p = Sim("a\nb\n\nc\nd")
        p.keys("}"); #expect(p.at == 4)
        p.keys("{"); #expect(p.at == 0)
    }

    @Test func handlesEmptyText() {
        var s = Sim("")
        s.keys("xdwddhjklwbe$0GgggJpPu")
        #expect(s.text == "")
    }
}
