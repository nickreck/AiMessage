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
        XCTAssertEqual(ViewMode.developer.title, "Developer")
        XCTAssertNotEqual(ViewMode.factory.symbol, ViewMode.developer.symbol)
    }

    func testSelectionFallbackToFactory() {
        let sessions = ["s1", "s2"]
        XCTAssertEqual(ViewMode.factory.selection(after: "s1", sessions: sessions), "p:home", "a session does not exist in Factory")
        XCTAssertEqual(ViewMode.factory.selection(after: nil, sessions: sessions), "p:home")
        XCTAssertEqual(ViewMode.factory.selection(after: "w:a", sessions: sessions), "w:a")
        XCTAssertEqual(ViewMode.factory.selection(after: "p:spend", sessions: sessions), "p:spend")
    }

    func testSelectionFallbackToDeveloper() {
        XCTAssertEqual(ViewMode.developer.selection(after: "s2", sessions: ["s1", "s2"]), "s2")
        XCTAssertEqual(ViewMode.developer.selection(after: "p:home", sessions: ["s1", "s2"]), "s1")
        XCTAssertEqual(ViewMode.developer.selection(after: "w:a", sessions: ["s1", "s2"]), "s1")
        XCTAssertEqual(ViewMode.developer.selection(after: "gone", sessions: ["s1"]), "s1")
        XCTAssertNil(ViewMode.developer.selection(after: "p:home", sessions: []), "no sessions: the empty state")
    }

    func testNavOrderPerMode() {
        let groups: [RequestGroup] = []
        let factory = ViewMode.factory.navOrder(groups: groups, sessions: ["s1", "s2"])
        XCTAssertEqual(factory, ["p:home", "p:needs", "p:projects", "p:history"], "Factory never walks sessions")
        XCTAssertEqual(ViewMode.developer.navOrder(groups: groups, sessions: ["s1", "s2"]), ["s1", "s2"],
                       "Developer walks only the sessions")
        XCTAssertEqual(ViewMode.developer.navOrder(groups: groups, sessions: []), [])
    }
}
