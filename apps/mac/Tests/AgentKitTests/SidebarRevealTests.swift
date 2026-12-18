import XCTest
@testable import AgentKit

final class SidebarRevealTests: XCTestCase {
    func testHiddenAndIdleSchedulesNothing() {
        XCTAssertNil(SidebarReveal().pending)
    }

    func testRestingOnTheStripShowsAfterTheShortDelay() throws {
        var s = SidebarReveal()
        s.overStrip = true
        let p = try XCTUnwrap(s.pending)
        XCTAssertTrue(p.visible)
        XCTAssertEqual(p.delay, SidebarReveal.showDelay)
        s.settle()
        XCTAssertTrue(s.visible)
        XCTAssertNil(s.pending)
    }

    func testLeavingThePanelHidesAfterTheLongerDelay() throws {
        var s = SidebarReveal()
        s.overStrip = true
        s.settle()
        s.overStrip = false
        s.overPanel = true
        XCTAssertNil(s.pending, "moving from the strip onto the panel keeps it open")
        s.overPanel = false
        let p = try XCTUnwrap(s.pending)
        XCTAssertFalse(p.visible)
        XCTAssertEqual(p.delay, SidebarReveal.hideDelay)
        XCTAssertGreaterThan(SidebarReveal.hideDelay, SidebarReveal.showDelay)
    }

    func testHoldKeepsItOpenWithoutThePointer() {
        var s = SidebarReveal()
        s.overPanel = true
        s.settle()
        s.holding = true
        s.overPanel = false
        XCTAssertNil(s.pending, "a menu, text field or drag keeps the panel")
        s.holding = false
        XCTAssertEqual(s.pending?.visible, false)
    }

    func testPointerBackBeforeTheDelayCancelsTheHide() {
        var s = SidebarReveal()
        s.overPanel = true
        s.settle()
        s.overPanel = false
        XCTAssertEqual(s.pending?.visible, false)
        s.overPanel = true
        XCTAssertNil(s.pending)
    }

    func testSuppressedStripDoesNothing() {
        var s = SidebarReveal()
        s.suppressed = true
        s.overStrip = true
        XCTAssertNil(s.pending)
        s.settle()
        XCTAssertFalse(s.visible)
    }

    func testSuppressingAnOpenPanelHidesItAtOnce() throws {
        var s = SidebarReveal()
        s.overPanel = true
        s.holding = true
        s.settle()
        s.suppressed = true
        let p = try XCTUnwrap(s.pending)
        XCTAssertFalse(p.visible)
        XCTAssertEqual(p.delay, 0)
        s.settle()
        XCTAssertFalse(s.visible)
    }
}
