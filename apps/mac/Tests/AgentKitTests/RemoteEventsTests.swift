import XCTest
@testable import AgentKit

final class RemoteEventsTests: XCTestCase {
    private func strings(_ events: [Data]) -> [String] { events.map { String(decoding: $0, as: UTF8.self) } }

    func testYieldsOneEventPerDataEvent() {
        var parser = RemoteEventParser()
        let events = parser.feed(Data("data: {\"type\":\"hello\"}\n\ndata: {\"type\":\"work\"}\n\n".utf8))
        XCTAssertEqual(strings(events), [#"{"type":"hello"}"#, #"{"type":"work"}"#])
    }

    func testAnEventSplitAtEveryByteComesOutWhole() {
        let stream = Data("data: {\"type\":\"chat\",\"text\":\"héllo\"}\n\n".utf8)
        var parser = RemoteEventParser()
        var events: [Data] = []
        for byte in stream { events += parser.feed(Data([byte])) }
        XCTAssertEqual(strings(events), [#"{"type":"chat","text":"héllo"}"#])
    }

    func testAnEventIsHeldUntilItsBlankLine() {
        var parser = RemoteEventParser()
        XCTAssertEqual(parser.feed(Data("data: {\"a\":1}\n".utf8)), [])
        XCTAssertEqual(strings(parser.feed(Data("\nda".utf8))), [#"{"a":1}"#])
        XCTAssertEqual(strings(parser.feed(Data("ta: {\"b\":2}\n\n".utf8))), [#"{"b":2}"#])
    }

    func testIgnoresCommentsAndOtherFields() {
        var parser = RemoteEventParser()
        let text = ": ping\n\nevent: work\nid: 7\nretry: 100\ndata: {\"x\":1}\n\n:\n\n"
        XCTAssertEqual(strings(parser.feed(Data(text.utf8))), [#"{"x":1}"#])
    }

    func testJoinsDataLinesAndAcceptsCRLFAndNoSpace() {
        var parser = RemoteEventParser()
        let text = "data:first\r\ndata: second\r\n\r\n"
        XCTAssertEqual(strings(parser.feed(Data(text.utf8))), ["first\nsecond"])
    }

    func testAnEventWithEmptyDataYieldsNothing() {
        var parser = RemoteEventParser()
        let text = "data:\n\ndata\n\ndata: \r\n\r\ndata: {\"x\":1}\n\n"
        XCTAssertEqual(strings(parser.feed(Data(text.utf8))), [#"{"x":1}"#])
    }

    func testDataNamedFieldsThatOnlyStartWithDataAreDropped() {
        var parser = RemoteEventParser()
        XCTAssertEqual(parser.feed(Data("database: x\n\n".utf8)), [])
    }

    func testBackoffDoublesToThirtySecondsAndStartsOverAfterReset() {
        var backoff = RemoteBackoff()
        let waits = (0..<8).map { _ in backoff.next() }
        XCTAssertEqual(waits, [1, 2, 4, 8, 16, 30, 30, 30].map { Duration.seconds($0) })
        backoff.reset()
        XCTAssertEqual(backoff.next(), .seconds(1))
    }
}
