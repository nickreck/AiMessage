import Foundation
import XCTest
@testable import AgentKit

/// Who is looking at synced items: the daemon's list, the lookups, the words and faces shown, and the viewing report.
@MainActor
final class CloudPresenceTests: XCTestCase {
    /// A viewer as the daemon sends it (CloudViewer has no initialiser of its own).
    private static func viewer(_ login: String, kind: String = "session", id: String = "s1", repo: String = "octo/app",
                               active: Bool = false, device: String? = nil) -> CloudViewer {
        var json: JSON = ["repo": repo, "login": login, "machine_id": "m-\(login)", "kind": kind, "id": id, "active": active]
        if let device { json["device"] = device }
        return try! JSONDecoder().decode(CloudViewer.self, from: JSONSerialization.data(withJSONObject: json))
    }

    private static func item(kind: CloudTeammateItem.Kind, id: String, repo: String = "octo/app") -> CloudTeammateItem {
        CloudTeammateItem(repo: CloudRepo(repo)!, project: "app", recordID: id, kind: kind, login: "ana", title: "Work",
                          phase: "", sessionStatus: "", updatedAt: nil, waiting: 0, questions: 0, closed: false, paused: false,
                          pieces: nil, prState: "")
    }

    private static let presenceJSON = """
    {"viewers":[
      {"repo":"octo/app","login":"alice","machine_id":"m-a","kind":"session","id":"s1","active":true,"since":"2026-12-22T10:00:00Z"},
      {"repo":"octo/app","login":"bob","machine_id":"m-b","kind":"work","id":"w1","active":false,"since":"2026-12-22T10:01:00.5+01:00"}
    ]}
    """

    // MARK: Decoding

    func testViewerDecodesLenientlyFromTheDaemonFields() throws {
        let full = try JSONDecoder().decode(CloudViewer.self, from: Data("""
        {"repo":"octo/app","login":"alice","machine_id":"m-a","kind":"session","id":"s1","active":true,"since":"2026-12-22T10:00:00Z"}
        """.utf8))
        XCTAssertEqual(full.login, "alice")
        XCTAssertEqual(full.machineID, "m-a")
        XCTAssertTrue(full.active)
        XCTAssertNotNil(full.since)

        let sparse = try JSONDecoder().decode(CloudViewer.self, from: Data(#"{"login":"bob"}"#.utf8))
        XCTAssertEqual(sparse.login, "bob")
        XCTAssertEqual(sparse.id, "")
        XCTAssertFalse(sparse.active)
        XCTAssertNil(sparse.since)
        XCTAssertEqual(sparse.device, .mac, "a Mac reports no device")
    }

    func testViewerReadsItsDeviceAndAnUnknownOneIsAMac() {
        XCTAssertEqual(Self.viewer("ana", device: "phone").device, .phone)
        XCTAssertEqual(Self.viewer("ana", device: "mac").device, .mac)
        XCTAssertEqual(Self.viewer("ana", device: "watch").device, .mac)
    }

    func testViewerRefusesAFieldOfTheWrongType() {
        XCTAssertThrowsError(try JSONDecoder().decode(CloudViewer.self, from: Data(#"{"active":"yes"}"#.utf8)))
    }

    // MARK: Loading

    func testLoadReadsTheViewersOfTheDaemon() async {
        let daemon = StubDaemon()
        daemon.answer("GET", CloudSyncPaths.presence, Self.presenceJSON)
        let viewers = await CloudPresence.load(daemon)
        XCTAssertEqual(viewers.map(\.login), ["alice", "bob"])
        XCTAssertEqual(daemon.calls.map(\.path), [CloudSyncPaths.presence])
    }

    func testLoadIsEmptyWhenCloudSyncIsNotRunning() async {
        let daemon = StubDaemon()
        daemon.fail("GET", CloudSyncPaths.presence, status: 503, error: "cloud sync is not running")
        let viewers = await CloudPresence.load(daemon)
        XCTAssertEqual(viewers, [])
    }

    func testLoadIsEmptyWhenTheAnswerCannotBeRead() async {
        let daemon = StubDaemon()
        daemon.answer("GET", CloudSyncPaths.presence, #"{"viewers":[{"active":"yes"}]}"#)
        let viewers = await CloudPresence.load(daemon)
        XCTAssertEqual(viewers, [])
    }

    // MARK: Lookups

    func testOwnSessionAndWorkLookupsMatchKindAndID() {
        let all = [
            Self.viewer("alice", kind: "session", id: "s1"),
            Self.viewer("bob", kind: "work", id: "s1"),
            Self.viewer("carol", kind: "work", id: "w1"),
        ]
        XCTAssertEqual(all.viewers(sessionID: "s1").map(\.login), ["alice"])
        XCTAssertEqual(all.viewers(workID: "s1").map(\.login), ["bob"])
        XCTAssertEqual(all.viewers(workID: "w1").map(\.login), ["carol"])
        XCTAssertEqual(all.viewers(sessionID: "missing"), [])
    }

    func testTeammateLookupMatchesRepoKindAndRecordID() {
        let all = [
            Self.viewer("alice", kind: "work", id: "w9", repo: "octo/app"),
            Self.viewer("bob", kind: "work", id: "w9", repo: "octo/site"),
            Self.viewer("carol", kind: "session", id: "w9", repo: "octo/app"),
        ]
        XCTAssertEqual(all.viewers(of: Self.item(kind: .commission, id: "w9")).map(\.login), ["alice"])
        XCTAssertEqual(all.viewers(of: Self.item(kind: .errand, id: "w9")).map(\.login), ["carol"])
        XCTAssertEqual(all.viewers(of: Self.item(kind: .commission, id: "w9", repo: "octo/site")).map(\.login), ["bob"])
    }

    // MARK: Words and faces

    func testLabelSaysWatchingActiveOrMineAndOnWhichDevice() {
        XCTAssertEqual(CloudPresence.label(Self.viewer("alice"), me: "ana"), "alice is watching on a Mac")
        XCTAssertEqual(CloudPresence.label(Self.viewer("alice", device: "phone"), me: "ana"), "alice is watching on a phone")
        XCTAssertEqual(CloudPresence.label(Self.viewer("bob", active: true), me: "ana"), "bob is active now on a Mac")
        XCTAssertEqual(CloudPresence.label(Self.viewer("bob", active: true, device: "phone"), me: "ana"), "bob is active now on a phone")
        XCTAssertEqual(CloudPresence.label(Self.viewer("Ana", active: true), me: "ana"), "You, on another Mac")
        XCTAssertEqual(CloudPresence.label(Self.viewer("Ana", device: "phone"), me: "ana"), "You, on your phone")
    }

    func testTheBadgeIsALaptopOrAnIPhone() {
        XCTAssertEqual(CloudPresence.symbol(for: Self.viewer("ana")), "laptopcomputer")
        XCTAssertEqual(CloudPresence.symbol(for: Self.viewer("ana", device: "phone")), "iphone")
    }

    func testLabelIsNeverMineWhenSignedOut() {
        XCTAssertEqual(CloudPresence.label(Self.viewer("", active: false), me: ""), "Someone is watching on a Mac")
    }

    func testFacesShowActivePeopleFirstAndCountTheRest() {
        let viewers = [
            Self.viewer("dana"), Self.viewer("cy", active: true), Self.viewer("ann"), Self.viewer("bo"), Self.viewer("eve", active: true),
        ]
        let faces = CloudPresence.faces(viewers)
        XCTAssertEqual(faces.shown.map(\.login), ["cy", "eve", "ann"])
        XCTAssertEqual(faces.more, 2)
        XCTAssertEqual(CloudPresence.faces([Self.viewer("ann")]).more, 0)
    }

    func testTintIsStableAcrossLetterCase() {
        XCTAssertEqual(CloudPresence.tint(login: "Alice"), CloudPresence.tint(login: "alice"))
        XCTAssertGreaterThanOrEqual(CloudPresence.tint(login: "alice"), 0)
    }

    // MARK: Events and the viewing report

    func testCloudEventSaysWhenPresenceChanged() {
        XCTAssertTrue(CloudEvent(["repo": "octo/app", "presence": "changed"]).presence)
        XCTAssertFalse(CloudEvent(["repo": "octo/app", "kind": "work", "id": "w1"]).presence)
        XCTAssertFalse(CloudEvent(["repo": "octo/app", "presence": "gone"]).presence)
    }

    func testViewingReportIsNothingWhenNothingIsOnScreen() {
        XCTAssertNil(ViewingReport.body(ids: [], workIDs: [], cloud: []))
    }

    func testViewingReportSendsTheTeammatePageAloneToo() throws {
        let body = try XCTUnwrap(ViewingReport.body(ids: [], workIDs: [], cloud: [Self.item(kind: .commission, id: "w9")]))
        XCTAssertEqual(body["ids"] as? [String], [])
        XCTAssertNil(body["work_ids"])
        let cloud = try XCTUnwrap(body["cloud"] as? [JSON])
        XCTAssertEqual(cloud.count, 1)
        XCTAssertEqual(cloud[0].str("repo"), "octo/app")
        XCTAssertEqual(cloud[0].str("kind"), "work")
        XCTAssertEqual(cloud[0].str("id"), "w9")
    }

    func testViewingReportKeepsSessionsWorksAndErrandsApart() throws {
        let body = try XCTUnwrap(ViewingReport.body(ids: ["s1"], workIDs: ["w1"],
                                                    cloud: [Self.item(kind: .errand, id: "s7")]))
        XCTAssertEqual(body["ids"] as? [String], ["s1"])
        XCTAssertEqual(body["work_ids"] as? [String], ["w1"])
        XCTAssertEqual((body["cloud"] as? [JSON])?.first?.str("kind"), "session")
    }

    // MARK: What an event reloads

    func testAReconnectReadsEverything() {
        XCTAssertEqual(CloudReload(nil), CloudReload(viewers: true, mirror: true))
    }

    func testAPresenceChangeReadsOnlyWhoIsLooking() {
        XCTAssertEqual(CloudReload(CloudEvent(["repo": "octo/app", "presence": "changed"])), CloudReload(viewers: true, mirror: false))
    }

    func testARecordReadsOnlyTheMirror() {
        XCTAssertEqual(CloudReload(CloudEvent(["repo": "octo/app", "kind": "work", "id": "w1"])), CloudReload(viewers: false, mirror: true))
    }

    func testACommandResultReadsOnlyTheMirror() {
        XCTAssertEqual(CloudReload(CloudEvent(["repo": "octo/app", "command": "c1", "status": "done"])),
                       CloudReload(viewers: false, mirror: true))
    }

    func testAStatusChangeReadsBoth() {
        XCTAssertEqual(CloudReload(CloudEvent(["status": "signed-out"])), CloudReload(viewers: true, mirror: true))
    }

    // MARK: Rows

    private static func row(_ id: String) -> NavEntry {
        NavEntry(id: id, title: "", subtitle: "", status: "", needsYou: 0, isFinished: false)
    }

    func testATeammateRowShowsItsOwnViewersOnly() {
        let item = Self.item(kind: .commission, id: "w9")
        let all = [
            Self.viewer("alice", kind: "work", id: "w9"),
            Self.viewer("bob", kind: "work", id: "w9", repo: "octo/site"),
            Self.viewer("carol", kind: "session", id: "w9"),
            Self.viewer("dana", kind: "work", id: "w1"),
        ]
        let shown = all.viewers(of: Self.row(item.id), teammate: { $0 == item.id ? item : nil })
        XCTAssertEqual(shown.map(\.login), ["alice"])
    }

    func testAWorkRowShowsItsCommissionsViewersOnly() {
        let all = [
            Self.viewer("alice", kind: "work", id: "w1"),
            Self.viewer("bob", kind: "session", id: "w1"),
            Self.viewer("carol", kind: "work", id: "w2"),
        ]
        XCTAssertEqual(all.viewers(of: Self.row("w:w1"), teammate: { _ in nil }).map(\.login), ["alice"])
    }

    func testASessionRowShowsItsSessionsViewersOnly() {
        let all = [
            Self.viewer("alice", kind: "session", id: "s1"),
            Self.viewer("bob", kind: "work", id: "s1"),
            Self.viewer("carol", kind: "session", id: "s2"),
        ]
        XCTAssertEqual(all.viewers(of: Self.row("s1"), teammate: { _ in nil }).map(\.login), ["alice"])
    }

    // MARK: The "+N" words

    func testMoreWordsAgreeWithTheCount() {
        XCTAssertEqual(CloudPresence.moreWords(0), "")
        XCTAssertEqual(CloudPresence.moreWords(1), "1 more person is looking")
        XCTAssertEqual(CloudPresence.moreWords(2), "2 more people are looking")
        XCTAssertEqual(CloudPresence.moreWords(5), "5 more people are looking")
    }
}
