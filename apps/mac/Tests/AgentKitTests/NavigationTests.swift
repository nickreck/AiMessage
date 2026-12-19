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

    func testEmptyLayout() {
        XCTAssertTrue(NavList.layout(active: []).isEmpty)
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
                                    earlier: [e("old", repo: "b", finished: true)], grouping: .status)
        XCTAssertEqual(layout.groups.map(\.title), ["Needs me", "Working", "Done"])
        XCTAssertEqual(layout.ids, ["n", "w", "x", "old"])
        XCTAssertTrue(layout.groups.last?.kind == .earlier)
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

    private func many(_ n: Int, prefix: String = "e", repo: String = "r", needs: Int = 0) -> [NavEntry] {
        (0..<n).map { e("\(prefix)\($0)", repo: repo, needs: needs) }
    }

    func testPageCutsEveryGroupAndCountsTheRest() {
        let layout = NavList.layout(active: many(5, prefix: "n", needs: 1) + many(70, prefix: "a", repo: "api") + many(3, prefix: "w", repo: "web"))
        let paged = NavList.page(layout, limit: 30)
        XCTAssertEqual(paged.groups.map { $0.entries.count }, [5, 30, 3])
        XCTAssertEqual(paged.groups.map(\.hidden), [0, 40, 0])
        XCTAssertEqual(paged.hidden, 40)
        XCTAssertEqual(paged.ids.count, 38, "j and k walk only what is shown")
    }

    func testPageAddsWhatWasAskedForPerGroup() {
        let layout = NavList.layout(active: many(70, repo: "api"))
        let paged = NavList.page(layout, limit: 30, extra: ["repo-api": 30])
        XCTAssertEqual(paged.groups[0].entries.count, 60)
        XCTAssertEqual(paged.groups[0].hidden, 10)
        XCTAssertEqual(NavList.page(layout, limit: 30, extra: ["repo-api": 500]).hidden, 0)
    }

    func testNeedsMeIsPagedToo() {
        let layout = NavList.layout(active: many(100, needs: 1))
        let paged = NavList.page(layout, limit: 30)
        XCTAssertEqual(paged.groups[0].kind, .needsMe)
        XCTAssertEqual(paged.groups[0].entries.count, 30)
        XCTAssertEqual(paged.groups[0].hidden, 70)
    }

    func testShortGroupsAreLeftAlone() {
        let layout = NavList.layout(active: many(4))
        XCTAssertEqual(NavList.page(layout, limit: 30), layout)
    }

    func testTabsAreCappedAndKeepTheOpenItem() {
        let layout = NavList.layout(active: many(3, prefix: "n", needs: 1) + many(40, prefix: "a", repo: "api"))
        let tabs = NavList.tabIDs(layout, current: "a39", limit: 12)
        XCTAssertEqual(tabs.ids.count, 12)
        XCTAssertEqual(tabs.more, 31)
        XCTAssertEqual(Array(tabs.ids.prefix(3)), ["n0", "n1", "n2"], "Needs me tabs come first")
        XCTAssertEqual(tabs.ids.last, "a39", "the open item is always a tab")
        XCTAssertEqual(NavList.tabIDs(layout, current: nil, limit: 100).more, 0)
    }

    func testBuildingAPageOfAFiveThousandIsQuick() {
        let entries = (0..<5000).map { e("x\($0)", repo: "r\($0 % 40)", needs: $0 % 50 == 0 ? 1 : 0, finished: $0 % 3 == 0) }
        let start = Date()
        let layout = NavList.page(NavList.layout(active: entries.filter { !$0.isFinished }, earlier: entries.filter(\.isFinished)))
        _ = NavList.counts(entries)
        _ = NavList.projects(entries)
        XCTAssertLessThan(Date().timeIntervalSince(start), 2.0)
        XCTAssertLessThanOrEqual(layout.ids.count, 30 * layout.groups.count)
    }
}
