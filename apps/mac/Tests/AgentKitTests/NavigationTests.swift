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

    private func e(_ id: String, repo: String = "", needs: Int = 0, finished: Bool = false, unseen: Bool = false) -> NavEntry {
        NavEntry(id: id, title: "T\(id)", subtitle: "", status: "Building", needsYou: needs, isFinished: finished, repo: repo, unseenResult: unseen)
    }

    func testNeedsMeFirstThenRepos() {
        let layout = NavList.layout(active: [e("a", repo: "api"), e("b", repo: "web", needs: 1), e("c", repo: "web"), e("d", repo: "api")],
                                    repoTitle: { $0.uppercased() })
        XCTAssertEqual(layout.groups.map(\.title), ["Needs me", "API", "WEB"])
        XCTAssertEqual(layout.groups.map(\.kind), [.needsMe, .repo, .repo])
        XCTAssertEqual(layout.ids, ["b", "a", "d", "c"])
    }

    func testResultNotYetOpenedGoesToNeedsMeAfterDecisions() {
        let layout = NavList.layout(active: [e("a", repo: "api")],
                                    earlier: [e("r", repo: "api", finished: true, unseen: true), e("old", repo: "api", finished: true)])
        XCTAssertEqual(layout.groups.map(\.title), ["Needs me", "api", "Earlier"])
        XCTAssertEqual(layout.groups[0].entries.map(\.id), ["r"])
        XCTAssertEqual(layout.earlier.map(\.id), ["old"])
        let withDecision = NavList.layout(active: [e("d", needs: 1)], earlier: [e("r", finished: true, unseen: true)])
        XCTAssertEqual(withDecision.groups[0].entries.map(\.id), ["d", "r"])
    }

    func testEntryIsInOneGroupOnly() {
        let layout = NavList.layout(active: [e("a", repo: "api", needs: 1), e("b", repo: "api")])
        XCTAssertEqual(layout.ids, ["a", "b"])
        XCTAssertEqual(layout.groups.map(\.title), ["Needs me", "api"])
    }

    func testGroupingOffKeepsNeedsMeOnTop() {
        let layout = NavList.layout(active: [e("a", repo: "api"), e("b", repo: "web", needs: 1)], byRepo: false)
        XCTAssertEqual(layout.groups.map(\.kind), [.needsMe, .all])
        XCTAssertEqual(layout.ids, ["b", "a"])
    }

    func testNoRepoGoesUnderOther() {
        XCTAssertEqual(NavList.layout(active: [e("a")]).groups.map(\.title), ["Other"])
    }

    func testEmptyLayoutAndHiddenCount() {
        XCTAssertTrue(NavList.layout(active: []).isEmpty)
        XCTAssertEqual(NavList.layout(active: [], earlier: [e("x", finished: true)], hiddenEarlier: 4).hiddenEarlier, 4)
    }

    func testStatusLineForAResultToLookAt() {
        XCTAssertEqual(e("a", finished: true, unseen: true).statusLine, "Building · take a look".replacingOccurrences(of: "Building", with: "Finished"))
        XCTAssertEqual(e("a", needs: 1, unseen: true).statusLine, "Building")
        XCTAssertTrue(e("a", finished: true, unseen: true).needsMe)
        XCTAssertFalse(e("a").needsMe)
    }

    func testRequestEntryCarriesTheRequest() {
        let item = RequestItem(id: "w:1", title: "Add login", project: "api", status: "Building", monogram: "A", progress: 0.5,
                               needsYou: 1, isFast: false, isFinished: false, updatedAt: nil)
        let e = NavEntry(request: item, projectTitle: "API")
        XCTAssertEqual([e.id, e.title, e.subtitle, e.status], ["w:1", "Add login", "API", "Building"])
        XCTAssertTrue(e.needsAttention)
        XCTAssertEqual(e.request, item)
        XCTAssertEqual(e.repo, "api")
        XCTAssertFalse(e.unseenResult)
        var delivered = item
        delivered.isDelivered = true
        XCTAssertTrue(NavEntry(request: delivered, projectTitle: "API").unseenResult)
        XCTAssertFalse(NavEntry(request: delivered, projectTitle: "API", seen: ["w:1"]).unseenResult)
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
