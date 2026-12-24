import XCTest
@testable import AgentKit

@MainActor
final class MarkdownCacheTests: XCTestCase {
    private let samples = [
        "# Plan\n\nOne paragraph with **bold**.\n\n- a\n- b\n\n> quoted\n\n---\n\n| A | B |\n|---|---|\n| 1 | 2 |",
        "1. first\n2. second\n   - nested",
        "",
        "plain line",
    ]

    func testReturnsTheSameBlocksAsADirectParse() {
        let cache = MarkdownCache(limit: 16, make: MarkdownBlock.parse)
        for text in samples {
            XCTAssertEqual(cache[text], MarkdownBlock.parse(text), text)
            XCTAssertEqual(cache[text], MarkdownBlock.parse(text), "a hit gives the same blocks: \(text)")
        }
    }

    func testParsesATextOnceWhileItIsHeld() {
        var parses = 0
        let cache = MarkdownCache(limit: 4) { text -> [MarkdownBlock] in parses += 1; return MarkdownBlock.parse(text) }
        _ = cache["# a"]
        _ = cache["# a"]
        _ = cache["# a"]
        XCTAssertEqual(parses, 1)
    }

    func testEvictsBeyondItsLimit() {
        var made: [String] = []
        let cache = MarkdownCache(limit: 4) { text -> String in made.append(text); return text.uppercased() }
        for text in ["a", "b", "c", "d", "e", "f"] { _ = cache[text] }
        XCTAssertLessThanOrEqual(cache.count, 4, "never holds more than its limit")
        made = []
        _ = cache["a"]
        XCTAssertEqual(made, ["a"], "the oldest text was dropped and is made again")
        made = []
        _ = cache["f"]
        XCTAssertEqual(made, [], "the newest text is still held")
    }

    func testKeepsATextInUseWhileOthersComeAndGo() {
        var made: [String] = []
        let cache = MarkdownCache(limit: 4) { text -> String in made.append(text); return text }
        for text in ["plan", "x1", "plan", "x2", "plan", "x3", "plan", "x4", "plan", "x5"] { _ = cache[text] }
        XCTAssertEqual(made.filter { $0 == "plan" }.count, 1, "a text read between others stays held")
        XCTAssertLessThanOrEqual(cache.count, 4)
    }

    func testRemoveAllEmptiesIt() {
        var parses = 0
        let cache = MarkdownCache(limit: 8) { text -> [MarkdownBlock] in parses += 1; return MarkdownBlock.parse(text) }
        _ = cache["a"]
        _ = cache["b"]
        cache.removeAll()
        XCTAssertEqual(cache.count, 0)
        _ = cache["a"]
        XCTAssertEqual(parses, 3, "after a reset the text is parsed again")
    }

    func testALimitBelowTwoStillHoldsOneText() {
        let cache = MarkdownCache(limit: 0) { $0 }
        XCTAssertEqual(cache["a"], "a")
        XCTAssertEqual(cache.limit, 2)
        XCTAssertLessThanOrEqual(cache.count, 2)
    }
}
