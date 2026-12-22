import XCTest
@testable import AgentKit

final class EventStreamTests: XCTestCase {
    private func data(_ events: [ServerSentEvent]) -> [String] { events.map { String(decoding: $0.data, as: UTF8.self) } }

    private func event(_ name: String, _ id: String, _ data: String) -> ServerSentEvent {
        ServerSentEvent(name: name, lastEventID: id, data: Data(data.utf8))
    }

    func testYieldsOneEventPerDataEvent() {
        var parser = ServerSentEventParser()
        let events = parser.feed(Data("data: {\"type\":\"hello\"}\n\ndata: {\"type\":\"work\"}\n\n".utf8))
        XCTAssertEqual(events, [event("message", "", #"{"type":"hello"}"#), event("message", "", #"{"type":"work"}"#)])
    }

    func testReadsTheEventNameAndID() {
        var parser = ServerSentEventParser()
        let text = "event: record\nid: 7\ndata: {\"seq\":7}\n\nevent: command\ndata: {\"id\":\"c1\"}\n\n"
        XCTAssertEqual(parser.feed(Data(text.utf8)), [event("record", "7", #"{"seq":7}"#), event("command", "7", #"{"id":"c1"}"#)],
                       "the name is per event; the last id carries over")
    }

    func testALaterIDReplacesTheLastOneAndAnIDWithNULIsIgnored() {
        var parser = ServerSentEventParser()
        let text = "id: 3\ndata: a\n\nid: 4\ndata: b\n\nid: 5\u{0}\ndata: c\n\nid\ndata: d\n\n"
        XCTAssertEqual(parser.feed(Data(text.utf8)).map(\.lastEventID), ["3", "4", "4", ""],
                       "a bare id line empties it")
    }

    func testAnEventSplitAtEveryByteComesOutWhole() {
        let stream = Data("event: record\nid: 12\ndata: {\"type\":\"chat\",\"text\":\"héllo\"}\n\n".utf8)
        var parser = ServerSentEventParser()
        var events: [ServerSentEvent] = []
        for byte in stream { events += parser.feed(Data([byte])) }
        XCTAssertEqual(events, [event("record", "12", #"{"type":"chat","text":"héllo"}"#)])
    }

    func testAnEventIsHeldUntilItsBlankLine() {
        var parser = ServerSentEventParser()
        XCTAssertEqual(parser.feed(Data("data: {\"a\":1}\n".utf8)), [])
        XCTAssertEqual(data(parser.feed(Data("\nda".utf8))), [#"{"a":1}"#])
        XCTAssertEqual(data(parser.feed(Data("ta: {\"b\":2}\n\n".utf8))), [#"{"b":2}"#])
    }

    func testIgnoresCommentsAndOtherFields() {
        var parser = ServerSentEventParser()
        let text = ": ping\n\nretry: 100\ndata: {\"x\":1}\n\n:\n\n"
        XCTAssertEqual(data(parser.feed(Data(text.utf8))), [#"{"x":1}"#])
    }

    func testJoinsDataLinesAndAcceptsCRLFAndNoSpace() {
        var parser = ServerSentEventParser()
        let text = "event:record\r\ndata:first\r\ndata: second\r\n\r\n"
        XCTAssertEqual(parser.feed(Data(text.utf8)), [event("record", "", "first\nsecond")])
    }

    func testAnEventWithEmptyDataYieldsNothingAndDropsItsName() {
        var parser = ServerSentEventParser()
        let text = "event: record\ndata:\n\ndata\n\ndata: \r\n\r\ndata: {\"x\":1}\n\n"
        XCTAssertEqual(parser.feed(Data(text.utf8)), [event("message", "", #"{"x":1}"#)])
    }

    func testFieldsThatOnlyStartWithAKnownNameAreDropped() {
        var parser = ServerSentEventParser()
        XCTAssertEqual(parser.feed(Data("database: x\neventually: y\nidle: 1\n\n".utf8)), [])
    }

    func testBackoffDoublesToThirtySecondsAndStartsOverAfterReset() {
        var backoff = RemoteBackoff()
        let waits = (0..<8).map { _ in backoff.next() }
        XCTAssertEqual(waits, [1, 2, 4, 8, 16, 30, 30, 30].map { Duration.seconds($0) })
        backoff.reset()
        XCTAssertEqual(backoff.next(), .seconds(1))
    }
}
