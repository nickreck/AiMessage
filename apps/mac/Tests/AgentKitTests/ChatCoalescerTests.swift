import Foundation
import XCTest
@testable import AgentKit

final class ChatCoalescerTests: XCTestCase {
    private let start = Date(timeIntervalSinceReferenceDate: 1000)

    private func at(_ ms: Double) -> Date { start.addingTimeInterval(ms / 1000) }

    private func message(_ seq: Int, _ id: String, _ text: String, epoch: String = "e1") -> JSON {
        ["seq": seq, "epoch": epoch, "type": "message",
         "message": ["id": id, "role": "assistant", "parts": [["type": "text", "text": text]]] as JSON]
    }

    private func loaded(seq: Int = 0) -> ChatState {
        var s = ChatState()
        s.load(["seq": seq, "epoch": "e1", "status": "working", "messages": [JSON]()])
        return s
    }

    private func apply(_ changes: [JSON], to s: inout ChatState) -> [ChatState.Applied] {
        changes.map { s.apply($0) }
    }

    private func texts(_ s: ChatState) -> [String] {
        s.messages.map { $0.parts.map(\.text).joined() }
    }

    func testABurstForOneMessageDrawsOnlyItsFirstAndNewestCopies() {
        var c = ChatCoalescer()
        XCTAssertTrue(c.take(message(1, "a", "H"), at: at(0)).isEmpty)
        XCTAssertTrue(c.take(message(2, "a", "He"), at: at(10)).isEmpty)
        XCTAssertTrue(c.take(message(3, "a", "Hello"), at: at(20)).isEmpty)
        XCTAssertEqual(c.due, at(50))

        let out = c.tick(at: at(50))
        XCTAssertEqual(out.map { $0.str("type") }, ["message", ChatCoalescer.superseded, "message"], "the copy in between is not drawn")
        var s = loaded()
        XCTAssertEqual(apply(out, to: &s), [.applied, .applied, .applied])
        XCTAssertEqual(texts(s), ["Hello"])
        XCTAssertEqual(s.seq, 3, "superseded copies still count in the numbering")
        XCTAssertNil(c.due)
    }

    func testTheNewestCopySurvivesAThreadLoadedMidBurst() {
        var c = ChatCoalescer()
        _ = c.take(message(1, "a", "H"), at: at(0))
        _ = c.take(message(2, "a", "He"), at: at(10))
        _ = c.take(message(3, "a", "Hello"), at: at(20))
        var s = ChatState()
        s.load(["seq": 2, "epoch": "e1", "status": "working",
                "messages": [message(2, "a", "He")["message"] as! JSON]])
        for change in c.flush() { s.apply(change) }
        XCTAssertEqual(texts(s), ["Hello"])
        XCTAssertEqual(s.seq, 3)
    }

    func testAStreamThatKeepsGoingIsAppliedAboutEveryInterval() {
        var c = ChatCoalescer()
        XCTAssertTrue(c.take(message(1, "a", "1"), at: at(0)).isEmpty)
        XCTAssertTrue(c.take(message(2, "a", "12"), at: at(30)).isEmpty)
        let out = c.take(message(3, "a", "123"), at: at(60))
        var s = loaded()
        XCTAssertEqual(apply(out, to: &s), [.applied, .applied, .applied])
        XCTAssertEqual(texts(s), ["123"])
        XCTAssertTrue(c.take(message(4, "a", "1234"), at: at(70)).isEmpty, "a new interval starts after a flush")
        XCTAssertEqual(c.due, at(120))
    }

    func testTwoMessagesKeepTheOrderTheyFirstArrivedIn() {
        var c = ChatCoalescer()
        _ = c.take(message(1, "a", "A1"), at: at(0))
        _ = c.take(message(2, "b", "B1"), at: at(5))
        _ = c.take(message(3, "a", "A2"), at: at(10))
        _ = c.take(message(4, "b", "B2"), at: at(15))
        var s = loaded()
        XCTAssertEqual(apply(c.flush(), to: &s), [.applied, .applied, .applied, .applied])
        XCTAssertEqual(s.messages.map(\.id), ["a", "b"])
        XCTAssertEqual(texts(s), ["A2", "B2"])
        XCTAssertEqual(s.seq, 4)
    }

    func testAnyOtherChangeFlushesWhatIsHeldFirst() {
        var c = ChatCoalescer()
        _ = c.take(message(1, "a", "Hi"), at: at(0))
        let status: JSON = ["seq": 2, "epoch": "e1", "type": "status", "status": "idle"]
        let out = c.take(status, at: at(1))
        XCTAssertEqual(out.map { $0.str("type") }, ["message", "status"])
        XCTAssertNil(c.due, "nothing is left held")
        var s = loaded()
        XCTAssertEqual(apply(out, to: &s), [.applied, .applied])
        XCTAssertEqual(texts(s), ["Hi"])
        XCTAssertFalse(s.working)
    }

    func testAQuietStreamFlushesOnceDueAndNotBefore() {
        var c = ChatCoalescer()
        _ = c.take(message(1, "a", "Hi"), at: at(0))
        XCTAssertTrue(c.tick(at: at(49)).isEmpty)
        XCTAssertEqual(c.tick(at: at(50)).count, 1)
        XCTAssertTrue(c.tick(at: at(500)).isEmpty, "nothing is applied twice")
        XCTAssertNil(c.due)
    }

    func testAMissedChangeInsideABurstIsStillAGap() {
        var c = ChatCoalescer()
        _ = c.take(message(1, "a", "H"), at: at(0))
        _ = c.take(message(4, "a", "Hello"), at: at(10))
        var s = loaded()
        XCTAssertEqual(apply(c.flush(), to: &s), [.applied, .gap])
    }

    func testAResetPassesThroughAsAGap() {
        var c = ChatCoalescer()
        _ = c.take(message(1, "a", "H"), at: at(0))
        let out = c.take(["type": "reset"], at: at(1))
        var s = loaded()
        XCTAssertEqual(apply(out, to: &s), [.applied, .gap])
    }

    func testCopiesFromAnotherEpochAreNotMerged() {
        var c = ChatCoalescer()
        _ = c.take(message(1, "a", "old"), at: at(0))
        _ = c.take(message(1, "a", "new", epoch: "e2"), at: at(10))
        let out = c.flush()
        XCTAssertEqual(out.map { $0.str("epoch") }, ["e1", "e2"])
        XCTAssertEqual(out.map { $0.obj("message").str("id") }, ["a", "a"])
        var s = loaded()
        XCTAssertEqual(apply(out, to: &s), [.applied, .gap])
        XCTAssertEqual(texts(s), ["old"])
    }
}
