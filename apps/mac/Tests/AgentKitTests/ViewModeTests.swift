import Foundation
import XCTest
@testable import AgentKit

final class ViewModeTests: XCTestCase {
    func testResolveStoredChoiceWins() {
        XCTAssertEqual(ViewMode.resolve(stored: "developer", legacyDeveloper: false), .developer)
        XCTAssertEqual(ViewMode.resolve(stored: "factory", legacyDeveloper: true), .factory)
    }

    func testResolveMigratesTheOldToggle() {
        XCTAssertEqual(ViewMode.resolve(stored: nil, legacyDeveloper: true), .developer)
        XCTAssertEqual(ViewMode.resolve(stored: nil, legacyDeveloper: false), .factory)
        XCTAssertEqual(ViewMode.resolve(stored: nil, legacyDeveloper: nil), .factory, "a fresh install starts in Factory")
        XCTAssertEqual(ViewMode.resolve(stored: "bogus", legacyDeveloper: true), .developer, "an unreadable value falls back to the old toggle")
    }

    func testLabelsAndToggle() {
        XCTAssertEqual(ViewMode.factory.other, .developer)
        XCTAssertEqual(ViewMode.developer.other, .factory)
        XCTAssertEqual(ViewMode.factory.title, "Factory")
        XCTAssertEqual(ViewMode.developer.title, "Workshop")
        XCTAssertEqual(ViewMode.developer.rawValue, "developer", "the stored value is unchanged by the rename")
        XCTAssertNotEqual(ViewMode.factory.symbol, ViewMode.developer.symbol)
    }

    func testSelectionStaysWhileItIsStillListedInEitherView() {
        let ids = ["s1", "w:a", "s2"]
        for mode in ViewMode.allCases {
            XCTAssertEqual(mode.selection(after: "s1", ids: ids), "s1", "\(mode): a task stays selected")
            XCTAssertEqual(mode.selection(after: "w:a", ids: ids), "w:a", "\(mode): a job stays selected")
        }
    }

    func testSelectionFallsBackByView() {
        XCTAssertNil(ViewMode.factory.selection(after: "gone", ids: ["s1"]), "Factory: the start box")
        XCTAssertNil(ViewMode.factory.selection(after: nil, ids: ["s1"]))
        XCTAssertEqual(ViewMode.developer.selection(after: "gone", ids: ["s1", "s2"]), "s1", "Workshop: the first item")
        XCTAssertEqual(ViewMode.developer.selection(after: nil, ids: ["w:a"]), "w:a")
        XCTAssertNil(ViewMode.developer.selection(after: nil, ids: []), "nothing listed: the empty state")
    }
}
