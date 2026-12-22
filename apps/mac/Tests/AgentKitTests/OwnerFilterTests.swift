import XCTest
@testable import AgentKit

final class OwnerFilterTests: XCTestCase {
    private func entry(_ id: String, owner: String = "") -> NavEntry {
        NavEntry(id: id, title: id, subtitle: "", status: "", needsYou: 0, isFinished: false, owner: owner)
    }

    func testMineIsLocalAndMyOtherMacInAnyCase() {
        let local = entry("a"), other = entry("b", owner: "Alice"), bob = entry("c", owner: "bob")
        XCTAssertTrue(NavOwnerFilter.mine.matches(local, me: "alice"))
        XCTAssertTrue(NavOwnerFilter.mine.matches(other, me: "alice"))
        XCTAssertFalse(NavOwnerFilter.mine.matches(bob, me: "alice"))
        XCTAssertFalse(NavOwnerFilter.others.matches(local, me: "alice"))
        XCTAssertFalse(NavOwnerFilter.others.matches(other, me: "alice"))
        XCTAssertTrue(NavOwnerFilter.others.matches(bob, me: "alice"))
        XCTAssertTrue(NavOwnerFilter.all.matches(bob, me: "alice"))
    }

    func testSignedOutOnlyLocalIsMine() {
        XCTAssertTrue(NavOwnerFilter.mine.matches(entry("a"), me: ""))
        XCTAssertTrue(NavOwnerFilter.others.matches(entry("b", owner: "bob"), me: ""))
    }

    func testCountsAndPeople() {
        let list = [entry("a"), entry("b", owner: "ALICE"), entry("c", owner: "carol"), entry("d", owner: "bob"), entry("e", owner: "carol")]
        let counts = NavList.ownerCounts(list, me: "alice")
        XCTAssertEqual(counts[.all], 5)
        XCTAssertEqual(counts[.mine], 2)
        XCTAssertEqual(counts[.others], 3)
        let people = NavList.people(list, me: "alice")
        XCTAssertEqual(people.map(\.login), ["bob", "carol"])
        XCTAssertEqual(people.map(\.count), [1, 2])
        XCTAssertTrue(NavList.people([entry("a")], me: "alice").isEmpty)
    }

    func testTeammateEntryCarriesTheLogin() {
        let item = CloudTeammateItem(repo: CloudRepo("o/r")!, project: "r", recordID: "w1", kind: .commission, login: "bob",
                                     title: "T", status: "", phase: "build", sessionStatus: "", updatedAt: nil)
        XCTAssertEqual(CloudTeammates.entry(item, projectTitle: "R").owner, "bob")
    }
}
