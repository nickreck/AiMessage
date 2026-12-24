import Foundation
import XCTest
@testable import AgentKit

final class ToolGroupTests: XCTestCase {
    /// Parts built from the same JSON the daemon sends, so the tests read like real threads.
    private func parts(_ json: String) -> [ChatPart] {
        let list = try! JSONSerialization.jsonObject(with: Data(json.utf8)) as! [JSON]
        return list.map(ChatPart.init)
    }

    private func call(_ id: String, _ tool: String, done: Bool = true, error: Bool = false) -> String {
        #"{"type":"tool","tool_id":"\#(id)","tool":"\#(tool)","input":"{}","done":\#(done),"is_error":\#(error)}"#
    }

    private func text(_ s: String) -> String { #"{"type":"text","text":"\#(s)"}"# }

    private func groups(_ blocks: [MessageBlock]) -> [ToolGroup] {
        blocks.compactMap { if case .group(let g) = $0 { return g } else { return nil } }
    }

    func testConsecutiveCallsFormOneGroupAndTextBreaksIt() {
        let p = parts("[\(text("Let me look.")),\(call("t1", "Read")),\(call("t2", "Grep")),\(text("Done.")),\(call("t3", "Bash"))]")
        let blocks = MessageBlock.blocks(in: p)
        XCTAssertEqual(blocks.map(\.id), ["p0", "gt1", "p3", "gt3"])
        XCTAssertEqual(groups(blocks)[0].calls.map(\.toolID), ["t1", "t2"])
        XCTAssertEqual(groups(blocks)[1].calls.map(\.toolID), ["t3"])
    }

    private func message(_ id: String, _ role: String, _ partsJSON: String) -> ChatMessage {
        ChatMessage(try! JSONSerialization.jsonObject(with: Data(#"{"id":"\#(id)","role":"\#(role)","parts":\#(partsJSON)}"#.utf8)) as! JSON)!
    }

    private func shape(_ blocks: [[MessageBlock]]) -> [[String]] { blocks.map { $0.map(\.id) } }

    func testToolCallsInConsecutiveMessagesJoinOneGroup() {
        let thread = MessageBlock.thread([
            message("m1", "assistant", "[\(text("Let me look."))]"),
            message("m2", "assistant", "[\(call("t1", "Bash"))]"),
            message("m3", "assistant", "[\(call("t2", "Read")),\(call("t3", "Grep"))]"),
            message("m4", "assistant", "[\(call("t4", "Bash", done: false))]"),
            message("m5", "assistant", "[\(text("Done."))]"),
        ])
        XCTAssertEqual(shape(thread), [["p0"], ["gt1"], [], [], ["p0"]])
        XCTAssertEqual(groups(thread[1])[0].calls.map(\.toolID), ["t1", "t2", "t3", "t4"])
        XCTAssertEqual(groups(thread[1])[0].state, .running)
    }

    func testAMessageFromYouOrVisibleWordsBreakTheRun() {
        let thread = MessageBlock.thread([
            message("m1", "assistant", "[\(call("t1", "Bash"))]"),
            message("m2", "user", "[\(text("stop"))]"),
            message("m3", "assistant", "[\(call("t2", "Bash"))]"),
            message("m4", "assistant", "[\(call("t3", "Bash")),\(text("Found it."))]"),
            message("m5", "assistant", "[\(call("t4", "Bash"))]"),
        ])
        // m4's call joins m3's group; its words stay, and end the run, so m5 starts a new group.
        XCTAssertEqual(shape(thread), [["gt1"], ["p0"], ["gt2"], ["p1"], ["gt4"]])
        XCTAssertEqual(groups(thread[2])[0].calls.map(\.toolID), ["t2", "t3"])
    }

    func testReasoningOnlyMessageDoesNotBreakTheRun() {
        let thread = MessageBlock.thread([
            message("m1", "assistant", "[\(call("t1", "Bash"))]"),
            message("m2", "assistant", #"[{"type":"thinking","text":"hmm"}]"#),
            message("m3", "assistant", "[\(call("t2", "Bash"))]"),
        ])
        XCTAssertEqual(shape(thread), [["gt1"], [], []])
        XCTAssertEqual(groups(thread[0])[0].calls.count, 2)
    }

    func testJoinedGroupKeepsItsIdWhileCallsStream() {
        let early = MessageBlock.thread([message("m1", "assistant", "[\(call("t1", "Bash"))]")])
        let later = MessageBlock.thread([message("m1", "assistant", "[\(call("t1", "Bash"))]"),
                                         message("m2", "assistant", "[\(call("t2", "Bash"))]")])
        XCTAssertEqual(early[0].map(\.id), later[0].map(\.id))
    }

    func testCountLabelSaysHowManyCalls() {
        let one = groups(MessageBlock.blocks(in: parts("[\(call("t1", "Read"))]")))[0]
        let three = groups(MessageBlock.blocks(in: parts("[\(call("t1", "Read")),\(call("t2", "Bash")),\(call("t3", "Grep"))]")))[0]
        XCTAssertEqual(one.countLabel, "1 call")
        XCTAssertEqual(three.countLabel, "3 calls")
    }

    func testHiddenReasoningAndEmptyTextDoNotBreakARun() {
        let p = parts(#"""
        [{"type":"tool","tool_id":"t1","tool":"Read","input":"{}","done":true},
         {"type":"thinking","text":"hmm"},
         {"type":"text","text":""},
         {"type":"tool","tool_id":"t2","tool":"Read","input":"{}","done":true}]
        """#)
        let blocks = MessageBlock.blocks(in: p)
        XCTAssertEqual(blocks.count, 1)
        XCTAssertEqual(groups(blocks)[0].calls.map(\.toolID), ["t1", "t2"])
    }

    func testPicturesAndFilesBreakARun() {
        let p = parts(#"""
        [{"type":"tool","tool_id":"t1","tool":"Read","input":"{}","done":true},
         {"type":"image","name":"a.png","path":"/tmp/a.png","mime":"image/png"},
         {"type":"tool","tool_id":"t2","tool":"Read","input":"{}","done":true}]
        """#)
        XCTAssertEqual(MessageBlock.blocks(in: p).map(\.id), ["gt1", "p1", "gt2"])
    }

    func testGroupIdIsTheFirstCallAndSurvivesGrowth() {
        let before = MessageBlock.blocks(in: parts("[\(call("t1", "Bash", done: false))]"))
        let after = MessageBlock.blocks(in: parts("[\(call("t1", "Bash")),\(call("t2", "Bash", done: false))]"))
        XCTAssertEqual(before.map(\.id), after.map(\.id))
    }

    func testFinishedCallsKeepTheirStatusAsLaterCallsStream() {
        let early = MessageBlock.blocks(in: parts("[\(call("t1", "Bash")),\(call("t2", "Bash", done: false))]"))
        let later = MessageBlock.blocks(in: parts("[\(call("t1", "Bash")),\(call("t2", "Bash", error: true)),\(call("t3", "Read", done: false))]"))
        let g = groups(later)[0]
        XCTAssertEqual(early.map(\.id), later.map(\.id))
        XCTAssertEqual(g.calls.map { ToolGroup.state(of: $0) }, [.completed, .failed, .running])
        XCTAssertEqual(g.calls.map(\.toolID), ["t1", "t2", "t3"])
        XCTAssertEqual(g.state, .running)
    }

    func testCallsWithoutIdsGetAStableIndexedID() {
        let blocks = MessageBlock.blocks(in: parts("[\(text("hi")),\(call("", "Bash"))]"))
        XCTAssertEqual(blocks.map(\.id), ["p0", "g#1"])
    }

    func testStateOfOneCall() {
        XCTAssertEqual(ToolGroup.state(of: parts("[\(call("a", "Bash", done: false))]")[0]), .running)
        XCTAssertEqual(ToolGroup.state(of: parts("[\(call("a", "Bash"))]")[0]), .completed)
        XCTAssertEqual(ToolGroup.state(of: parts("[\(call("a", "Bash", error: true))]")[0]), .failed)
    }

    func testGroupStateRunsThenFailsThenCompletes() {
        let running = groups(MessageBlock.blocks(in: parts("[\(call("a", "Bash", error: true)),\(call("b", "Bash", done: false))]")))[0]
        XCTAssertEqual(running.state, .running)
        XCTAssertEqual(running.failedCount, 1)
        XCTAssertEqual(running.runningCount, 1)

        let failed = groups(MessageBlock.blocks(in: parts("[\(call("a", "Bash")),\(call("b", "Bash", error: true))]")))[0]
        XCTAssertEqual(failed.state, .failed)

        let done = groups(MessageBlock.blocks(in: parts("[\(call("a", "Bash")),\(call("b", "Read"))]")))[0]
        XCTAssertEqual(done.state, .completed)
        XCTAssertEqual(done.failedCount, 0)
    }

    func testSummaryNamesEachKindOfWorkInOrder() {
        let g = groups(MessageBlock.blocks(in: parts("[\(call("a", "Bash")),\(call("b", "Read")),\(call("c", "Bash")),\(call("d", "Read")),\(call("e", "Edit"))]")))[0]
        XCTAssertEqual(g.summary, "Ran 2 commands, read 2 files, made 1 edit")
    }

    func testSummarySingularsAndUnknownTools() {
        let g = groups(MessageBlock.blocks(in: parts("[\(call("a", "Agent")),\(call("b", "Grep")),\(call("c", "Grep")),\(call("d", "mcp__x__thing"))]")))[0]
        XCTAssertEqual(g.summary, "Started 1 subagent, ran 2 searches, mcp__x__thing × 1")
    }

    func testKindMapping() {
        XCTAssertEqual(ToolGroup.Kind(tool: "WebSearch"), .web)
        XCTAssertEqual(ToolGroup.Kind(tool: "Task"), .subagent)
        XCTAssertEqual(ToolGroup.Kind(tool: "Whatever"), .other("Whatever"))
    }
}
