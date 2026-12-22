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
                                     title: "T", phase: "build", sessionStatus: "", updatedAt: nil, waiting: 0, questions: 0,
                                     closed: false, paused: false, pieces: nil, prState: "")
        XCTAssertEqual(CloudTeammates.entry(item, projectTitle: "R").owner, "bob")
    }

    func testPersonFilter() {
        let bob = entry("b", owner: "bob"), local = entry("a")
        func match(_ e: NavEntry, _ owner: NavOwnerFilter, _ person: String) -> Bool {
            NavList.matchesOwner(e, owner: owner, person: person, me: "alice")
        }
        XCTAssertTrue(match(bob, .others, "bob"))
        XCTAssertTrue(match(bob, .others, "BOB"))
        XCTAssertFalse(match(bob, .others, "carol"))
        XCTAssertFalse(match(local, .others, "bob"))
        XCTAssertTrue(match(bob, .others, ""))
        XCTAssertFalse(match(bob, .mine, ""))
    }

    func testPeopleAreGroupedIgnoringCase() {
        let list = [entry("a", owner: "Bob"), entry("b", owner: "bob"), entry("c", owner: "Amy")]
        let people = NavList.people(list, me: "alice")
        XCTAssertEqual(people.map(\.login), ["Amy", "Bob"])
        XCTAssertEqual(people.map(\.count), [1, 2])
    }

    func testControlsCountIgnoringTheirOwnFilter() {
        let list = [entry("a"), entry("b", owner: "bob"), entry("c", owner: "carol"), entry("d", owner: "carol")]
        let others = NavList.ownerControls(list, owner: .others, me: "alice")
        XCTAssertEqual(others.counts[.all], 4)
        XCTAssertEqual(others.counts[.mine], 1)
        XCTAssertEqual(others.counts[.others], 3)
        XCTAssertEqual(others.people.map(\.login), ["bob", "carol"])
        XCTAssertTrue(NavList.ownerControls(list, owner: .mine, me: "alice").people.isEmpty)
    }

    func testSignedOutPutsEveryTeammateUnderOthers() {
        let list = [entry("a"), entry("b", owner: "bob")]
        let counts = NavList.ownerControls(list, owner: .all, me: "").counts
        XCTAssertEqual(counts[.mine], 1)
        XCTAssertEqual(counts[.others], 1)
    }

    func testSignedInLogin() async {
        let daemon = StubDaemon()
        daemon.answer("GET", CloudSyncPaths.status, #"{"url":"https://c","signed_in":true,"login":"octo","machine_name":"M","repos":[]}"#)
        var login = await CloudTeammates.signedInLogin(daemon: daemon)
        XCTAssertEqual(login, "octo")
        let out = StubDaemon()
        out.answer("GET", CloudSyncPaths.status, #"{"url":"https://c","signed_in":false,"machine_name":"M","repos":[]}"#)
        login = await CloudTeammates.signedInLogin(daemon: out)
        XCTAssertEqual(login, "")
        let off = StubDaemon()
        off.fail("GET", CloudSyncPaths.status, status: 503, error: "cloud sync is not running")
        login = await CloudTeammates.signedInLogin(daemon: off)
        XCTAssertEqual(login, "")
        login = await CloudTeammates.signedInLogin(daemon: StubDaemon())
        XCTAssertNil(login)
    }
}
