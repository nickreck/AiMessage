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
        XCTAssertEqual(NavStyle.resolve(stored: "switcher"), .tabs, "the removed switcher style reads as the pills")
        XCTAssertEqual(NavStyle.defaultStyle, .tabs)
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

    func testTheKindsWordsAreTheListsOwn() {
        XCTAssertEqual(NavKind.job.word, "Commission")
        XCTAssertEqual(NavKind.task.word, "Errand")
    }

    func testTheLineNamesTheKindProjectAndStandingLeavingOutEmptyParts() {
        let job = NavEntry(id: "w:1", title: "Login", subtitle: "API", status: "Building", needsYou: 0, isFinished: false)
        XCTAssertEqual(navLine(job), "Commission · API · Building")
        let task = NavEntry(id: "s1", title: "Fix", subtitle: "", status: "Waiting", needsYou: 1, isFinished: false, kind: .task)
        XCTAssertEqual(navLine(task), "Errand · Waiting")
        let unseen = NavEntry(id: "s2", title: "Fix", subtitle: "API", status: "", needsYou: 0, isFinished: true,
                              unseenResult: true, kind: .task)
        XCTAssertEqual(navLine(unseen), "Errand · API · Finished · take a look", "a result not yet opened says what to do")
    }

    func testRequestEntryCarriesTheRequest() {
        let item = RequestItem(id: "w:1", title: "Add login", project: "api", status: "Building", progress: 0.5,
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
        XCTAssertEqual(NavState.session(status: "finished", exited: false), .needsYou, "an open errand that finished waits for review")
        XCTAssertEqual(NavState.session(status: "stopped", exited: false), .needsYou)
        XCTAssertEqual(NavState.session(status: "working", exited: true), .needsYou)
    }

    /// Plan section B: a task is Done only once it is closed.
    func testTaskStateTable() {
        func of(_ status: String, exited: Bool = false, closed: Bool = false, pr: String = "") -> (NavState, String) {
            let s = TaskStanding.of(status: status, exited: exited, closed: closed, prState: pr)
            return (s.state, s.label)
        }
        XCTAssertEqual(of("working").0, .working)
        XCTAssertEqual(of("settling").0, .working)
        XCTAssertEqual(of("waiting").0, .needsYou)
        XCTAssertEqual(of("approval").0, .needsYou)
        XCTAssertTrue(of("finished") == (.needsYou, "Ready for review"))
        XCTAssertTrue(of("stopped") == (.needsYou, "Stopped"))
        XCTAssertTrue(of("working", exited: true) == (.needsYou, "Stopped"))
        XCTAssertTrue(of("finished", closed: true, pr: "MERGED") == (.finished, "Merged"))
        XCTAssertTrue(of("finished", closed: true, pr: "merged") == (.finished, "Merged"))
        XCTAssertTrue(of("finished", closed: true, pr: "CLOSED") == (.finished, "Closed"))
        XCTAssertTrue(of("stopped", closed: true) == (.finished, "Closed"))
        XCTAssertTrue(of("working", closed: true, pr: "OPEN") == (.finished, "Closed"))
    }

    private func task(_ id: String, _ status: String, exited: Bool = false, closed: Bool = false, pr: String = "") -> NavEntry {
        NavEntry(taskID: id, title: id, subtitle: "", status: status, exited: exited, closed: closed, prState: pr, repo: "r")
    }

    func testTaskEntries() {
        let review = task("a", "finished")
        XCTAssertEqual(review.state, .needsYou)
        XCTAssertTrue(review.needsMe)
        XCTAssertEqual(review.status, "Ready for review")
        XCTAssertEqual(review.kind, .task)
        XCTAssertFalse(review.isFinished)
        let merged = task("b", "finished", closed: true, pr: "MERGED")
        XCTAssertEqual(merged.state, .finished)
        XCTAssertFalse(merged.needsMe)
        XCTAssertTrue(merged.isFinished)
        XCTAssertEqual(merged.status, "Merged")
        XCTAssertEqual(task("c", "working").state, .working)
        XCTAssertFalse(task("c", "working").needsMe)
        // A job's agent never needs the owner itself.
        let agent = NavEntry(taskID: "m", title: "m", subtitle: "", status: "waiting", exited: false, closed: false, prState: "", workAgent: true)
        XCTAssertFalse(agent.needsMe)
        XCTAssertEqual(agent.state, .working)
    }

    func testATaskCountsOnceInNeedsMe() {
        let entries = [task("q", "waiting"), task("r", "finished"), task("s", "stopped"), task("w", "working"),
                       task("m", "finished", closed: true, pr: "MERGED"), task("c", "stopped", closed: true)]
        let counts = NavList.counts(entries)
        XCTAssertEqual(counts[.needsYou], 3)
        XCTAssertEqual(counts[.working], 1)
        XCTAssertEqual(counts[.finished], 2)
        let layout = NavList.layout(active: entries.filter { $0.state != .finished }, earlier: entries.filter { $0.state == .finished })
        let needsMe = layout.groups.first { $0.kind == .needsMe }?.entries.map(\.id) ?? []
        XCTAssertEqual(Set(needsMe), ["q", "r", "s"])
        XCTAssertEqual(needsMe.count, 3, "each errand once")
        XCTAssertEqual(layout.ids.count, Set(layout.ids).count, "no errand listed twice")
        XCTAssertEqual(layout.earlier.map(\.id), ["m", "c"], "closed errands are Done")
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
        XCTAssertEqual(NavGrouping.project.title, "Project")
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

    private func item(_ id: String, kind: NavKind = .job, repo: String = "", title: String? = nil, age: Double = 0, needs: Int = 0,
                       state: NavState? = nil, unseen: Bool = false) -> NavEntry {
        NavEntry(id: id, title: title ?? "T\(id)", subtitle: "", status: "", needsYou: needs, isFinished: state == .finished, state: state,
                 repo: repo, unseenResult: unseen, kind: kind, updated: Date(timeIntervalSince1970: 1_000_000 - age))
    }

    func testKindFilterMatchesJobsAndTasks() {
        let job = item("j"), task = item("t", kind: .task)
        XCTAssertTrue(NavKindFilter.all.matches(job) && NavKindFilter.all.matches(task))
        XCTAssertTrue(NavKindFilter.jobs.matches(job))
        XCTAssertFalse(NavKindFilter.jobs.matches(task))
        XCTAssertTrue(NavKindFilter.tasks.matches(task))
        XCTAssertFalse(NavKindFilter.tasks.matches(job))
    }

    func testFastRequestIsATask() {
        let fast = RequestItem(id: "s1", title: "Fix typo", project: "api", status: "", progress: nil, needsYou: 0,
                               isFast: true, isFinished: false, updatedAt: nil, isDelivered: false)
        XCTAssertEqual(NavEntry(request: fast, projectTitle: "API").kind, .task)
    }

    func testSortOrders() {
        let a: NavEntry = item("a", repo: "web", title: "beta", age: 30)
        let b: NavEntry = item("b", repo: "api", title: "Alpha", age: 10)
        let c: NavEntry = item("c", title: "gamma", age: 20)
        let all: [NavEntry] = [a, b, c]
        XCTAssertEqual(NavList.sorted(all, by: .newest).map(\.id), ["b", "c", "a"])
        XCTAssertEqual(NavList.sorted(all, by: .oldest).map(\.id), ["a", "c", "b"])
        XCTAssertEqual(NavList.sorted(all, by: .name).map(\.id), ["b", "a", "c"], "case does not matter")
        XCTAssertEqual(NavList.sorted(all, by: .project).map(\.id), ["b", "a", "c"], "api, web, then no project")
    }

    func testAttentionSortPutsDecisionsThenUnopenedResultsFirst() {
        let old: NavEntry = item("old", age: 1)
        let new: NavEntry = item("new", age: 100)
        let done: NavEntry = item("done", age: 50, unseen: true)
        let ask: NavEntry = item("ask", age: 200, needs: 1)
        let all: [NavEntry] = [old, new, done, ask]
        XCTAssertEqual(NavList.sorted(all, by: .attention).map(\.id), ["ask", "done", "old", "new"])
    }

    func testSortKeepsTheGivenOrderForTies() {
        let x: NavEntry = item("x", title: "same")
        let y: NavEntry = item("y", title: "same")
        let z: NavEntry = item("z", title: "same")
        let all: [NavEntry] = [x, y, z]
        for sort in NavSort.allCases { XCTAssertEqual(NavList.sorted(all, by: sort).map(\.id), ["x", "y", "z"], "\(sort)") }
    }

    func testBarIsFlatUncappedAndMixesJobsAndTasks() {
        var all: [NavEntry] = []
        for i in 0..<40 {
            let kind: NavKind = i % 2 == 0 ? .job : .task
            let repo: String = i % 3 == 0 ? "api" : "web"
            all.append(item("e\(i)", kind: kind, repo: repo, age: Double(i)))
        }
        let bar: [NavEntry] = NavList.barEntries(all, sort: .newest, includeFinished: false)
        XCTAssertEqual(bar.count, 40, "no cap")
        XCTAssertEqual(bar.first?.id, "e0")
        let kinds: Set<NavKind> = Set(bar.map { $0.kind })
        XCTAssertEqual(kinds, [NavKind.job, NavKind.task])
    }

    func testBarLeavesSeenFinishedItemsOffUnlessAskedAndKeepsTheOpenOne() {
        let w: NavEntry = item("w", state: NavState.working)
        let f: NavEntry = item("f", state: NavState.finished)
        let r: NavEntry = item("r", state: NavState.finished, unseen: true)
        let o: NavEntry = item("o", state: NavState.finished)
        let all: [NavEntry] = [w, f, r, o]
        XCTAssertEqual(NavList.barEntries(all, sort: .newest, includeFinished: false).map(\.id), ["w", "r"])
        XCTAssertEqual(NavList.barEntries(all, sort: .newest, includeFinished: false, current: "o").map(\.id), ["w", "r", "o"])
        XCTAssertEqual(NavList.barEntries(all, sort: .newest, includeFinished: true).count, 4)
    }

    func testSortStoredValue() {
        XCTAssertEqual(NavSort.resolve(stored: "name"), .name)
        XCTAssertEqual(NavSort.resolve(stored: "nonsense"), .attention)
        XCTAssertEqual(NavSort.resolve(stored: nil), .attention)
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
