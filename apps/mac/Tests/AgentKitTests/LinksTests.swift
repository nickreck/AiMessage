import Foundation
import XCTest
@testable import AgentKit

final class LinksTests: XCTestCase {
    private func end(_ id: String, _ title: String, kind: String = "commission", _ extra: JSON = [:]) -> JSON {
        var j: JSON = ["kind": kind, "id": id, "title": title, "repo": "web", "status": "building", "closed": false]
        for (k, v) in extra { j[k] = v }
        return j
    }

    private func link(_ id: String, _ kind: String, from: JSON, to: JSON, suggested: Bool = false, reason: String = "") -> JSON {
        ["id": id, "kind": kind, "from": from, "to": to, "state": suggested ? "suggested" : "confirmed", "reason": reason]
    }

    private func links(_ items: [JSON]) -> [ItemLink] { LinkList.decode(["links": items]) }

    // MARK: Decoding

    func testDecodesALinkWithAMissingPullRequest() throws {
        let l = try XCTUnwrap(ItemLink(link("l1", "builds_on", from: end("a", "Dark mode"), to: end("b", "Themes"), reason: "Same area")))
        XCTAssertEqual(l.from.title, "Dark mode")
        XCTAssertEqual(l.to.id, "b")
        XCTAssertNil(l.from.prNumber)
        XCTAssertEqual(l.from.prURL, "")
        XCTAssertFalse(l.suggested)
        XCTAssertEqual(l.reason, "Same area")
    }

    func testDecodesAPullRequestAndAnErrand() throws {
        let e = end("s1", "Fix typo", kind: "errand", ["pr_number": 12, "pr_url": "https://x/12", "closed": true])
        let item = LinkItem(e)
        XCTAssertEqual(item.prNumber, 12)
        XCTAssertTrue(item.closed)
        XCTAssertFalse(item.isCommission)
        XCTAssertEqual(item.kindText, "Errand")
    }

    func testAnUnreadableLinkIsLeftOut() {
        let good = link("l1", "related_to", from: end("a", "A"), to: end("b", "B"))
        var noID = good; noID["id"] = ""
        var badKind = good; badKind["kind"] = "extends"
        XCTAssertEqual(links([noID, badKind, good]).map(\.id), ["l1"])
        XCTAssertEqual(LinkList.decode([:]).count, 0)
    }

    // MARK: Grouping

    func testGroupsFromBothEnds() {
        let all = links([
            link("l1", "builds_on", from: end("a", "Dark mode"), to: end("b", "Themes")),
            link("l2", "builds_on", from: end("c", "Schedules"), to: end("a", "Dark mode")),
            link("l3", "related_to", from: end("d", "Export"), to: end("a", "Dark mode")),
            link("l4", "related_to", from: end("a", "Dark mode"), to: end("e", "Print")),
        ])
        let a = RelatedWork.groups(links: all, selfID: "a")
        XCTAssertEqual(a.map(\.title), ["Builds on", "Built on by", "Related to"])
        XCTAssertEqual(a[0].rows.map(\.item.id), ["b"])
        XCTAssertEqual(a[1].rows.map(\.item.id), ["c"])
        XCTAssertEqual(a[2].rows.map(\.item.id), ["d", "e"])

        let b = RelatedWork.groups(links: all, selfID: "b")
        XCTAssertEqual(b.map(\.title), ["Built on by"])
        XCTAssertEqual(b[0].rows.map(\.item.id), ["a"])
    }

    func testEmptyGroupsAreLeftOutAndStrangersIgnored() {
        let all = links([link("l1", "builds_on", from: end("a", "A"), to: end("b", "B"))])
        XCTAssertTrue(RelatedWork.groups(links: all, selfID: "z").isEmpty)
        XCTAssertTrue(RelatedWork.groups(links: [], selfID: "a").isEmpty)
    }

    func testSuggestedRowsComeFirstThenByTitle() {
        let all = links([
            link("l1", "related_to", from: end("a", "A"), to: end("b", "Beta")),
            link("l2", "related_to", from: end("a", "A"), to: end("c", "alpha")),
            link("l3", "related_to", from: end("a", "A"), to: end("d", "Zulu"), suggested: true),
        ])
        let rows = RelatedWork.groups(links: all, selfID: "a")[0].rows
        XCTAssertEqual(rows.map(\.item.title), ["Zulu", "alpha", "Beta"])
        XCTAssertEqual(rows.map(\.suggested), [true, false, false])
    }

    // MARK: Requests

    func testRequestPaths() {
        XCTAssertEqual(LinkRequests.list(item: "w1"), "/v1/links?item=w1")
        XCTAssertEqual(LinkRequests.list(item: "a&b=c d"), "/v1/links?item=a%26b%3Dc%20d")
        XCTAssertEqual(LinkRequests.create, "/v1/links")
        XCTAssertEqual(LinkRequests.confirm("l1"), "/v1/links/l1/confirm")
        XCTAssertEqual(LinkRequests.remove("l1"), "/v1/links/l1")
        XCTAssertEqual(LinkRequests.remove("a/b"), "/v1/links/a%2Fb")
    }

    func testCreateBody() {
        XCTAssertEqual(LinkRequests.body(from: "a", to: "b", buildsOn: true) as? [String: String],
                       ["from": "a", "to": "b", "kind": "builds_on"])
        XCTAssertEqual(LinkRequests.body(from: "a", to: "b", buildsOn: false)["kind"] as? String, "related_to")
    }

    // MARK: State

    func testARefusedActionKeepsItsMessageThroughTheReload() {
        var state = RelatedState()
        state.begin()
        state.refused("these two are already linked")
        state.loaded(links([link("l1", "related_to", from: end("a", "A"), to: end("b", "B"))]))
        XCTAssertEqual(state.error, "these two are already linked")
        XCTAssertEqual(state.links.map(\.id), ["l1"])
    }

    func testTheNextActionClearsTheMessage() {
        var state = RelatedState()
        state.refused("no")
        state.begin()
        XCTAssertEqual(state.error, "")
    }

    func testAFailedLoadIsClearedByTheNextGoodLoad() {
        var state = RelatedState()
        state.loadFailed("daemon down")
        state.loaded([])
        XCTAssertEqual(state.error, "")
    }

    func testAFailedLoadShowsItsMessage() {
        var state = RelatedState()
        state.loadFailed("daemon down")
        XCTAssertEqual(state.error, "daemon down")
    }

    // MARK: Which items can be linked

    func testLinkableSessions() {
        XCTAssertTrue(RelatedWork.isLinkable(role: "", workID: ""))
        XCTAssertTrue(RelatedWork.isLinkable(role: "quick", workID: ""))
        for role in ["manager", "worker", "reviewer"] {
            XCTAssertFalse(RelatedWork.isLinkable(role: role, workID: ""), role)
        }
        XCTAssertFalse(RelatedWork.isLinkable(role: "", workID: "w1"))
    }

    func testChoicesAreTheProjectsCommissionsAndErrandsOnly() {
        let commissions = [CommissionPick(id: "w1", title: "Themes", repo: "web"),
                           CommissionPick(id: "w2", title: "Self", repo: "web"),
                           CommissionPick(id: "w3", title: "Elsewhere", repo: "api")]
        let sessions = [SessionPick(id: "s1", name: "Fix typo", repo: "web", role: "", workID: ""),
                        SessionPick(id: "s2", name: "Planner", repo: "web", role: "manager", workID: "w1"),
                        SessionPick(id: "s3", name: "Worker", repo: "web", role: "worker", workID: ""),
                        SessionPick(id: "s4", name: "Other project", repo: "api", role: "", workID: ""),
                        SessionPick(id: "s5", name: "Spawned", repo: "web", role: "", workID: "w1")]
        let out = RelatedWork.choices(itemID: "w2", repo: "web", commissions: commissions, sessions: sessions)
        XCTAssertEqual(out.map(\.id), ["w1", "s1"])
        XCTAssertEqual(out.map(\.title), ["Commission: Themes", "Errand: Fix typo"])
        XCTAssertEqual(RelatedWork.choices(itemID: "w2", repo: "web", commissions: commissions, sessions: sessions), out)
    }

    func testAnErrandIsNotOfferedToItself() {
        let sessions = [SessionPick(id: "s1", name: "A", repo: "web", role: "", workID: ""),
                        SessionPick(id: "s2", name: "B", repo: "web", role: "", workID: "")]
        XCTAssertEqual(RelatedWork.choices(itemID: "s1", repo: "web", commissions: [], sessions: sessions).map(\.id), ["s2"])
    }
}
