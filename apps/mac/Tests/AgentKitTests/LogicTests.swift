import Foundation
import XCTest
@testable import AgentKit

final class LogicTests: XCTestCase {
    func testKeymapFromJSONSerialization() throws {
        let data = Data(#"{"keymap":{"new":["x","cmd+n"],"quit":"q","bad":[1],"empty":[]}}"#.utf8)
        let obj = try JSONSerialization.jsonObject(with: data) as! JSON
        let map = parseKeymap(obj["keymap"])
        XCTAssertEqual(map["new"], ["x", "cmd+n"])
        XCTAssertEqual(map["quit"], ["q"])
        XCTAssertNil(map["bad"])
        XCTAssertNil(map["empty"])
        let merged = mergeKeymap(["new": ["n"], "ship": ["p"]], map)
        XCTAssertEqual(merged["new"], ["x", "cmd+n"])
        XCTAssertEqual(merged["ship"], ["p"])
    }

    func testSameJSONComparesDecodedValues() throws {
        func decode(_ text: String) throws -> JSON { try JSONSerialization.jsonObject(with: Data(text.utf8)) as! JSON }
        let budget = try decode(#"{"month":{"spent":1.5,"tokens":10},"lines":[{"name":"claude"}]}"#)
        XCTAssertTrue(sameJSON(budget, try decode(#"{"lines":[{"name":"claude"}],"month":{"tokens":10,"spent":1.5}}"#)))
        XCTAssertFalse(sameJSON(budget, try decode(#"{"month":{"spent":1.6,"tokens":10},"lines":[{"name":"claude"}]}"#)))
        XCTAssertFalse(sameJSON(budget, try decode(#"{"month":{"spent":1.5,"tokens":10},"lines":[]}"#)))
        XCTAssertFalse(sameJSON(budget, [:]))
        XCTAssertTrue(sameJSON([:], [:]))
    }

    func testQuitPolicyStopsDaemonOnlyWhenAlone() {
        XCTAssertTrue(QuitPolicy.stopsDaemon(otherGuildApps: 0))
        XCTAssertFalse(QuitPolicy.stopsDaemon(otherGuildApps: 1))
    }

    func testQuitPolicy() {
        XCTAssertTrue(QuitPolicy.isBusy(status: "working", exited: false))
        XCTAssertTrue(QuitPolicy.isBusy(status: "approval", exited: false))
        XCTAssertFalse(QuitPolicy.isBusy(status: "waiting", exited: false))
        XCTAssertFalse(QuitPolicy.isBusy(status: "working", exited: true))
        XCTAssertFalse(QuitPolicy.isBusy(status: "finished", exited: false))
        XCTAssertEqual(QuitPolicy.title(names: ["fix"]), "\u{2018}fix\u{2019} is still working")
        XCTAssertEqual(QuitPolicy.title(names: ["a", "b"]), "2 errands are still running")
        let four: [(name: String, status: String)] = [("a", "working"), ("b", "working"), ("c", "working"), ("d", "working")]
        let text = QuitPolicy.detail(items: four)
        XCTAssertTrue(text.contains("a (working)\nb (working)\nc (working)\nand 1 more"))
        XCTAssertFalse(text.contains("keeps guild running"))
        let appr = QuitPolicy.detail(items: [("x", "approval")])
        XCTAssertTrue(appr.contains("x (needs approval)"))
        XCTAssertTrue(appr.contains("keeps guild running until you answer it"))
    }

    func testSplitBindings() {
        XCTAssertEqual(splitBindings(" n , cmd+n,,"), ["n", "cmd+n"])
    }

    func testCompareModelAndName() {
        XCTAssertEqual(Compare.model("claude-opus-4", for: "grok"), "")
        XCTAssertEqual(Compare.model("claude-opus-4", for: "claude"), "claude-opus-4")
        XCTAssertEqual(Compare.model("grok-4", for: "claude"), "")
        XCTAssertEqual(Compare.model("mystery", for: "grok"), "mystery")
        XCTAssertEqual(Compare.model("sonnet", for: "grok"), "")
        XCTAssertEqual(Compare.name("fix", tool: "grok"), "fix (grok)")
        XCTAssertEqual(Compare.name("", tool: "grok"), "")
    }

    func testNumbersAreNSNumberSafe() throws {
        let data = Data(#"{"monthly_budget":{"claude":50,"all":12.5},"monthly_token_budget":{"claude":1000000}}"#.utf8)
        let obj = try JSONSerialization.jsonObject(with: data) as! JSON
        let b = obj.numbers("monthly_budget")
        XCTAssertEqual(numberText(b["claude"]), "50")
        XCTAssertEqual(numberText(b["all"]), "12.5")
        XCTAssertEqual(numberText(obj.numbers("monthly_token_budget")["claude"]), "1000000")
        XCTAssertEqual(numberText(b["grok"]), "")
    }

    func testParseAmount() {
        XCTAssertEqual(parseAmount("").valid, true)
        XCTAssertNil(parseAmount("").value)
        XCTAssertEqual(parseAmount("12.5").value, 12.5)
        XCTAssertFalse(parseAmount("-1").valid)
        XCTAssertFalse(parseAmount("abc").valid)
    }

    func testSettingTextAndSpend() {
        XCTAssertEqual(settingText(["a", "b"]), #"["a","b"]"#)
        XCTAssertEqual(settingText("x"), #""x""#)
        XCTAssertEqual(settingText(true), "true")
        XCTAssertEqual(spendText(""), "unavailable")
        XCTAssertEqual(spendText("$1.00"), "$1.00")
    }

    func testBudgetWindows() {
        let line = BudgetLine(["tool": "claude", "level": "ok", "windows": [
            ["id": "5h", "label": "5 hour", "spend": "$2.00", "total_tokens": 900, "spend_budget": 4.0, "spend_ratio": 0.5,
             "token_budget": 1000, "token_ratio": 0.9],
            ["id": "week", "label": "Weekly", "spend": "unavailable", "total_tokens": 10],
        ]])
        XCTAssertEqual(line.windows.map(\.id), ["5h", "week"])
        let w = line.windows[0]
        XCTAssertEqual(w.ratio(tokenMode: false), 0.5)
        XCTAssertEqual(w.tone(tokenMode: false), .good)
        XCTAssertEqual(w.ratio(tokenMode: true), 0.9)
        XCTAssertEqual(w.tone(tokenMode: true), .wait)
        XCTAssertNil(line.windows[1].ratio(tokenMode: true))
        XCTAssertEqual(line.windows[1].spendLabel, "unavailable")
    }

    func testBudgetLine() {
        let none = BudgetLine(["tool": "claude", "spend": "unavailable", "total_tokens": 5, "level": "ok"])
        XCTAssertEqual(none.name, "Claude")
        XCTAssertFalse(none.hasBudget)
        XCTAssertEqual(none.spendLabel, "unavailable")
        XCTAssertFalse(none.spendDisplay.contains("$0.00"))
        let warn = BudgetLine(["tool": "grok", "spend": "$8.50", "spend_ratio": 0.85, "level": "warn"])
        XCTAssertEqual(warn.percentText, "85%")
        XCTAssertEqual(warn.tone, .wait)
        let over = BudgetLine(["tool": "grok", "token_ratio": 1.2, "level": "over"])
        XCTAssertEqual(over.percentText, "120%")
        XCTAssertEqual(over.tone, .bad)
        XCTAssertEqual(BudgetLine(["tool": "x", "level": "ok"]).tone, .good)
    }

    func testReportedPercentLeftStandsInForTokenBudget() {
        let w = BudgetWindow(["id": "5h", "label": "5 hour", "spend": "unavailable", "total_tokens": 10, "used_percent": 42.4])
        XCTAssertEqual(w.percentLeft, 58)
        XCTAssertEqual(w.ratio(tokenMode: true) ?? 0, 0.424, accuracy: 0.0001)
        XCTAssertNil(w.ratio(tokenMode: false))
        let budgeted = BudgetWindow(["id": "5h", "total_tokens": 50, "token_budget": 100, "token_ratio": 0.5, "used_percent": 90])
        XCTAssertEqual(budgeted.ratio(tokenMode: true), 0.5)
        XCTAssertNil(BudgetWindow(["id": "5h"]).percentLeft)
    }

    func testUnavailableSpendNeverZero() {
        let line = BudgetLine(["tool": "claude", "spend": "unavailable", "level": "ok"])
        XCTAssertNotEqual(line.spendLabel, "$0.00")
        XCTAssertEqual(BudgetLine(["tool": "claude", "level": "ok"]).spendLabel, "unavailable")
        XCTAssertEqual(spendText("unavailable"), "unavailable")
    }

    func testStatusGlyph() {
        XCTAssertEqual(StatusGlyph.symbol("working"), "●")
        XCTAssertEqual(StatusGlyph.words("waiting"), "Waiting for you")
        XCTAssertEqual(StatusGlyph.tone("waiting"), .wait)
        XCTAssertEqual(StatusGlyph.symbol("approval"), "!")
        XCTAssertEqual(StatusGlyph.tone("approval"), .bad)
        XCTAssertEqual(StatusGlyph.symbol("finished"), "✓")
        XCTAssertEqual(StatusGlyph.tone("finished"), .good)
        XCTAssertEqual(StatusGlyph.symbol("stopped"), "■")
        XCTAssertEqual(StatusGlyph.tone("stopped"), .quiet)
        XCTAssertEqual(StatusGlyph.symbol("weird"), "○")
        XCTAssertEqual(StatusGlyph.words("weird"), "Weird")
        XCTAssertEqual(StatusGlyph.tone("working"), .good)
    }

    func testResetsText() {
        XCTAssertEqual(resetsText(to: "2026-12-31T23:59:59Z"), "resets Jan 1")
        XCTAssertEqual(resetsText(to: "2026-03-15"), "resets Apr 1")
        XCTAssertEqual(resetsText(to: "2027-01-01T00:00:00-05:00"), "resets Jan 1")
        XCTAssertEqual(resetsText(to: "2027-01-01T00:00:00Z"), "resets Jan 1")
        XCTAssertEqual(resetsText(to: "2026-07-01"), "resets Jul 1")
        XCTAssertEqual(resetsText(to: "garbage"), "")
    }

    func testSessionOrder() {
        struct S { let id: String; let status: String; let pinned: Bool; let at: Int }
        let now = Date()
        func s(_ id: String, _ status: String, _ minutesAgo: Int, pinned: Bool = false) -> S {
            S(id: id, status: status, pinned: pinned, at: minutesAgo)
        }
        let list = [
            s("done-new", "finished", 1), s("working", "working", 2), s("waiting-old", "waiting", 30),
            s("waiting-new", "waiting", 5), s("approval-old", "approval", 60), s("pinned-done", "finished", 90, pinned: true),
        ]
        let got = SessionOrder.sorted(list, pinned: \.pinned, status: \.status,
                                      prompted: { now.addingTimeInterval(-Double($0.at) * 60) }).map(\.id)
        XCTAssertEqual(got, ["pinned-done", "approval-old", "waiting-new", "waiting-old", "working", "done-new"])
    }

    func testSessionOrderIsStableWithoutPromptTimes() {
        let list = ["a", "b", "c"]
        XCTAssertEqual(SessionOrder.sorted(list, pinned: { _ in false }, status: { _ in "waiting" }, prompted: { _ in nil }), list)
    }

    func testSessionOrderDates() {
        XCTAssertNotNil(SessionOrder.date("2026-12-13T20:42:42.659662-05:00"))
        XCTAssertNotNil(SessionOrder.date("2026-12-13T20:42:42Z"))
        XCTAssertNil(SessionOrder.date(""))
        XCTAssertNil(SessionOrder.date("nope"))
    }

    func testSessionOrderDateTable() {
        let cases: [(String, TimeInterval?)] = [
            ("2026-12-13T20:42:42Z", 1_797_194_562),
            ("2026-12-13T20:42:42.5Z", 1_797_194_562.5),
            ("2026-12-13T20:42:42.659-05:00", 1_797_212_562.659),
            ("2026-12-13T20:42:42.659662-05:00", 1_797_212_562.659),
            ("2026-12-13T20:42:42+02:00", 1_797_187_362),
            ("0001-01-01T00:00:00Z", -62_135_769_600),
            ("", nil),
            ("nope", nil),
            ("2026-12-13", nil),
            ("2026-12-13T20:42:42", nil),
        ]
        for (text, want) in cases {
            let got = SessionOrder.date(text)?.timeIntervalSince1970
            if let want {
                XCTAssertEqual(got ?? .nan, want, accuracy: 0.001, text)
            } else {
                XCTAssertNil(got, text)
            }
            XCTAssertEqual(got, oneOffDate(text)?.timeIntervalSince1970, "same as formatters built per call: \(text)")
        }
    }

    /// How `SessionOrder.date` parsed before it shared its formatters.
    private func oneOffDate(_ iso: String) -> Date? {
        if iso.isEmpty { return nil }
        let fractional = ISO8601DateFormatter()
        fractional.formatOptions = [.withInternetDateTime, .withFractionalSeconds]
        return fractional.date(from: iso) ?? ISO8601DateFormatter().date(from: iso)
    }

    func testTodoCanSaveNeedsADescription() {
        XCTAssertTrue(TodoStyle.canSave(original: "", description: "make search faster"))
        XCTAssertFalse(TodoStyle.canSave(original: "old", description: " \n"))
        XCTAssertTrue(TodoStyle.canSave(original: "", description: ""), "an old title-only to-do can still be saved")
    }

    func testTodoEditFieldsRenameOnlyWhenTheDescriptionChanges() {
        XCTAssertEqual(TodoStyle.editFields(original: "same", description: "same "), ["notes": "same "])
        XCTAssertEqual(TodoStyle.editFields(original: "old", description: "new"), ["notes": "new", "title": "", "prompt": ""])
    }

    func testTodoStyle() {
        XCTAssertEqual(TodoStyle.marks(0), "")
        XCTAssertEqual(TodoStyle.marks(2), "!!")
        XCTAssertEqual(TodoStyle.marks(9), "!!!")
        XCTAssertEqual(TodoStyle.linkSummary(name: "fix", status: "working", prNumber: 4, prState: "OPEN", commit: "abc", commitSubject: "x"), "fix · PR #4 open")
        XCTAssertEqual(TodoStyle.linkSummary(name: "fix", status: "working", prNumber: 0, prState: "", commit: "abc", commitSubject: "wip"), "fix · abc wip")
        XCTAssertEqual(TodoStyle.linkSummary(name: "fix", status: "waiting", prNumber: 0, prState: "", commit: "", commitSubject: ""), "fix · waiting for you")
    }
}
