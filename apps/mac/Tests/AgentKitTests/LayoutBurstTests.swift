import XCTest
@testable import AgentKit

final class LayoutBurstTests: XCTestCase {
    func testReportsOnceWhenAKeyReachesTheThresholdInOneWindow() {
        var b = LayoutBurst<String>(window: 1, threshold: 5, cooldown: 60)
        var reports: [Int] = []
        for i in 0..<20 {
            if let n = b.note("loop", at: 10 + Double(i) * 0.01) { reports.append(n) }
        }
        XCTAssertEqual(reports, [5])
        XCTAssertEqual(b.count("loop"), 20)
    }

    func testSteadyAnimationBelowTheThresholdIsNotReported() {
        // 120 marks a second, like a ProMotion animation, for ten seconds.
        var b = LayoutBurst<String>(window: 1, threshold: 250, cooldown: 60)
        for i in 0..<1200 {
            XCTAssertNil(b.note("spinner", at: Double(i) / 120))
        }
    }

    func testCountsStartOverEachWindow() {
        var b = LayoutBurst<String>(window: 1, threshold: 3, cooldown: 60)
        XCTAssertNil(b.note("a", at: 0))
        XCTAssertNil(b.note("a", at: 0.5))
        XCTAssertNil(b.note("a", at: 1.2))
        XCTAssertEqual(b.count("a"), 1)
    }

    func testKeysAreCountedSeparately() {
        var b = LayoutBurst<String>(window: 1, threshold: 3, cooldown: 60)
        XCTAssertNil(b.note("a", at: 0))
        XCTAssertNil(b.note("b", at: 0))
        XCTAssertNil(b.note("a", at: 0.1))
        XCTAssertNil(b.note("b", at: 0.1))
        XCTAssertEqual(b.note("a", at: 0.2), 3)
        XCTAssertEqual(b.note("b", at: 0.2), 3)
    }

    func testCooldownHoldsBackRepeatsThenAllowsThem() {
        var b = LayoutBurst<String>(window: 1, threshold: 2, cooldown: 10)
        XCTAssertNil(b.note("a", at: 0))
        XCTAssertEqual(b.note("a", at: 0.1), 2)
        XCTAssertNil(b.note("a", at: 5))
        XCTAssertNil(b.note("a", at: 5.1), "still inside the cooldown")
        XCTAssertNil(b.note("a", at: 11))
        XCTAssertEqual(b.note("a", at: 11.1), 2)
    }
}
