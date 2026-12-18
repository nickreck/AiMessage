import Foundation
import XCTest
@testable import AgentKit

final class PlannerChatTests: XCTestCase {
    private func chat(_ json: String) -> PlannerChat {
        PlannerChat(try! JSONSerialization.jsonObject(with: Data(json.utf8)) as! JSON)
    }

    private let sample = #"""
    {"unread": 2, "last_read": 4, "messages": [
      {"id": 9, "at": "2026-12-18T10:30:00Z", "from": "planner", "kind": "update", "title": "Plan updated", "text": "Version 2 adds a lockout."},
      {"id": 5, "at": "2026-12-18T10:00:00Z", "from": "you", "kind": "message", "text": "Also lock the account."},
      {"id": 6, "at": "2026-12-18T10:01:00Z", "from": "planner", "kind": "reply", "text": "Done, I added it.", "reply_to": 5},
      {"id": 7, "at": "2026-12-18T10:02:00Z", "from": "planner", "kind": "reply", "text": "One more thing."},
      {"id": 8, "at": "2026-12-18T10:20:00Z", "from": "planner", "kind": "question", "title": "Lockout", "text": "How long?",
       "question_id": 40, "open": true,
       "questions": [{"question": "How long is the lockout?", "header": "Lockout", "options": [{"label": "5 minutes", "description": ""}], "multi_select": false}]},
      {"id": 0, "from": "you", "kind": "message", "text": "dropped: no id"},
      {"id": 10, "at": "bad date", "from": "robot", "kind": "poke", "text": "unknown kind"}
    ]}
    """#

    func testDecodesItemsInOrderAndSkipsBadOnes() {
        let c = chat(sample)
        XCTAssertEqual(c.items.map(\.id), [5, 6, 7, 8, 9, 10])
        XCTAssertEqual(c.unread, 2)
        XCTAssertEqual(c.lastRead, 4)
        XCTAssertEqual(c.newestID, 10)
        XCTAssertTrue(c.items[0].isMine)
        XCTAssertEqual(c.items[1].replyTo, 5)
        XCTAssertEqual(c.items[3].kind, .question)
        XCTAssertTrue(c.items[3].open)
        XCTAssertEqual(c.items[5].kind, .update, "an unknown kind reads as an update")
        XCTAssertEqual(c.items[5].from, "planner", "an unknown sender is the planner")
        XCTAssertNil(c.items[5].date)
    }

    func testAQuestionBecomesTheEntryTheCardAnswers() {
        let q = chat(sample).items[3]
        let entry = q.questionEntry
        XCTAssertEqual(entry?.id, 40)
        XCTAssertEqual(entry?.questions.first?.question, "How long is the lockout?")
        XCTAssertEqual(entry?.isOpen, true)
        XCTAssertNil(chat(sample).items[0].questionEntry)
    }

    func testEmptyAndMissingFieldsDecode() {
        let c = chat("{}")
        XCTAssertTrue(c.isEmpty)
        XCTAssertEqual(c.unread, 0)
        XCTAssertEqual(c.rows().count, 0)
    }

    func testTimesShowOnlyAfterAGapAndRunsGroupBySide() {
        let rows = chat(sample).rows()
        // 10:00 first, 10:01 and 10:02 follow closely, 10:20 is 18 minutes later, 10:30 is 10 minutes later.
        XCTAssertNotNil(rows[0].time)
        XCTAssertNil(rows[1].time)
        XCTAssertNil(rows[2].time)
        XCTAssertNotNil(rows[3].time)
        XCTAssertNil(rows[4].time)
        // The two planner replies are one run.
        XCTAssertTrue(rows[1].first)
        XCTAssertFalse(rows[1].last)
        XCTAssertFalse(rows[2].first)
        XCTAssertTrue(rows[2].last)
        // Their owner message ends its own run.
        XCTAssertTrue(rows[0].first)
        XCTAssertTrue(rows[0].last)
    }

    func testPlannerLabelUsesTheFriendlyModel() {
        XCTAssertEqual(PlannerChat.plannerLabel(model: "opusplan"), "Planner · Opus Plan")
        XCTAssertEqual(PlannerChat.plannerLabel(model: ""), "Planner")
    }

    func testPlannerReplyReadsInTheFeed() {
        let e = WorkEntry(["id": 3, "kind": "planner_reply", "from_role": "manager", "title": "", "body": "I added the lockout.", "data": [:] as JSON] as JSON)!
        let row = ActivityText.row(e)
        XCTAssertEqual(row.headline, "The planner replied: I added the lockout.")
        XCTAssertEqual(WorkFeedFilter.of("planner_reply"), .messages)
    }

    // MARK: Plain action wording

    func testActionsReadInPlainWords() {
        func words(_ tool: String, _ input: String) -> String { LiveAction.words(tool: tool, input: input) }
        XCTAssertEqual(words("Read", #"{"file_path":"/Users/me/code/app/internal/store/work.go"}"#), "Reading internal/store/work.go")
        XCTAssertEqual(words("Read", #"{"file_path":"main.go"}"#), "Reading main.go")
        XCTAssertEqual(words("Bash", #"{"command":"go test ./internal/work\nexit 0","description":"Run tests"}"#), "Running go test ./internal/work")
        XCTAssertEqual(words("Grep", #"{"pattern":"func Plan"}"#), "Searching for func Plan")
        XCTAssertEqual(words("Edit", #"{"file_path":"/a/b/c/d.swift"}"#), "Editing b/c/d.swift")
        XCTAssertEqual(words("Agent", "{}"), "Asking a helper")
        XCTAssertEqual(words("Read", "not json"), "Reading a file")
        XCTAssertEqual(words("mcp__aimessage-work__update_plan", "{}"), "Updating the plan")
        XCTAssertEqual(words("mcp__x__do_the_thing", "{}"), "Using do the thing")
    }

    func testNoActionWordingUsesInternalNames() {
        let tools = ["Read", "Edit", "Write", "Bash", "Grep", "Glob", "LS", "Agent", "Task", "WebFetch", "WebSearch", "TodoWrite",
                     "get_work_state", "get_plan", "submit_plan", "submit_plan_graph", "update_plan", "answer_worker", "instruct_worker",
                     "accept_piece", "ask_owner", "reply_owner", "post_checkpoint", "complete_work", "refresh_workspace", "consult_manager",
                     "report_done", "report_progress", "submit_review"]
        for t in tools {
            let text = LiveAction.words(tool: t, input: "{}").lowercased()
            for banned in ["manager", "worker", "session", "consult", "ledger"] {
                XCTAssertFalse(text.contains(banned), "\(t): \"\(text)\" says \(banned)")
            }
        }
    }

    // MARK: Live snapshot

    private func messages(_ json: String) -> [ChatMessage] {
        (try! JSONSerialization.jsonObject(with: Data(json.utf8)) as! [JSON]).compactMap(ChatMessage.init)
    }

    func testSnapshotTakesTheLatestThinkingAndTheRunningCall() {
        let m = messages(#"""
        [{"id":"a","role":"assistant","parts":[
           {"type":"thinking","text":"old thoughts"},
           {"type":"tool","tool":"Read","tool_id":"t1","input":"{\"file_path\":\"a/b.go\"}","done":true}]},
         {"id":"b","role":"assistant","streaming":true,"parts":[
           {"type":"thinking","text":"I should check the store next."},
           {"type":"tool","tool":"Bash","tool_id":"t2","input":"{\"command\":\"go test ./...\"}","done":false}]}]
        """#)
        let s = LiveSnapshot(messages: m, working: true)
        XCTAssertEqual(s.thinking, "I should check the store next.")
        XCTAssertEqual(s.doing, "Running go test ./...")
        XCTAssertEqual(s.last, "Reading a/b.go")
        XCTAssertTrue(s.working)
    }

    func testSnapshotWhenIdleKeepsOnlyTheLastAction() {
        let m = messages(#"""
        [{"id":"a","role":"assistant","parts":[
           {"type":"text","text":"All done."},
           {"type":"tool","tool":"Grep","tool_id":"t1","input":"{\"pattern\":\"x\"}","done":false}]}]
        """#)
        let s = LiveSnapshot(messages: m, working: false)
        XCTAssertEqual(s.doing, "", "a call cannot be running while the agent is idle")
        XCTAssertFalse(s.working)
        XCTAssertEqual(LiveSnapshot(messages: [], working: false), .empty)
    }

    func testLongThinkingIsCutToTheEnd() {
        let long = String(repeating: "word ", count: 400)
        let m = messages(#"[{"id":"a","role":"assistant","parts":[{"type":"thinking","text":"\#(long)end"}]}]"#)
        let s = LiveSnapshot(messages: m, working: true, tail: 100)
        XCTAssertLessThanOrEqual(s.thinking.count, 101)
        XCTAssertTrue(s.thinking.hasSuffix("end"))
    }

    // MARK: Chips

    func testChipsListThePlannerThenBuildersAndReviewersWithTheirPiece() throws {
        let board = PieceBoard(detail: ["graph": ["pieces": [
            ["id": "login", "title": "Login endpoint", "status": "building", "session": "w1"],
            ["id": "ui", "title": "Login screen", "status": "reviewing", "reviewer_session": "r1"],
        ] as [JSON]] as JSON] as JSON)
        let sessions = [
            WorkDetail.SessionRow(json: ["id": "m1", "role": "manager"]),
            WorkDetail.SessionRow(json: ["id": "w1", "role": "worker"]),
            WorkDetail.SessionRow(json: ["id": "w2", "role": "worker", "exited": true]),
            WorkDetail.SessionRow(json: ["id": "r1", "role": "reviewer"]),
            WorkDetail.SessionRow(json: ["id": "q1", "role": "quick"]),
        ]
        let chips = LiveAgent.chips(sessions: sessions, board: board, plannerSession: "")
        XCTAssertEqual(chips.map(\.id), ["m1", "w1", "r1"])
        XCTAssertEqual(chips.map(\.label), ["Planner", "Builder: Login endpoint", "Reviewer: Login screen"])
        XCTAssertEqual(LiveAgent.chips(sessions: [], board: nil, plannerSession: "m9").map(\.id), ["m9"])
        XCTAssertTrue(LiveAgent.chips(sessions: [], board: nil, plannerSession: "").isEmpty)
    }
}
