import XCTest
@testable import AgentKit

final class RailHoverTests: XCTestCase {
    func testOpensOnlyAfterTheOpenDelay() {
        var h = RailHover()
        h.pointer(inside: true, at: 0)
        XCTAssertFalse(h.expanded)
        XCTAssertEqual(h.deadline ?? -1, RailHover.openDelay, accuracy: 1e-9)
        h.tick(at: 0.05)
        XCTAssertFalse(h.expanded)
        h.tick(at: RailHover.openDelay)
        XCTAssertTrue(h.expanded)
        XCTAssertNil(h.deadline)
    }

    func testPassingAcrossDoesNotOpen() {
        var h = RailHover()
        h.pointer(inside: true, at: 0)
        h.pointer(inside: false, at: 0.05)
        h.tick(at: 1)
        XCTAssertFalse(h.expanded)
        XCTAssertNil(h.deadline)
    }

    func testClosesAfterGraceAndReentryCancelsIt() {
        var h = RailHover()
        h.pointer(inside: true, at: 0)
        h.tick(at: 0.2)
        h.pointer(inside: false, at: 1)
        XCTAssertTrue(h.expanded)
        XCTAssertEqual(h.deadline ?? -1, 1 + RailHover.closeDelay, accuracy: 1e-9)
        h.pointer(inside: true, at: 1.1)
        h.tick(at: 2)
        XCTAssertTrue(h.expanded)
        h.pointer(inside: false, at: 3)
        h.tick(at: 3 + RailHover.closeDelay)
        XCTAssertFalse(h.expanded)
    }

    func testMenuAndFocusHoldItOpen() {
        var h = RailHover()
        h.pointer(inside: true, at: 0)
        h.tick(at: 0.2)
        h.hold(true, at: 0.3)
        h.focus(true, at: 0.3)
        h.pointer(inside: false, at: 0.4)
        h.tick(at: 5)
        XCTAssertTrue(h.expanded)
        h.hold(false, at: 5)
        h.tick(at: 9)
        XCTAssertTrue(h.expanded)
        h.focus(false, at: 10)
        h.tick(at: 10 + RailHover.closeDelay)
        XCTAssertFalse(h.expanded)
    }

    func testCollapseStaysClosedUntilThePointerLeaves() {
        var h = RailHover()
        h.pointer(inside: true, at: 0)
        h.tick(at: 0.2)
        h.collapse(at: 1)
        XCTAssertFalse(h.expanded)
        XCTAssertNil(h.deadline)
        h.tick(at: 5)
        XCTAssertFalse(h.expanded)
        h.pointer(inside: false, at: 6)
        h.pointer(inside: true, at: 7)
        h.tick(at: 7 + RailHover.openDelay)
        XCTAssertTrue(h.expanded)
    }

    func testUnbalancedHoldNeverGoesNegative() {
        var h = RailHover()
        h.hold(false, at: 0)
        XCTAssertEqual(h.holds, 0)
    }
}
