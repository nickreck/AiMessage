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

    func testABodyTheAppCannotReadIsLeftOut() {
        var mirror = RepoMirror(repo: Samples.shop)
        mirror.apply(Samples.record("work", "w1", seq: 1, body: ["id": "w1", "title": 7]).record)
        XCTAssertNil(mirror.work("w1"))
        XCTAssertTrue(mirror.works.isEmpty)
    }
}
