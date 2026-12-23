import AgentKit
import XCTest
@testable import GuildMobileKit

final class RepoMirrorTests: XCTestCase {
    func testTheNewestWriteOfARecordWinsWhateverOrderTheyArriveIn() {
        var mirror = RepoMirror(repo: Samples.shop)
        XCTAssertTrue(mirror.apply(Samples.work("w1", seq: 5, title: "New").record))
        XCTAssertFalse(mirror.apply(Samples.work("w1", seq: 2, title: "Old").record), "an older write")
        XCTAssertFalse(mirror.apply(Samples.work("w1", seq: 5, title: "Same").record), "the same write again")
        XCTAssertEqual(mirror.work("w1")?.body.title, "New")
        XCTAssertEqual(mirror.seq, 5)

        XCTAssertTrue(mirror.apply(Samples.record("work", "w1", seq: 6, body: nil).record))
        XCTAssertNil(mirror.work("w1"))
        XCTAssertTrue(mirror.works.isEmpty)
        XCTAssertFalse(mirror.apply(Samples.work("w1", seq: 4).record), "a deleted record stays deleted")
        XCTAssertNil(mirror.work("w1"))
    }

    func testRecordsOfTheSameIdButAnotherKindAreApart() {
        var mirror = RepoMirror(repo: Samples.shop)
        mirror.apply(Samples.work("x", seq: 1).record)
        mirror.apply(Samples.session("x", seq: 2).record)
        XCTAssertNotNil(mirror.work("x"))
        XCTAssertNotNil(mirror.session("x"))
        XCTAssertNil(mirror.work("y"))
        XCTAssertNil(mirror.session("y"))
    }

    func testTodosListTheLiveOnesAndADeletedOneDropsOut() {
        var mirror = RepoMirror(repo: Samples.shop)
        mirror.apply(Samples.todo("t1", seq: 1, title: "Buy milk").record)
        mirror.apply(Samples.todo("t2", seq: 2, title: "Call Bob").record)
        mirror.apply(Samples.work("t1", seq: 3).record)
        XCTAssertEqual(mirror.todos.map(\.body.title).sorted(), ["Buy milk", "Call Bob"], "only todo records")
        XCTAssertEqual(mirror.todo("t1")?.body.title, "Buy milk")
        XCTAssertNil(mirror.todo("t3"), "a missing one")

        mirror.apply(Samples.record("todo", "t1", seq: 4, body: nil).record)
        XCTAssertEqual(mirror.todos.map(\.body.id), ["t2"])
        XCTAssertNil(mirror.todo("t1"), "a deleted one")
        XCTAssertNotNil(mirror.work("t1"), "the work of the same id stays")
    }

    func testMemoriesListTheLiveOnesAndADeletedOneDropsOut() {
        var mirror = RepoMirror(repo: Samples.shop)
        mirror.apply(Samples.memory("k1", seq: 1, name: "Use SQLite").record)
        mirror.apply(Samples.memory("k2", seq: 2, name: "Squash merges").record)
        mirror.apply(Samples.todo("k1", seq: 3).record)
        XCTAssertEqual(mirror.memories.map(\.body.name).sorted(), ["Squash merges", "Use SQLite"], "only memory records")

        mirror.apply(Samples.record("memory", "k1", seq: 4, body: nil).record)
        XCTAssertEqual(mirror.memories.map(\.body.key), ["k2"], "a deleted one is left out")
        XCTAssertNotNil(mirror.todo("k1"), "the to-do of the same id stays")
    }

    func testChatMessagesAreFiledBySessionInOrder() {
        var mirror = RepoMirror(repo: Samples.shop)
        mirror.apply(Samples.chat("s1", 10, seq: 1, parts: [["type": "text", "text": "ten"]]).record)
        mirror.apply(Samples.chat("s1", 2, seq: 2, parts: [["type": "text", "text": "two"]]).record)
        mirror.apply(Samples.chat("s2", 0, seq: 3, parts: []).record)
        XCTAssertEqual(mirror.messages("s1").map(\.index), [2, 10], "by index, not as text")
        XCTAssertEqual(mirror.messages("s2").count, 1)
        XCTAssertEqual(mirror.messages("none"), [])

        mirror.apply(Samples.record("chat", "s1/2", seq: 4, body: nil).record)
        XCTAssertEqual(mirror.messages("s1").map(\.index), [10])
        mirror.apply(Samples.record("chat", "no-index", seq: 5, body: nil).record)
        XCTAssertEqual(mirror.seq, 5, "a chat id without an index is held but filed nowhere")
    }

    func testEachSessionKeepsItsNewestMessagesAndOlderOnesStayGone() {
        var mirror = RepoMirror(repo: Samples.shop)
        for index in 0..<250 {
            mirror.apply(Samples.chat("s1", index, seq: Int64(index + 1), parts: [["type": "text", "text": "m\(index)"]]).record)
        }
        mirror.apply(Samples.chat("s2", 0, seq: 251, parts: []).record)
        let limit = RepoMirror.chatLimitPerSession
        XCTAssertEqual(limit, 200)
        XCTAssertEqual(mirror.messages("s1").map(\.index), Array((250 - limit)..<250))
        XCTAssertEqual(mirror.messages("s2").count, 1, "each session has its own window")

        XCTAssertFalse(mirror.apply(Samples.chat("s1", 10, seq: 300, parts: [["type": "text", "text": "late"]]).record),
                       "a message that fell out of the window")
        XCTAssertFalse(mirror.messages("s1").contains { $0.index == 10 })
        XCTAssertEqual(mirror.messages("s1").count, limit)
        XCTAssertEqual(mirror.seq, 300, "its seq still moves the cursor on")

        XCTAssertTrue(mirror.apply(Samples.chat("s1", 250, seq: 301, parts: []).record))
        XCTAssertEqual(mirror.messages("s1").first?.index, 51, "a newer message pushes the oldest out")
        XCTAssertEqual(mirror.messages("s1").count, limit)
        XCTAssertTrue(mirror.apply(Samples.record("chat", "s1/100", seq: 302, body: nil).record), "a delete in the window")
        XCTAssertFalse(mirror.messages("s1").contains { $0.index == 100 })
    }

    func testABodyTheAppCannotReadIsLeftOut() {
        var mirror = RepoMirror(repo: Samples.shop)
        mirror.apply(Samples.record("work", "w1", seq: 1, body: ["id": "w1", "title": 7]).record)
        XCTAssertNil(mirror.work("w1"))
        XCTAssertTrue(mirror.works.isEmpty)
    }
}
