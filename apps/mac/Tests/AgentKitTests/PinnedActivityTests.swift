import Foundation
import XCTest
@testable import AgentKit

final class PinnedActivityTests: XCTestCase {
    private func message(_ calls: [String]) -> [ChatMessage] {
        let json = #"{"id":"m1","role":"assistant","parts":[\#(calls.joined(separator: ","))]}"#
        let j = try! JSONSerialization.jsonObject(with: Data(json.utf8)) as! JSON
        return [ChatMessage(j)!]
    }

    private func call(_ id: String, _ tool: String, input: String, done: Bool = false) -> String {
        let escaped = input.replacingOccurrences(of: "\"", with: "\\\"")
        return #"{"type":"tool","tool_id":"\#(id)","tool":"\#(tool)","input":"\#(escaped)","done":\#(done)}"#
    }

    private func running() -> [ChatActivity] {
        ChatActivity.running(in: message([
            call("fg", "Bash", input: #"{"command":"ls"}"#),
            call("bg", "Bash", input: #"{"command":"sleep 99","run_in_background":true}"#),
            call("sub", "Agent", input: #"{"description":"look"}"#),
        ]), working: true)
    }

    func testQuickForegroundCommandIsNotPinnedUntilSettled() {
        let items = running()
        XCTAssertEqual(Set(items.map(\.id)), ["fg", "bg", "sub"])
        XCTAssertEqual(Set(ChatActivity.pinned(items, settled: []).map(\.id)), ["bg", "sub"])
        XCTAssertEqual(Set(ChatActivity.pinned(items, settled: ["fg"]).map(\.id)), ["fg", "bg", "sub"])
    }

    func testAnIgnoredToolWithAMalformedInputChangesNothing() {
        let calls = [
            call("fg", "Bash", input: #"{"command":"ls"}"#),
            call("bg", "Bash", input: #"{"command":"sleep 99","run_in_background":true}"#),
            call("sub", "Agent", input: #"{"description":"look"}"#),
        ]
        let read = call("r", "Read", input: #"{"file_path": "/a", not json"#)
        XCTAssertEqual(ChatActivity.running(in: message(calls + [read]), working: true), running())
    }

    func testAnimationKeyIgnoresACallJoiningAGroupButNotNewText() throws {
        func parts(_ json: String) -> [ChatPart] {
            (try! JSONSerialization.jsonObject(with: Data(json.utf8)) as! [JSON]).map(ChatPart.init)
        }
        let one = parts("[\(call("t1", "Read", input: "{}", done: true))]")
        let two = parts("[\(call("t1", "Read", input: "{}", done: true)),\(call("t2", "Read", input: "{}"))]")
        XCTAssertEqual(MessageBlock.animationKey(in: one), MessageBlock.animationKey(in: two))
        let words = parts(#"[{"type":"text","text":""}]"#)
        let spoken = parts(#"[{"type":"text","text":"hi"}]"#)
        XCTAssertNotEqual(MessageBlock.animationKey(in: words), MessageBlock.animationKey(in: spoken))
    }
}
