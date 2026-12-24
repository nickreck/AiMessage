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
        XCTAssertEqual(c.items[5].from, "planner", "an unknown sender is the master")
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

    func testPlannerReplyReadsInTheFeed() {
        let e = WorkEntry(["id": 3, "kind": "planner_reply", "from_role": "manager", "title": "", "body": "I added the lockout.", "data": [:] as JSON] as JSON)!
        let row = ActivityText.row(e)
        XCTAssertEqual(row.headline, "The master replied: I added the lockout.")
        XCTAssertEqual(WorkFeedFilter.of("planner_reply"), .messages)
    }
}
