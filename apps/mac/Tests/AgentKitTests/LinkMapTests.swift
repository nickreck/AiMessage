import Foundation
import XCTest
@testable import AgentKit

final class LinkMapTests: XCTestCase {
    private func end(_ id: String, _ title: String = "", kind: String = "commission") -> JSON {
        ["kind": kind, "id": id, "title": title.isEmpty ? id : title, "repo": "web", "status": "building", "closed": false]
    }

    private func link(_ id: String, _ kind: String, _ from: String, _ to: String, at minute: Int = 0, suggested: Bool = false) -> JSON {
        ["id": id, "kind": kind, "from": end(from), "to": end(to), "state": suggested ? "suggested" : "confirmed",
         "reason": "", "created_at": String(format: "2026-12-01T10:%02d:00Z", minute)]
    }

    private func layout(_ links: [JSON], items: [JSON] = []) -> LinkMap.Layout {
        LinkMap.layout(LinkGraph(["items": items, "links": links]))
    }

    private func column(_ l: LinkMap.Layout, _ id: String) -> Int? { l.nodes.first { $0.id == id }?.column }

    func testAChainGetsColumns0To2() {
        let l = layout([link("1", "builds_on", "B", "A"), link("2", "builds_on", "C", "B")])
        XCTAssertEqual([column(l, "A"), column(l, "B"), column(l, "C")], [0, 1, 2])
        XCTAssertEqual(l.columns, 3)
    }

    func testADiamondUsesTheLongestPath() {
        let l = layout([link("1", "builds_on", "B", "A"), link("2", "builds_on", "C", "A"),
                        link("3", "builds_on", "D", "B"), link("4", "builds_on", "D", "C"), link("5", "builds_on", "D", "A")])
        XCTAssertEqual([column(l, "A"), column(l, "B"), column(l, "C"), column(l, "D")], [0, 1, 1, 2])
    }

    func testRelatedToDoesNotMoveAColumn() {
        let l = layout([link("1", "builds_on", "B", "A"), link("2", "related_to", "C", "B"), link("3", "related_to", "A", "D")])
        XCTAssertEqual([column(l, "A"), column(l, "B"), column(l, "C"), column(l, "D")], [0, 1, 0, 0])
        XCTAssertEqual(l.edges.filter { !$0.buildsOn }.count, 2)
    }

    func testACycleTerminatesWithEveryItemPlaced() {
        let l = layout([link("1", "builds_on", "A", "B"), link("2", "builds_on", "B", "C"), link("3", "builds_on", "C", "A")])
        XCTAssertEqual([column(l, "A"), column(l, "B"), column(l, "C")], [2, 1, 0])
        XCTAssertEqual(l.edges.count, 3)
    }

    func testADisconnectedItemSitsInColumn0() {
        let l = layout([link("1", "builds_on", "B", "A")], items: [end("Z", "Lonely")])
        XCTAssertEqual(column(l, "Z"), 0)
        XCTAssertEqual(l.nodes.count, 3)
    }

    func testTheOrderWithinAColumnIsTheOldestLinkThenTitle() {
        let l = layout([link("1", "related_to", "X", "B", at: 5), link("2", "related_to", "X", "A", at: 9),
                        link("3", "related_to", "X", "C", at: 5)], items: [end("D", "Delta")])
        let zero = l.nodes.filter { $0.column == 0 }
        XCTAssertEqual(zero.map(\.id), ["B", "C", "X", "A", "D"])
        XCTAssertEqual(zero.map(\.row), [0, 1, 2, 3, 4])
    }

    func testItemsWithoutAReadableTimeSortAfterDatedOnesThenByTitleThenID() {
        func undated(_ id: String, _ from: String, _ to: String) -> JSON {
            var j = link(id, "related_to", from, to); j["created_at"] = "garbage"; return j
        }
        let l = layout([link("1", "related_to", "Y", "D", at: 3), undated("2", "T1", "T2"), undated("3", "T3", "T4")],
                       items: [["kind": "commission", "id": "t5", "title": "T2"]])
        XCTAssertEqual(l.nodes.map(\.id), ["D", "Y", "T1", "T2", "t5", "T3", "T4"])
    }

    func testAFailedLoadAfterAGoodOneLeavesNoCards() {
        var state = LinkMapState()
        state.loaded(LinkGraph(["links": [link("1", "builds_on", "B", "A")]]))
        XCTAssertEqual(state.layout.nodes.count, 2)
        state.loadFailed("daemon away")
        XCTAssertTrue(state.layout.isEmpty)
        XCTAssertEqual(state.error, "daemon away")
        state.loaded(LinkGraph(["links": [link("1", "builds_on", "B", "A")]]))
        XCTAssertEqual(state.error, "")
    }

    func testAReloadOfTheSameProjectKeepsTheCardsAndAChangeClearsThem() {
        var state = LinkMapState()
        state.loading("web")
        state.loaded(LinkGraph(["links": [link("1", "builds_on", "B", "A")]]))
        state.loading("web")
        XCTAssertEqual(state.layout.nodes.count, 2)
        state.loading("api")
        XCTAssertTrue(state.layout.isEmpty)
        XCTAssertEqual(state.error, "")
    }

    func testTheOrderIsStableWhateverTheInputOrder() {
        let links = [link("1", "builds_on", "B", "A"), link("2", "builds_on", "C", "A"), link("3", "related_to", "C", "B")]
        XCTAssertEqual(layout(links).nodes, layout(links.reversed()).nodes)
    }

    func testSuggestedEdgesAreMarked() {
        let l = layout([link("1", "builds_on", "B", "A", suggested: true)])
        XCTAssertEqual(l.edges, [LinkMap.Edge(id: "1", from: "B", to: "A", buildsOn: true, suggested: true)])
    }

    func testAnEmptyGraphIsEmpty() {
        XCTAssertTrue(layout([]).isEmpty)
        XCTAssertEqual(layout([]).columns, 0)
    }

    func testDecodingTheGraphAnswer() {
        let g = LinkGraph(["items": [end("A", "Themes"), ["id": "e1", "kind": "errand", "title": "Fix", "pr_number": 7, "pr_url": "u"]],
                           "links": [link("1", "builds_on", "B", "A"), ["id": "bad", "kind": "other"]]])
        XCTAssertEqual(g.items.map(\.title), ["Themes", "Fix"])
        XCTAssertEqual(g.items[1].prNumber, 7)
        XCTAssertEqual(g.links.map(\.id), ["1"])
        XCTAssertNotNil(g.links[0].created)
        XCTAssertTrue(LinkGraph([:]).items.isEmpty)
    }

    func testTheGraphPathEscapesTheProject() {
        XCTAssertEqual(LinkRequests.graph(repo: "web"), "/v1/links/graph?repo=web")
        XCTAssertEqual(LinkRequests.graph(repo: "a&b c"), "/v1/links/graph?repo=a%26b%20c")
    }

    func testTheProjectPickerAlwaysOffersTheOpenedProject() {
        XCTAssertEqual(LinkMap.projects(known: ["a", "b"], opened: "b"), ["a", "b"])
        XCTAssertEqual(LinkMap.projects(known: ["a"], opened: "z"), ["z", "a"])
        XCTAssertEqual(LinkMap.projects(known: ["a"], opened: ""), ["a"])
    }
}
