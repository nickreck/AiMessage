import Foundation
import XCTest
@testable import AgentKit

final class ChatTests: XCTestCase {
    private func json(_ text: String) -> JSON {
        try! JSONSerialization.jsonObject(with: Data(text.utf8)) as! JSON
    }

    private func message(_ id: String, _ role: String, _ text: String, streaming: Bool = false, delivered: Bool = false) -> String {
        #"{"id":"\#(id)","role":"\#(role)","streaming":\#(streaming),"delivered":\#(delivered),"at":"2026-12-15T10:00:00.5Z","parts":[{"type":"text","text":"\#(text)"}]}"#
    }

    private func event(_ seq: Int, _ type: String, _ rest: String = "") -> JSON {
        json(#"{"seq":\#(seq),"epoch":"e1","type":"\#(type)"\#(rest.isEmpty ? "" : "," + rest)}"#)
    }

    func testCommandPickerMovesClampsResetsAndDismisses() {
        var p = CommandPicker()
        let list = [ChatCommand(name: "a"), ChatCommand(name: "b"), ChatCommand(name: "c")]
        XCTAssertEqual(p.highlighted(in: list)?.name, "a")
        p.move(-1, count: 3)
        XCTAssertEqual(p.index, 0)
        p.move(1, count: 3); p.move(1, count: 3); p.move(1, count: 3)
        XCTAssertEqual(p.index, 2)
        XCTAssertEqual(p.highlighted(in: Array(list.prefix(2)))?.name, "b")
        p.dismiss("/")
        XCTAssertFalse(p.showing("/", count: 3))
        XCTAssertTrue(p.showing("/a", count: 3))
        p.textChanged()
        XCTAssertEqual(p.index, 0)
        XCTAssertTrue(p.showing("/", count: 3))
        XCTAssertFalse(p.showing("/", count: 0))
        XCTAssertNil(p.highlighted(in: []))
    }

    func testSlashCommandsLoadReplaceAndFilter() {
        var s = ChatState()
        s.load(json(#"{"seq":0,"epoch":"e1","commands":[{"name":"cost","description":"Show cost"},{"name":"compact"},{"name":"context"},{"name":"help"}]}"#))
        XCTAssertEqual(s.commands.map(\.name), ["cost", "compact", "context", "help"])
        XCTAssertEqual(ChatCommand.suggestions(s.commands, for: "/co").map(\.name), ["cost", "compact", "context"])
        XCTAssertEqual(ChatCommand.suggestions(s.commands, for: "/").count, 4)
        XCTAssertEqual(ChatCommand.suggestions(s.commands, for: "/elp").map(\.name), ["help"])
        XCTAssertTrue(ChatCommand.suggestions(s.commands, for: "co").isEmpty)
        XCTAssertTrue(ChatCommand.suggestions(s.commands, for: "/cost now").isEmpty)
        XCTAssertTrue(ChatCommand.suggestions(s.commands, for: "/cost ").isEmpty)
        s.apply(event(1, "commands", #""commands":[{"name":"plan","hint":"what to plan"}]"#))
        XCTAssertEqual(s.commands, [ChatCommand(name: "plan", hint: "what to plan")])
        s.apply(event(2, "commands"))
        XCTAssertTrue(s.commands.isEmpty)
    }

    func testSnapshotThenChangesBuildTheThread() {
        var s = ChatState()
        XCTAssertFalse(s.loaded)
        s.load(json(#"{"seq":4,"epoch":"e1","status":"idle","cost_usd":0.5,"model":"claude-haiku-5-5","messages":[\#(message("u1", "user", "hi", delivered: true)),\#(message("a1", "assistant", "hello"))],"permissions":[]}"#))
        XCTAssertEqual(s.messages.map(\.id), ["u1", "a1"])
        XCTAssertEqual(s.messages[1].text, "hello")
        XCTAssertEqual(s.messages[0].at?.timeIntervalSince1970, 1_797_328_800.5)
        XCTAssertEqual(s.model, "claude-haiku-5-5")
        XCTAssertEqual(s.costUSD, 0.5)
        XCTAssertFalse(s.working)

        XCTAssertEqual(s.apply(event(5, "status", #""status":"working""#)), .applied)
        XCTAssertTrue(s.working)
        // the same message is replaced as it grows, not added again
        XCTAssertEqual(s.apply(event(6, "message", #""message":\#(message("a2", "assistant", "po", streaming: true))"#)), .applied)
        XCTAssertEqual(s.apply(event(7, "message", #""message":\#(message("a2", "assistant", "pong"))"#)), .applied)
        XCTAssertEqual(s.messages.map(\.id), ["u1", "a1", "a2"])
        XCTAssertEqual(s.messages[2].text, "pong")
        XCTAssertFalse(s.messages[2].streaming)
        // the cost moves while the turn runs
        XCTAssertEqual(s.apply(event(8, "totals", #""totals":{"cost_usd":0.6,"usage":{"output":20},"context":900}"#)), .applied)
        XCTAssertTrue(s.working)
        XCTAssertEqual(s.costUSD, 0.6)
        XCTAssertEqual(s.usage.output, 20)
        XCTAssertEqual(s.context, 900)
        XCTAssertEqual(s.apply(event(9, "status", #""status":"idle","result":{"cost_usd":0.25},"totals":{"cost_usd":0.75,"usage":{"input":3,"output":40,"cache_read":900,"cache_create":10},"context":953,"context_window":200000}"#)), .applied)
        XCTAssertFalse(s.working)
        XCTAssertEqual(s.costUSD, 0.75, "the totals replace the cost, they are not added to it")
        XCTAssertEqual(s.usage.total, 953)
        XCTAssertEqual(s.usage.output, 40)
        XCTAssertEqual(s.context, 953)
        XCTAssertEqual(s.contextWindow, 200000)
        XCTAssertEqual(s.seq, 9)
    }

    func testChangesAlreadyInTheSnapshotAreSkippedAndEarlyOnesWait() {
        var s = ChatState()
        // two changes arrive while the snapshot is still on its way
        XCTAssertEqual(s.apply(event(3, "message", #""message":\#(message("a1", "assistant", "old"))"#)), .skipped)
        XCTAssertEqual(s.apply(event(4, "message", #""message":\#(message("a1", "assistant", "new"))"#)), .skipped)
        XCTAssertTrue(s.messages.isEmpty)
        // the snapshot already includes change 3
        XCTAssertEqual(s.load(json(#"{"seq":3,"epoch":"e1","status":"working","messages":[\#(message("a1", "assistant", "old"))]}"#)), .applied)
        XCTAssertEqual(s.messages[0].text, "new")
        XCTAssertEqual(s.seq, 4)
    }

    func testAMissedChangeIsReportedAsAGap() {
        var s = ChatState()
        s.load(json(#"{"seq":10,"epoch":"e1","status":"idle","messages":[]}"#))
        XCTAssertEqual(s.apply(event(10, "status", #""status":"working""#)), .skipped)
        XCTAssertEqual(s.apply(event(12, "status", #""status":"working""#)), .gap)
        XCTAssertFalse(s.working, "a change after a gap must not be applied")
        XCTAssertEqual(s.seq, 10)
        // a held change that leaves a gap after the snapshot says so too
        var t = ChatState()
        t.apply(event(20, "status", #""status":"working""#))
        XCTAssertEqual(t.load(json(#"{"seq":10,"epoch":"e1","status":"idle","messages":[]}"#)), .gap)
    }

    func testPermissionsComeAndGo() {
        var s = ChatState()
        s.load(json(#"{"seq":0,"epoch":"e1","status":"working","messages":[],"permissions":[{"id":"p0","tool":"Read","summary":"a"}]}"#))
        XCTAssertEqual(s.permissions.map(\.id), ["p0"])
        s.apply(event(1, "permission", #""permission":{"id":"p1","tool":"Bash","summary":"ls -la"}"#))
        s.apply(event(2, "permission", #""permission":{"id":"p1","tool":"Bash","summary":"ls -la"}"#))
        XCTAssertEqual(s.permissions.map(\.id), ["p0", "p1"])
        XCTAssertEqual(s.permissions[1].tool, "Bash")
        XCTAssertEqual(s.permissions[1].summary, "ls -la")
        s.apply(event(3, "resolved", #""id":"p0""#))
        XCTAssertEqual(s.permissions.map(\.id), ["p1"])
        s.apply(event(4, "exit", #""code":3"#))
        XCTAssertTrue(s.exited)
        XCTAssertEqual(s.exitCode, 3)
        XCTAssertTrue(s.permissions.isEmpty)
        XCTAssertFalse(s.working)
    }

    func testResetEventAsksForAFreshSnapshot() {
        var s = ChatState()
        s.load(json(#"{"seq":0,"epoch":"e1","status":"idle","messages":[]}"#))
        XCTAssertEqual(s.apply(json(#"{"type":"reset"}"#)), .gap)
        XCTAssertFalse(s.exited)
    }

    func testToolPartsKeepTheirResult() {
        var s = ChatState()
        s.load(json(#"{"seq":0,"epoch":"e1","status":"working","messages":[{"id":"a","role":"assistant","parts":[{"type":"thinking","text":""},{"type":"tool","tool_id":"t","tool":"Bash","summary":"ls","input":"{}","result":"total 0","done":true,"is_error":true}]}]}"#))
        let parts = s.messages[0].parts
        XCTAssertEqual(parts[0].kind, .thinking)
        XCTAssertEqual(parts[1].kind, .tool)
        XCTAssertEqual(parts[1].tool, "Bash")
        XCTAssertEqual(parts[1].result, "total 0")
        XCTAssertTrue(parts[1].done)
        XCTAssertTrue(parts[1].isError)
        XCTAssertTrue(s.messages[0].hasContent)
        XCTAssertEqual(s.messages[0].text, "")
    }

    func testDeliveredCaptionAndTypingDots() {
        var s = ChatState()
        s.load(json(#"{"seq":0,"epoch":"e1","status":"idle","messages":[]}"#))
        XCTAssertFalse(s.typing)
        XCTAssertNil(s.deliveredID)
        // sent, agent working, nothing back yet: dots, and not yet delivered
        s.apply(event(1, "message", #""message":\#(message("u1", "user", "hi"))"#))
        s.apply(event(2, "status", #""status":"working""#))
        XCTAssertTrue(s.typing)
        XCTAssertNil(s.deliveredID)
        // the agent takes it: delivered, still dots until it writes something
        s.apply(event(3, "message", #""message":\#(message("u1", "user", "hi", delivered: true))"#))
        XCTAssertEqual(s.deliveredID, "u1")
        s.apply(event(4, "message", #""message":{"id":"a1","role":"assistant","streaming":true,"parts":[{"type":"thinking","text":""}]}"#))
        XCTAssertTrue(s.typing)
        // words arrive: dots go, and "Delivered" goes with the reply under it
        s.apply(event(5, "message", #""message":\#(message("a1", "assistant", "Hi", streaming: true))"#))
        XCTAssertFalse(s.typing)
        XCTAssertNil(s.deliveredID)
    }

    func testInfoAndSnapshotCarryModeAndUsage() {
        var s = ChatState()
        s.load(json(#"{"seq":0,"epoch":"e1","status":"idle","messages":[],"cost_usd":0.2,"usage":{"output":5},"context":10,"context_window":100,"permission_mode":"plan","model":"m1"}"#))
        XCTAssertEqual(s.permissionMode, "plan")
        XCTAssertEqual(s.model, "m1")
        XCTAssertEqual(s.usage.output, 5)
        s.apply(event(1, "info", #""model":"m2","permission_mode":"acceptEdits""#))
        XCTAssertEqual(s.model, "m2")
        XCTAssertEqual(s.permissionMode, "acceptEdits")
        // an info event without a field leaves it as it was
        s.apply(event(2, "info", #""model":"m3""#))
        XCTAssertEqual(s.model, "m3")
        XCTAssertEqual(s.permissionMode, "acceptEdits")
    }

    func testStatusStripWording() {
        XCTAssertEqual(ChatFormat.cost(0), "$0.00")
        XCTAssertEqual(ChatFormat.cost(0.0042), "<$0.01")
        XCTAssertEqual(ChatFormat.cost(0.0123), "$0.01")
        XCTAssertEqual(ChatFormat.cost(12.5), "$12.50")
        XCTAssertEqual(ChatFormat.cost(1234.5), "$1,234.50")
        XCTAssertEqual(ChatFormat.cost(1234567.891), "$1,234,567.89")
        XCTAssertEqual(Money.usd(999.99), "$999.99")
        XCTAssertEqual(Money.usd(-1000), "-$1,000.00")
        XCTAssertEqual(ChatFormat.tokens(950), "950")
        XCTAssertEqual(ChatFormat.tokens(1_000), "1k")
        XCTAssertEqual(ChatFormat.tokens(12_400), "12.4k")
        XCTAssertEqual(ChatFormat.tokens(250_000), "250k")
        XCTAssertEqual(ChatFormat.tokens(1_260_000), "1.3M")
        XCTAssertEqual(ChatFormat.tokens(2_000_000), "2M")
        XCTAssertEqual(ChatFormat.contextFraction(used: 50, window: 200), 0.25)
        XCTAssertEqual(ChatFormat.contextFraction(used: 500, window: 200), 1)
        XCTAssertNil(ChatFormat.contextFraction(used: 5, window: 0))
        XCTAssertEqual(ChatFormat.mode("default"), "Asks first")
        XCTAssertEqual(ChatFormat.mode("acceptEdits"), "Auto-edits")
        XCTAssertEqual(ChatFormat.mode(""), "")
        XCTAssertEqual(ChatFormat.mode("something new"), "something new")
    }

    func testQuestionsAreParsedAndAnswered() {
        var s = ChatState()
        s.load(json(#"{"seq":0,"epoch":"e1","status":"working","messages":[],"permissions":[]}"#))
        s.apply(event(1, "permission", #""permission":{"id":"q1","tool":"AskUserQuestion","questions":[{"question":"Which color?","header":"Color","options":[{"label":"Red","description":"warm"},{"label":"Blue"}]},{"question":"Toppings?","multi_select":true,"options":[{"label":"Cheese"},{"label":"Onion"}]}]}"#))
        let p = s.permissions[0]
        XCTAssertTrue(p.isQuestion)
        XCTAssertEqual(p.questions.map(\.question), ["Which color?", "Toppings?"])
        XCTAssertEqual(p.questions[0].header, "Color")
        XCTAssertEqual(p.questions[0].options.map(\.label), ["Red", "Blue"])
        XCTAssertEqual(p.questions[0].options[0].detail, "warm")
        XCTAssertFalse(p.questions[0].multiSelect)
        XCTAssertTrue(p.questions[1].multiSelect)
        // an ordinary tool request is not a question
        s.apply(event(2, "permission", #""permission":{"id":"p2","tool":"Bash","summary":"ls"}"#))
        XCTAssertFalse(s.permissions[1].isQuestion)

        let color = p.questions[0], toppings = p.questions[1]
        var a = ChatAnswers()
        XCTAssertFalse(a.complete(for: p.questions))
        a.pick(color, "Red")
        a.pick(color, "Blue") // single choice: the last pick wins
        XCTAssertEqual(a.answer(color), "Blue")
        XCTAssertTrue(a.isPicked(color, "Blue"))
        XCTAssertFalse(a.isPicked(color, "Red"))
        a.pick(color, "Blue") // picking it again clears it
        XCTAssertEqual(a.answer(color), "")
        a.pick(color, "Blue")
        a.pick(toppings, "Cheese")
        a.pick(toppings, "Onion")
        a.pick(toppings, "Cheese") // multiple choice toggles
        XCTAssertEqual(a.answer(toppings), "Onion")
        a.pick(toppings, "Cheese")
        XCTAssertTrue(a.complete(for: p.questions))
        XCTAssertEqual(a.reply(for: p.questions), ["Which color?": "Blue", "Toppings?": "Onion, Cheese"])
    }

    func testTypingYourOwnAnswer() {
        let q = ChatQuestion(try! JSONSerialization.jsonObject(with: Data(#"{"question":"Name?","options":[{"label":"Ann"},{"label":"Bo"}]}"#.utf8)) as! JSON)
        var a = ChatAnswers()
        a.pick(q, "Ann")
        a.write(q, "  Cy ")
        XCTAssertEqual(a.answer(q), "Cy", "typing replaces the pick on a single-choice question")
        a.pick(q, "Bo")
        XCTAssertEqual(a.answer(q), "Bo", "picking replaces what was typed")
        a.write(q, "   ")
        XCTAssertEqual(a.answer(q), "Bo")
        let many = ChatQuestion(try! JSONSerialization.jsonObject(with: Data(#"{"question":"Pick","multi_select":true,"options":[{"label":"A"}]}"#.utf8)) as! JSON)
        var b = ChatAnswers()
        b.pick(many, "A")
        b.write(many, "plus B")
        XCTAssertEqual(b.answer(many), "A, plus B", "on a multiple-choice question typed text is added")
        XCTAssertFalse(ChatAnswers().complete(for: []))
    }

    func testLoadResetsAndEmptyIDsAreIgnored() {
        var s = ChatState()
        s.load(json(#"{"seq":2,"epoch":"e1","status":"working","messages":[{"id":"","role":"user","parts":[]},\#(message("u1", "user", "x"))]}"#))
        XCTAssertEqual(s.messages.map(\.id), ["u1"])
        s.load(json(#"{"seq":0,"epoch":"e1","status":"idle","messages":[]}"#))
        XCTAssertTrue(s.messages.isEmpty)
        XCTAssertFalse(s.working)
        s.reset()
        XCTAssertFalse(s.loaded)
    }

    // MARK: windowed thread

    private func msgs(_ range: ClosedRange<Int>) -> String {
        range.map { message("m\($0)", "user", "t\($0)") }.joined(separator: ",")
    }

    private func page(_ range: ClosedRange<Int>, older: Bool = false, newer: Bool = false, seq: Int = 1) -> JSON {
        json(#"{"seq":\#(seq),"epoch":"e1","has_older":\#(older),"has_newer":\#(newer),"messages":[\#(msgs(range))]}"#)
    }

    private func windowed(_ range: ClosedRange<Int>, older: Bool = true, extra: String = "") -> ChatState {
        var s = ChatState()
        s.load(json(#"{"seq":1,"epoch":"e1","status":"idle","has_older":\#(older),\#(extra)"messages":[\#(msgs(range))]}"#))
        return s
    }

    func testLoadReadsHasOlder() {
        let s = windowed(100...119)
        XCTAssertTrue(s.hasOlder)
        XCTAssertFalse(s.hasNewer)
        XCTAssertEqual(s.messages.count, 20)
    }

    func testPrependAddsOlderMessagesAndTrimsTheEnd() {
        var s = windowed(100...219)  // 120 held
        XCTAssertTrue(s.prepend(page(70...99, older: true)))
        XCTAssertEqual(s.messages.count, 150)
        XCTAssertEqual(s.messages.first?.id, "m70")
        XCTAssertFalse(s.hasNewer)
        XCTAssertTrue(s.prepend(page(40...69, older: false)))
        XCTAssertEqual(s.messages.count, ChatState.windowCap)
        XCTAssertEqual(s.messages.first?.id, "m40")
        XCTAssertEqual(s.messages.last?.id, "m189")
        XCTAssertTrue(s.hasNewer)
        XCTAssertFalse(s.hasOlder)
        // the index still finds messages after the shuffle
        s.apply(event(2, "message", #""message":\#(message("m50", "user", "changed"))"#))
        XCTAssertEqual(s.messages.first(where: { $0.id == "m50" })?.text, "changed")
        XCTAssertFalse(s.prepend(page(40...69)), "duplicates add nothing")
    }

    func testAppendNewerTrimsTheFront() {
        var s = windowed(0...149)
        s.prepend(page(0...0))  // no-op duplicate
        XCTAssertFalse(s.appendNewer(page(150...179, newer: false)))
        XCTAssertEqual(s.messages.count, ChatState.windowCap)
        XCTAssertEqual(s.messages.first?.id, "m30")
        XCTAssertTrue(s.hasOlder)
        XCTAssertFalse(s.hasNewer)
    }

    func testAppendNewerAsksForAReloadWhenItMayHaveMissedChanges() {
        var s = windowed(0...9)
        s.apply(event(2, "status", #""status":"working""#))
        XCTAssertTrue(s.appendNewer(page(10...12, seq: 1)))
    }

    func testLiveMessageTrimsTheFrontAtTheCap() {
        var s = windowed(0...149)
        s.apply(event(2, "message", #""message":\#(message("new", "assistant", "hi"))"#))
        XCTAssertEqual(s.messages.count, ChatState.windowCap)
        XCTAssertEqual(s.messages.first?.id, "m1")
        XCTAssertEqual(s.messages.last?.id, "new")
        XCTAssertTrue(s.hasOlder)
    }

    func testLiveNewMessageIsIgnoredWhileScrolledAwayFromTheEnd() {
        var s = windowed(0...199)
        s.prepend(page(0...0))
        XCTAssertFalse(s.hasNewer)
        var t = windowed(100...159)
        t.prepend(page(50...99, older: true))
        t.prepend(page(0...49, older: true))
        XCTAssertTrue(t.hasNewer)
        let before = t.messages.map(\.id)
        XCTAssertEqual(t.apply(event(2, "message", #""message":\#(message("new", "assistant", "hi"))"#)), .applied)
        XCTAssertEqual(t.messages.map(\.id), before)
        XCTAssertEqual(t.seq, 2, "the sequence still advances")
        XCTAssertNil(t.deliveredID)
        XCTAssertFalse(t.typing)
    }

    func testATrimmedBackgroundCommandStaysInTheActivityScan() {
        let bg = #"{"id":"bg","role":"assistant","at":"2026-12-15T10:00:00Z","parts":[{"type":"tool","tool_id":"t1","tool":"Bash","done":true,"input":"{\"command\":\"make serve\",\"run_in_background\":true}"}]}"#
        var s = windowed(0...148, extra: #""active":[\#(bg)],"#)
        XCTAssertEqual(s.active.map(\.id), ["bg"])
        XCTAssertEqual(ChatActivity.running(in: s.activityMessages, working: false).count, 1)
        // trimmed out of the window by live messages
        var t = ChatState()
        t.load(json(#"{"seq":1,"epoch":"e1","status":"idle","messages":[\#(bg),\#(msgs(0...148))]}"#))
        t.apply(event(2, "message", #""message":\#(message("n1", "assistant", "a"))"#))
        t.apply(event(3, "message", #""message":\#(message("n2", "assistant", "b"))"#))
        XCTAssertFalse(t.messages.contains { $0.id == "bg" })
        XCTAssertEqual(ChatActivity.running(in: t.activityMessages, working: false).count, 1)
        s.reset()
    }

    func testARestartedAgentIsAGapEvenWhenTheNumbersLookRight() {
        var s = ChatState()
        s.load(json(#"{"seq":5,"epoch":"old","status":"idle","messages":[]}"#))
        // the agent was relaunched: its events start over at 1 under a new epoch
        XCTAssertEqual(s.apply(json(#"{"seq":1,"epoch":"new","type":"status","status":"working"}"#)), .gap)
        XCTAssertEqual(s.apply(json(#"{"seq":6,"epoch":"new","type":"status","status":"working"}"#)), .gap)
        XCTAssertFalse(s.working)
        s.load(json(#"{"seq":1,"epoch":"new","status":"working","messages":[]}"#))
        XCTAssertEqual(s.epoch, "new")
        XCTAssertTrue(s.working)
    }

    func testCodeFencesBecomeTheirOwnSegments() {
        let text = "Here you go:\n\n```swift\nlet x = 1\n\nprint(x)\n```\nThat prints 1.\n```\nstill typing"
        XCTAssertEqual(ChatText.segments(text), [
            .init(code: false, text: "Here you go:", language: ""),
            .init(code: true, text: "let x = 1\n\nprint(x)", language: "swift"),
            .init(code: false, text: "That prints 1.", language: ""),
            .init(code: true, text: "still typing", language: ""),
        ])
        XCTAssertEqual(ChatText.segments("plain"), [.init(code: false, text: "plain", language: "")])
        XCTAssertEqual(ChatText.segments("   \n"), [])
        XCTAssertEqual(ChatText.segments("```\n```"), [.init(code: true, text: "", language: "")])
    }

    func testMarkdownTable() {
        let text = "Intro\n| Name | Qty |\n|---|:-:|\n| a | 1 |\n| b |\n\nafter"
        XCTAssertEqual(MarkdownBlock.parse(text), [
            .paragraph("Intro"),
            .table(header: ["Name", "Qty"], rows: [["a", "1"], ["b", ""]]),
            .paragraph("after"),
        ])
        XCTAssertEqual(MarkdownBlock.parse("a | b"), [.paragraph("a | b")])
    }

    func testMarkdownBlocks() {
        let text = "# Title\nsome *text*\nmore\n\n- one\n  - nested\n2. two\n> quoted\n> again\n---\n#nothash"
        XCTAssertEqual(MarkdownBlock.parse(text), [
            .heading(level: 1, text: "Title"),
            .paragraph("some *text*\nmore"),
            .item(marker: "\u{2022}", indent: 0, text: "one"),
            .item(marker: "\u{2022}", indent: 1, text: "nested"),
            .item(marker: "2.", indent: 0, text: "two"),
            .quote("quoted\nagain"),
            .rule,
            .paragraph("#nothash"),
        ])
        XCTAssertEqual(MarkdownBlock.parse("plain"), [.paragraph("plain")])
        XCTAssertEqual(MarkdownBlock.parse("-not a list"), [.paragraph("-not a list")])
    }
}

final class ChatActivityTests: XCTestCase {
    private func state(_ parts: String) -> ChatState {
        var s = ChatState()
        let snap = #"{"seq":1,"epoch":"e","status":"working","permissions":[],"messages":[{"id":"a1","role":"assistant","at":"2026-12-15T10:00:00Z","parts":\#(parts)}]}"#
        s.load(try! JSONSerialization.jsonObject(with: Data(snap.utf8)) as! JSON)
        return s
    }

    func testRunningSubagentsAndCommandsArePinnedUntilTheyFinish() {
        let s = state(#"""
        [{"type":"tool","tool_id":"t1","tool":"Agent","input":"{\"description\":\"Audit the API\"}"},
         {"type":"tool","tool_id":"t2","tool":"Agent","input":"{\"description\":\"Old\"}","done":true},
         {"type":"tool","tool_id":"t3","tool":"Bash","input":"{\"command\":\"make test\"}"},
         {"type":"tool","tool_id":"t4","tool":"Bash","input":"{\"command\":\"npm run dev\",\"run_in_background\":true}","result":"Command running in background with ID: bash_7","done":true},
         {"type":"tool","tool_id":"t5","tool":"Bash","input":"{\"command\":\"ls\"}","done":true}]
        """#)
        let a = ChatActivity.running(in: s.messages, working: s.working)
        XCTAssertEqual(a.map(\.id), ["t1", "t3", "t4"])
        XCTAssertEqual(a[0].title, "Audit the API")
        XCTAssertEqual(a[0].kind, .subagent)
        XCTAssertEqual(a[2].messageID, "a1")
    }

    func testNothingForegroundIsRunningWhileTheAgentIsIdle() {
        var s = state(#"""
        [{"type":"tool","tool_id":"t1","tool":"Agent","input":"{}"},
         {"type":"tool","tool_id":"t3","tool":"Bash","input":"{\"command\":\"make\"}"},
         {"type":"tool","tool_id":"t4","tool":"Bash","input":"{\"command\":\"dev\",\"run_in_background\":true}","result":"Command running in background with ID: bx1. Out","done":true},
         {"type":"tool","tool_id":"t5","tool":"Bash","input":"{\"command\":\"dev2\",\"run_in_background\":true}","result":"Command running in background with ID: bx2. Out","done":true,"finished":true}]
        """#)
        s.apply(["type": "status", "status": "idle", "epoch": "e", "seq": 2])
        let a = ChatActivity.running(in: s.messages, working: s.working)
        XCTAssertEqual(a.map(\.id), ["t4"])
        XCTAssertEqual(a[0].shellID, "bx1")
    }

    func testStoppingABackgroundCommandUnpinsIt() {
        let s = state(#"""
        [{"type":"tool","tool_id":"t4","tool":"Bash","input":"{\"command\":\"npm run dev\",\"run_in_background\":true}","result":"started with ID: bash_7","done":true},
         {"type":"tool","tool_id":"t6","tool":"KillShell","input":"{\"shell_id\":\"bash_7\"}","done":true}]
        """#)
        XCTAssertTrue(ChatActivity.running(in: s.messages, working: s.working).isEmpty)
    }

    func testRunningInAThreadIsEmptyOnceTheAgentHasExited() {
        var s = state(#"""
        [{"type":"tool","tool_id":"t4","tool":"Bash","input":"{\"command\":\"dev\",\"run_in_background\":true}","result":"started with ID: bash_7","done":true}]
        """#)
        XCTAssertEqual(ChatActivity.running(in: s).map(\.id), ["t4"])
        s.apply(["type": "exit", "code": 0, "epoch": "e", "seq": 2])
        XCTAssertEqual(ChatActivity.running(in: s), [])
    }
}
