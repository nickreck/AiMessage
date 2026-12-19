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
        XCTAssertEqual(NavStyle.resolve(stored: "sidebar"), NavStyle.defaultStyle, "the removed sidebar style reads as the default")
        XCTAssertEqual(NavStyle.resolve(stored: "overview"), .overview)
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
        let layout = NavList.layout(active: [e("a", repo: "api"), e("b", repo: "web", needs: 1)], grouping: .none)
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


    func testStateFilterMatchesEntries() {
        let decision = e("d", needs: 1), result = e("r", finished: true, unseen: true), working = e("w"), done = e("x", finished: true)
        XCTAssertTrue(NavStateFilter.all.matches(done))
        XCTAssertTrue(NavStateFilter.needsYou.matches(decision))
        XCTAssertTrue(NavStateFilter.needsYou.matches(result), "a result not yet opened is Needs me")
        XCTAssertFalse(NavStateFilter.needsYou.matches(done))
        XCTAssertTrue(NavStateFilter.working.matches(working))
        XCTAssertFalse(NavStateFilter.working.matches(done))
        XCTAssertTrue(NavStateFilter.finished.matches(done))
        XCTAssertTrue(NavStateFilter.finished.matches(result), "Done and Needs me overlap on a result not yet opened")
        XCTAssertEqual(NavStateFilter.finished.title, "Done")
    }

    func testCountsSayWhatEachChoiceWouldShow() {
        let counts = NavList.counts([e("d", needs: 1), e("r", finished: true, unseen: true), e("w"), e("w2"), e("x", finished: true)])
        XCTAssertEqual(counts[.all], 5)
        XCTAssertEqual(counts[.needsYou], 2)
        XCTAssertEqual(counts[.working], 2)
        XCTAssertEqual(counts[.finished], 2)
    }

    func testProjectCountsKeepFirstSeenOrder() {
        let list = NavList.projects([e("a", repo: "web"), e("b", repo: "api"), e("c", repo: "web"), e("d")])
        XCTAssertEqual(list.map(\.repo), ["web", "api"])
        XCTAssertEqual(list.map(\.count), [2, 1])
    }

    func testStatusGrouping() {
        let layout = NavList.layout(active: [e("w", repo: "a"), e("n", repo: "a", needs: 1), e("x", repo: "a", finished: true)],
                                    earlier: [e("old", repo: "b", finished: true)], hiddenEarlier: 2, grouping: .status)
        XCTAssertEqual(layout.groups.map(\.title), ["Needs me", "Working", "Done"])
        XCTAssertEqual(layout.ids, ["n", "w", "x", "old"])
        XCTAssertTrue(layout.groups.last?.kind == .earlier, "Show more belongs to the last group")
    }

    func testNoGroupingKeepsOneList() {
        let layout = NavList.layout(active: [e("a", repo: "x"), e("b", repo: "y")], grouping: .none)
        XCTAssertEqual(layout.groups.map(\.title), [""])
        let withNeeds = NavList.layout(active: [e("a"), e("n", needs: 1)], grouping: .none)
        XCTAssertEqual(withNeeds.groups.map(\.title), ["Needs me", "Everything else"])
    }

    func testGroupingMigratesTheOldSetting() {
        XCTAssertEqual(NavGrouping.resolve(stored: nil, legacyByRepo: nil), .project)
        XCTAssertEqual(NavGrouping.resolve(stored: nil, legacyByRepo: true), .project)
        XCTAssertEqual(NavGrouping.resolve(stored: nil, legacyByRepo: false), .none)
        XCTAssertEqual(NavGrouping.resolve(stored: "status", legacyByRepo: false), .status)
        XCTAssertEqual(NavGrouping.resolve(stored: "junk", legacyByRepo: nil), .project)
        XCTAssertEqual(NavGrouping.project.title(developer: true), "Repo")
        XCTAssertEqual(NavPageLayout.resolve(stored: "list"), .list)
        XCTAssertEqual(NavPageLayout.resolve(stored: nil), .cards)
    }
}
