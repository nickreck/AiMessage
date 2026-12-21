import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class HomeModelTests: XCTestCase {
    private func work(_ id: String, needs: Int = 0, phase: String = "implementing", closed: Bool = false) -> JSON {
        ["id": id, "title": "Job \(id)", "repo": "shop", "phase": phase, "needs_you": needs, "closed": closed]
    }

    private func session(_ id: String, status: String, work: String = "", exited: Bool = false, prompted: String = "") -> JSON {
        ["id": id, "name": "Errand \(id)", "repo": "shop", "status": status, "mode": "chat", "work_id": work,
         "exited": exited, "last_prompt_at": prompted]
    }

    func testNeedsYouComesFirstThenCommissionsThenErrands() {
        let works = [work("w1"), work("w2", needs: 2), work("w3", needs: 1, phase: "cancelled"), work("w4", needs: 1)]
            .compactMap(WorkItem.init)
        let sessions = [
            session("s1", status: "waiting", prompted: "2026-12-21T09:00:00Z"),
            session("s2", status: "approval"),
            session("s3", status: "approval", work: "w1"),
            session("s4", status: "finished", exited: true),
            session("s5", status: "working", prompted: "2026-12-21T08:00:00Z"),
        ].compactMap(MobileSession.init)

        let sections = HomeSections(works: works, sessions: sessions)
        XCTAssertEqual(sections.needsYou.map(\.id), ["w:w2", "w:w4", "s:s2"])
        XCTAssertEqual(sections.commissions.map(\.id), ["w1", "w3"], "a cancelled commission waits on nobody")
        XCTAssertEqual(sections.errands.map(\.id), ["s1", "s5", "s4"],
                       "a commission's own sessions show on its page; waiting, then working, then finished")
        XCTAssertFalse(sections.isEmpty)
        XCTAssertTrue(HomeSections(works: [], sessions: []).isEmpty)
    }

    func testAnErrandReadsItsStatusInPlainWords() throws {
        let errand = try XCTUnwrap(MobileSession(session("s1", status: "approval")))
        XCTAssertEqual(errand.statusText, "Needs approval")
        XCTAssertTrue(errand.isChat)
        XCTAssertTrue(errand.needsYou)
        let done = try XCTUnwrap(MobileSession(session("s2", status: "approval", exited: true)))
        XCTAssertEqual(done.statusText, "Finished")
        XCTAssertFalse(done.needsYou)
        XCTAssertNil(MobileSession(["name": "no id"]))
    }

    func testReloadListsTheMacsCommissionsAndErrands() async {
        let transport = StubTransport()
        transport.answer("GET", "/v1/work", ["work": [work("w1", needs: 1)]])
        transport.answer("GET", "/v1/sessions", ["sessions": [session("s1", status: "working")]])
        let home = HomeModel(connection: connection(transport))
        XCTAssertFalse(home.loaded)
        await home.reload()
        XCTAssertTrue(home.loaded)
        XCTAssertNil(home.error)
        XCTAssertEqual(home.sections.needsYou.map(\.id), ["w:w1"])
        XCTAssertEqual(home.sections.errands.map(\.id), ["s1"])
        XCTAssertEqual(transport.requests.map(\.path), ["/v1/work", "/v1/sessions"])
    }

    func testAFailedReloadKeepsWhatWasShownAndSaysWhy() async {
        let transport = StubTransport()
        transport.answer("GET", "/v1/work", ["work": [work("w1")]])
        let home = HomeModel(connection: connection(transport))
        await home.reload()
        transport.fail("GET", "/v1/sessions", RemoteError.unreachable("offline"))
        await home.reload()
        XCTAssertEqual(home.error, "Can't reach your Mac.")
        XCTAssertEqual(home.sections.commissions.map(\.id), ["w1"])
    }

    func testWorkAndSessionEventsReloadAndChatEventsDoNot() async throws {
        let transport = StubTransport(scripts: [.init(events: [Events.event("chat", ["session": "s1"]), Events.event("work", ["id": "w1"])])])
        let connection = connection(transport, wait: WaitRecorder(stopAt: 1))
        let home = HomeModel(connection: connection)
        await connection.listen()
        await home.reloader.running?.value
        XCTAssertEqual(transport.requests.map(\.path), ["/v1/work", "/v1/sessions"])
    }
}
