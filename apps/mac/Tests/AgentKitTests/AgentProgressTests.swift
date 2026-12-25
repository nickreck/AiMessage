import Foundation
import XCTest
@testable import AgentKit

final class AgentProgressTests: XCTestCase {
    private func progress(_ done: Int, _ total: Int, _ current: String = "") -> AgentProgress? {
        AgentProgress(["done": done, "total": total, "current": current] as JSON)
    }

    func testMissingOrEmptyListIsNil() {
        XCTAssertNil(AgentProgress([:]))
        XCTAssertNil(progress(0, 0))
        XCTAssertNil(progress(2, -1))
    }

    func testDoneIsClampedToTotal() {
        XCTAssertEqual(progress(9, 4)?.done, 4)
        XCTAssertEqual(progress(-3, 4)?.done, 0)
    }

    func testFraction() {
        XCTAssertEqual(progress(2, 5)?.fraction ?? -1, 0.4, accuracy: 0.0001)
        XCTAssertEqual(progress(0, 5)?.fraction, 0)
    }

    func testWordsWithAndWithoutCurrent() {
        XCTAssertEqual(progress(3, 7, "Writing tests")?.words, "3 of 7 steps done · Writing tests")
        XCTAssertEqual(progress(3, 7)?.words, "3 of 7 steps done")
    }

    func testWordsWhenAllDone() {
        XCTAssertEqual(progress(7, 7, "ignored")?.words, "All 7 steps done")
        XCTAssertEqual(progress(9, 7)?.words, "All 7 steps done")
    }

    func testSingularStep() {
        XCTAssertEqual(progress(0, 1, "Fixing it")?.words, "0 of 1 step done · Fixing it")
        XCTAssertEqual(progress(1, 1)?.words, "All 1 step done")
    }
}
