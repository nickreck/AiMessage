import Foundation
import XCTest
@testable import AgentKit

final class FastStartTests: XCTestCase {
    func testProjectPrefersRememberedThenFallbackThenFirst() {
        let names = ["a", "b", "c"]
        XCTAssertEqual(FastStart.project(remembered: "b", fallback: "c", names: names), "b")
        XCTAssertEqual(FastStart.project(remembered: "gone", fallback: "c", names: names), "c")
        XCTAssertEqual(FastStart.project(remembered: nil, fallback: "", names: names), "a")
        XCTAssertEqual(FastStart.project(remembered: "b", fallback: nil, names: []), "")
    }

    func testTitleIsFirstLineShortened() {
        XCTAssertEqual(FastStart.title("Fix the typo\nmore detail"), "Fix the typo")
        XCTAssertEqual(FastStart.title("   "), "")
        XCTAssertTrue(FastStart.title(String(repeating: "x", count: 100)).hasSuffix("..."))
    }

    func testModelFallsBackWhenRememberedOneIsGone() {
        XCTAssertEqual(FastStart.model(remembered: "opus", fallback: "haiku", ids: ["haiku", "opus"]), "opus")
        XCTAssertEqual(FastStart.model(remembered: "gone", fallback: "haiku", ids: ["haiku", "opus"]), "haiku")
        XCTAssertEqual(FastStart.model(remembered: nil, fallback: "haiku", ids: ["haiku"]), "haiku")
    }
}
