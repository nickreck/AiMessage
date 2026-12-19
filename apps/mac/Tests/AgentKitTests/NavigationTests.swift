import XCTest
@testable import AgentKit

final class NavigationTests: XCTestCase {
    private func entry(_ id: String, needs: Int = 0, finished: Bool = false) -> NavEntry {
        NavEntry(id: id, title: "T\(id)", subtitle: "", status: "", needsYou: needs, isFinished: finished)
    }

    func testStyleReadsStoredValueAndFallsBackToDefault() {
        XCTAssertEqual(NavStyle.resolve(stored: "tabs"), .tabs)
        XCTAssertEqual(NavStyle.resolve(stored: "nonsense"), NavStyle.defaultStyle)
        XCTAssertEqual(NavStyle.resolve(stored: nil), NavStyle.defaultStyle)
        XCTAssertTrue(NavStyle.sidebar.hasSidebar)
        XCTAssertFalse(NavStyle.switcher.hasSidebar)
    }

    func testLayoutIdsWalkActiveThenEarlier() {
        let layout = NavLayout(active: [entry("a"), entry("b", needs: 1)], earlier: [entry("c", finished: true)], hiddenEarlier: 3)
        XCTAssertEqual(layout.ids, ["a", "b", "c"])
        XCTAssertFalse(layout.isEmpty)
        XCTAssertEqual(layout.hiddenEarlier, 3)
        XCTAssertTrue(NavLayout(active: [], earlier: []).isEmpty)
    }

    func testRequestEntryCarriesTheRequest() {
        let item = RequestItem(id: "w:1", title: "Add login", project: "api", status: "Building", monogram: "A", progress: 0.5,
                               needsYou: 1, isFast: false, isFinished: false, updatedAt: nil)
        let e = NavEntry(request: item, projectTitle: "API")
        XCTAssertEqual([e.id, e.title, e.subtitle, e.status], ["w:1", "Add login", "API", "Building"])
        XCTAssertTrue(e.needsAttention)
        XCTAssertEqual(e.request, item)
    }

    func testTabTitleIsCutWithAnEllipsis() {
        XCTAssertEqual(NavList.tabTitle("Short"), "Short")
        XCTAssertEqual(NavList.tabTitle("A very long request title indeed", limit: 10), "A very lo…")
        XCTAssertEqual(NavList.tabTitle("  padded  "), "padded")
    }

    func testSessionStates() {
        XCTAssertEqual(NavState.session(status: "waiting", exited: false), .needsYou)
        XCTAssertEqual(NavState.session(status: "approval", exited: false), .needsYou)
        XCTAssertEqual(NavState.session(status: "working", exited: false), .working)
        XCTAssertEqual(NavState.session(status: "finished", exited: false), .finished)
        XCTAssertEqual(NavState.session(status: "stopped", exited: false), .finished)
        XCTAssertEqual(NavState.session(status: "working", exited: true), .finished)
    }

    func testRequestEntryStates() {
        XCTAssertEqual(entry("a", needs: 1).state, .needsYou)
        XCTAssertEqual(entry("a").state, .working)
        XCTAssertEqual(entry("a", finished: true).state, .finished)
        XCTAssertEqual(entry("a", needs: 1, finished: true).state, .finished)
    }

    func testStateFilterMatches() {
        XCTAssertTrue(NavStateFilter.all.matches(.finished))
        XCTAssertTrue(NavStateFilter.needsYou.matches(.needsYou))
        XCTAssertFalse(NavStateFilter.needsYou.matches(.working))
        XCTAssertTrue(NavStateFilter.working.matches(.working))
        XCTAssertFalse(NavStateFilter.working.matches(.finished))
        XCTAssertTrue(NavStateFilter.finished.matches(.finished))
    }

    func testFilterTitle() {
        XCTAssertEqual(NavStateFilter.title(state: .all, project: "", unfiltered: "All projects"), "All projects")
        XCTAssertEqual(NavStateFilter.title(state: .needsYou, project: "", unfiltered: "All projects"), "Needs you")
        XCTAssertEqual(NavStateFilter.title(state: .all, project: "Storefront", unfiltered: "All projects"), "Storefront")
        XCTAssertEqual(NavStateFilter.title(state: .working, project: "Storefront", unfiltered: "All projects"), "Working · Storefront")
    }
}
