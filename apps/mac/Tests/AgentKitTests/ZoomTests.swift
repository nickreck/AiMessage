import Foundation
import XCTest
@testable import AgentKit

final class ZoomTests: XCTestCase {
    func testClampSnapsToTheNearestStep() {
        XCTAssertEqual(Zoom.clamp(1.0), 1.0)
        XCTAssertEqual(Zoom.clamp(1.12), 1.1)
        XCTAssertEqual(Zoom.clamp(0.1), 0.8)
        XCTAssertEqual(Zoom.clamp(9), 1.5)
        XCTAssertEqual(Zoom.clamp(.nan), 1.0)
        XCTAssertEqual(Zoom.clamp(.infinity), 1.0)
    }

    func testResolveFallsBackToStandard() {
        XCTAssertEqual(Zoom.resolve(stored: nil), 1.0)
        XCTAssertEqual(Zoom.resolve(stored: 0), 1.0, "UserDefaults gives 0 for a missing number")
        XCTAssertEqual(Zoom.resolve(stored: -2), 1.0)
        XCTAssertEqual(Zoom.resolve(stored: 1.4), 1.4)
    }

    func testZoomInAndOutWalkTheStepsAndStopAtTheEnds() {
        XCTAssertEqual(Zoom.zoomIn(1.0), 1.1)
        XCTAssertEqual(Zoom.zoomIn(1.1), 1.25)
        XCTAssertEqual(Zoom.zoomIn(1.5), 1.5)
        XCTAssertEqual(Zoom.zoomOut(1.0), 0.9)
        XCTAssertEqual(Zoom.zoomOut(0.9), 0.8)
        XCTAssertEqual(Zoom.zoomOut(0.8), 0.8)
        XCTAssertFalse(Zoom.canZoomIn(1.5))
        XCTAssertFalse(Zoom.canZoomOut(0.8))
        XCTAssertTrue(Zoom.canZoomIn(1.0))
        XCTAssertTrue(Zoom.canZoomOut(1.0))
    }

    func testEveryStepIsReachableFromTheNextOne() {
        for (a, b) in zip(Zoom.steps, Zoom.steps.dropFirst()) {
            XCTAssertEqual(Zoom.zoomIn(a), b)
            XCTAssertEqual(Zoom.zoomOut(b), a)
        }
    }

    func testPercentText() {
        XCTAssertEqual(Zoom.percentText(1.0), "100%")
        XCTAssertEqual(Zoom.percentText(1.25), "125%")
        XCTAssertEqual(Zoom.percentText(0.8), "80%")
    }

    func testColumnKeepsItsDesignedWidthOnALaptop() {
        // 1100 wide window: 0.55 of it is 605, below the 760 design.
        XCTAssertEqual(ReadableColumn.width(base: 760, available: 1100, zoom: 1, fraction: 0.55, growth: 1.6), 760)
    }

    func testColumnGrowsOnAWideWindowButNotWithoutLimit() {
        XCTAssertEqual(ReadableColumn.width(base: 760, available: 2560, zoom: 1, fraction: 0.55, growth: 1.6), 1216, accuracy: 0.01)
        XCTAssertEqual(ReadableColumn.width(base: 760, available: 2000, zoom: 1, fraction: 0.55, growth: 1.6), 1100, accuracy: 0.01)
    }

    func testColumnNeverExceedsTheRoom() {
        XCTAssertEqual(ReadableColumn.width(base: 760, available: 600, zoom: 1), 600)
        XCTAssertEqual(ReadableColumn.width(base: 760, available: 700, zoom: 1.5), 700)
    }

    func testColumnScalesWithZoomAndUnknownRoom() {
        XCTAssertEqual(ReadableColumn.width(base: 760, available: 0, zoom: 1.25), 950)
        XCTAssertEqual(ReadableColumn.width(base: 560, available: 3440, zoom: 1.5, fraction: 0.4, growth: 1.5), 1260, accuracy: 0.01)
    }
}
