import XCTest
@testable import AgentKit

final class RailHoverTests: XCTestCase {
    func testOpensAfterTheRestDelayOnly() {
        var h = RailHover()
        h.pointer(inside: true, at: 10)
        XCTAssertFalse(h.expanded)
        XCTAssertEqual(h.deadline ?? 0, 10.2, accuracy: 1e-9)
        h.tick(at: 10.1)
        XCTAssertFalse(h.expanded)
        h.tick(at: 10.2)
        XCTAssertTrue(h.expanded)
        XCTAssertNil(h.deadline)
    }

    func testPassingOverTheRailDoesNotOpenIt() {
        var h = RailHover()
        h.pointer(inside: true, at: 5)
        h.pointer(inside: false, at: 5.1)
        h.tick(at: 6)
        XCTAssertFalse(h.expanded)
        XCTAssertNil(h.deadline)
    }

    func testClosesAfterTheCloseDelay() {
        var h = RailHover()
        h.pointer(inside: true, at: 0)
        h.tick(at: 0.2)
        h.pointer(inside: false, at: 3)
        XCTAssertTrue(h.expanded)
        XCTAssertEqual(h.deadline ?? 0, 3.3, accuracy: 1e-9)
        h.tick(at: 3.29)
        XCTAssertTrue(h.expanded)
        h.tick(at: 3.3)
        XCTAssertFalse(h.expanded)
    }

    func testReenteringBeforeTheCloseDelayKeepsItOpen() {
        var h = RailHover()
        h.pointer(inside: true, at: 0)
        h.tick(at: 0.2)
        h.pointer(inside: false, at: 1)
        h.pointer(inside: true, at: 1.1)
        h.tick(at: 2)
        XCTAssertTrue(h.expanded)
        XCTAssertNil(h.deadline)
    }

    func testAMenuHoldsItOpenAndTheDelayStartsWhenItCloses() {
        var h = RailHover()
        h.pointer(inside: true, at: 0)
        h.tick(at: 0.2)
        h.hold(true, at: 1)
        h.pointer(inside: false, at: 1.1)
        h.tick(at: 20)
        XCTAssertTrue(h.expanded, "open while the menu shows")
        XCTAssertNil(h.deadline)
        h.hold(false, at: 20)
        XCTAssertTrue(h.expanded)
        XCTAssertEqual(h.deadline ?? 0, 20.3, accuracy: 1e-9)
        h.tick(at: 20.3)
        XCTAssertFalse(h.expanded)
    }

    func testTwoHoldsNeedBothReleased() {
        var h = RailHover()
        h.pointer(inside: true, at: 0)
        h.tick(at: 0.2)
        h.hold(true, at: 1)
        h.hold(true, at: 1)
        h.pointer(inside: false, at: 1)
        h.hold(false, at: 2)
        h.tick(at: 10)
        XCTAssertTrue(h.expanded)
        h.hold(false, at: 10)
        h.tick(at: 10.3)
        XCTAssertFalse(h.expanded)
        h.hold(false, at: 11)
        XCTAssertEqual(h.holds, 0, "an extra release never goes negative")
    }

    func testFocusOpensAtOnceAndHoldsWhileFocused() {
        var h = RailHover()
        h.focus(true, at: 0)
        XCTAssertTrue(h.expanded)
        h.tick(at: 30)
        XCTAssertTrue(h.expanded)
        h.focus(false, at: 30)
        h.tick(at: 30.3)
        XCTAssertFalse(h.expanded)
    }

    func testPointerOutsideAfterHoldReleasedDoesNotReopen() {
        var h = RailHover()
        h.hold(true, at: 0)
        h.hold(false, at: 1)
        h.tick(at: 5)
        XCTAssertFalse(h.expanded, "a menu alone never opens the panel")
    }

    func testMovingBetweenRegionsNeverLeaves() {
        var h = RailHover()
        h.pointer(inside: true, at: 0, region: "rail")
        h.tick(at: 0.2)
        XCTAssertTrue(h.expanded)
        // The panel's enter arrives before the rail's exit.
        h.pointer(inside: true, at: 1, region: "panel")
        h.pointer(inside: false, at: 1, region: "rail")
        XCTAssertTrue(h.pointerInside)
        XCTAssertNil(h.deadline)
        h.tick(at: 5)
        XCTAssertTrue(h.expanded)
    }

    func testExitBeforeEnterWithinTheCloseDelayKeepsItOpen() {
        var h = RailHover()
        h.pointer(inside: true, at: 0, region: "rail")
        h.tick(at: 0.2)
        h.pointer(inside: false, at: 1, region: "rail")
        h.pointer(inside: true, at: 1.01, region: "panel")
        h.tick(at: 2)
        XCTAssertTrue(h.expanded)
        XCTAssertNil(h.deadline)
    }

    func testLeavingTheUnionClosesAfterTheCloseDelay() {
        var h = RailHover()
        h.pointer(inside: true, at: 0, region: "rail")
        h.pointer(inside: true, at: 0.1, region: "panel")
        h.tick(at: 0.2)
        h.pointer(inside: false, at: 1, region: "rail")
        XCTAssertNil(h.deadline)
        h.pointer(inside: false, at: 2, region: "panel")
        XCTAssertEqual(h.deadline ?? 0, 2.3, accuracy: 1e-9)
        h.tick(at: 2.3)
        XCTAssertFalse(h.expanded)
    }
}
