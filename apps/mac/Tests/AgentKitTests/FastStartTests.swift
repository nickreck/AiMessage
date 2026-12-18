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
}
