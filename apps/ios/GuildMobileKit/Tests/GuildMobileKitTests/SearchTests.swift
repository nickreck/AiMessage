import AgentKit
import XCTest
@testable import GuildMobileKit

/// Search finds commissions, errands and to-dos by title, repo or person.
@MainActor
final class SearchTests: XCTestCase {
    private var home: HomeModel!

    override func setUp() async throws {
        let rig = Rig(self)
        rig.cloud.store([Samples.work("w2", seq: 1, title: "Guide", updated: "2026-12-22T10:00:00Z", login: "bob"),
                         Samples.todo("d1", seq: 2, title: "Proofread", notes: "The install page", login: "carol")],
                        in: Samples.docs)
        home = await rig.loadedHome(
            machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop, Samples.docs])],
            records: [Samples.work("w1", seq: 1, title: "Checkout", updated: "2026-12-20T10:00:00Z"),
                      Samples.session("s1", seq: 2, name: "Fix the footer", updated: "2026-12-21T10:00:00Z", login: "bob"),
                      Samples.session("s2", seq: 3, name: "Builder", workID: "w1"),
                      Samples.todo("t1", seq: 4, title: "Buy milk")])
    }

    private func search(_ query: String) -> SearchResults {
        SearchResults(query: query, items: home.items, todos: TodoList(home.mirrors).items)
    }

    private func found(_ query: String) -> [String] {
        let results = search(query)
        return results.work.map(\.title) + results.todos.map(\.todo.title)
    }

    func testNothingIsFoundBeforeAWordIsTyped() {
        XCTAssertTrue(search("").isEmpty)
        XCTAssertTrue(search("   ").isEmpty)
    }

    func testItFindsByTitleInAnyCase() {
        XCTAssertEqual(found("checkout"), ["Checkout"], "a commission")
        XCTAssertEqual(found("FOOTER"), ["Fix the footer"], "an errand")
        XCTAssertEqual(found("milk"), ["Buy milk"], "a to-do")
        XCTAssertEqual(found("builder"), [], "a commission's own agent is not an errand")
    }

    func testItFindsByRepo() {
        XCTAssertEqual(found("octo/docs"), ["Guide", "Proofread"])
        XCTAssertEqual(Set(found("octo/shop")), ["Checkout", "Fix the footer", "Buy milk"])
    }

    func testItFindsByPerson() {
        XCTAssertEqual(found("bob"), ["Guide", "Fix the footer"])
        XCTAssertEqual(found("carol"), ["Proofread"], "a teammate's to-do")
        XCTAssertEqual(Set(found("alice")), ["Checkout", "Buy milk"])
    }

    func testATodosNotesCountAndEveryWordMustMatch() {
        XCTAssertEqual(found("install"), ["Proofread"])
        XCTAssertEqual(found("milk shop"), ["Buy milk"])
        XCTAssertEqual(found("milk docs"), [])
    }

    func testCommissionsAndErrandsComeNewestFirstAndOpenTheirPage() throws {
        let work = search("octo/shop").work
        XCTAssertEqual(work.map(\.title), ["Fix the footer", "Checkout"])
        XCTAssertEqual(work.map(Destination.init), [.errand(repo: Samples.shop, id: "s1"), .commission(repo: Samples.shop, id: "w1")])
    }
}
