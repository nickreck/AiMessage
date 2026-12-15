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
        XCTAssertEqual(s.apply(event(8, "status", #""status":"idle","result":{"cost_usd":0.25}"#)), .applied)
        XCTAssertFalse(s.working)
        XCTAssertEqual(s.costUSD, 0.75)
        XCTAssertEqual(s.seq, 8)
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
}
