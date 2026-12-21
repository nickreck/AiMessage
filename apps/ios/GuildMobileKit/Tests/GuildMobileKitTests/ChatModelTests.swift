import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class ChatModelTests: XCTestCase {
    private var rig: Rig!
    private var home: HomeModel!
    private var model: ChatModel!

    override func setUp() async throws {
        rig = Rig(self)
        home = await rig.loadedHome(records: [
            Samples.session("s1", seq: 1, name: "Fix the footer"),
            Samples.chat("s1", 1, seq: 2, parts: [["type": "text", "text": "On it."], ["type": "attachment", "name": "shot.png"]]),
            Samples.chat("s1", 0, seq: 3, role: "user", parts: [["type": "text", "text": "Fix the footer"]]),
            Samples.chat("s2", 0, seq: 4, parts: [["type": "text", "text": "another errand"]]),
        ])
        model = ChatModel(repo: Samples.shop, sessionID: "s1", home: home)
    }

    func testItShowsTheSessionsMessagesInOrder() {
        XCTAssertEqual(model.name, "Fix the footer")
        XCTAssertEqual(model.statusText, "Working")
        XCTAssertEqual(model.messages.map(\.index), [0, 1])
        XCTAssertEqual(model.messages[1].parts, [.text("On it."), .attachment(name: "shot.png")])
        XCTAssertTrue(model.canSend)
        XCTAssertFalse(model.waitsForPermission)
    }

    func testNewAndDeletedMessagesArriveByTheFeed() async throws {
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.chat("s1", 2, seq: 5, parts: [["type": "text", "text": "Done."]]).record))
        await eventually("the new message") { self.model.messages.count == 3 }
        feed.continuation.yield(.record(Samples.record("chat", "s1/1", seq: 6, body: nil).record))
        await eventually("the deleted message goes") { self.model.messages.map(\.index) == [0, 2] }
    }

    func testASessionMadePrivateIsNoLongerShown() async throws {
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.record("session", "s1", seq: 5, body: nil).record))
        await eventually("gone") { self.model.session == nil }
        XCTAssertFalse(model.canSend)
        XCTAssertEqual(model.name, "Errand")
    }

    func testAStepWaitingForPermissionIsAnsweredOnTheMac() async throws {
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.session("s1", seq: 5, status: "approval").record))
        await eventually("waiting") { self.model.waitsForPermission }
    }

    func testSendingPostsTheMessageAndClearsTheDraft() async throws {
        model.draft = "  Make it blue \n"
        await model.send()
        let sent = try XCTUnwrap(rig.cloud.sent.first)
        XCTAssertEqual(sent.action, .chatSend(text: "Make it blue"))
        XCTAssertEqual(sent.target, "s1")
        XCTAssertEqual(sent.repo, Samples.shop)
        XCTAssertFalse(sent.idemKey.isEmpty)
        XCTAssertEqual(model.draft, "")
        XCTAssertEqual(model.lastCommand?.title, "Message to Fix the footer")
        XCTAssertNil(model.error)

        await model.send()
        XCTAssertEqual(rig.cloud.sent.count, 1, "an empty draft is not sent")
    }

    func testADoubleTapSendsOneMessage() async {
        model.draft = "Make it blue"
        rig.cloud.holdSends()
        let first = Task { await self.model.send() }
        let second = Task { await self.model.send() }
        await eventually("both taps reach the cloud") { self.rig.cloud.sent.count == 2 }
        rig.cloud.releaseSends()
        _ = await (first.value, second.value)
        XCTAssertEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey)
        XCTAssertEqual(home.sent.count, 1)
        XCTAssertEqual(model.draft, "")
    }

    func testTheSameWordsSentAgainLaterAreANewMessage() async throws {
        model.draft = "yes"
        await model.send()
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish(try XCTUnwrap(model.lastCommand).id, .done)))
        await eventually("done") { self.model.lastCommand?.status == .done }
        model.draft = "yes"
        await model.send()
        XCTAssertNotEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey)
    }

    func testAFailedSendKeepsTheDraftAndSaysWhy() async {
        rig.cloud.failNextSend(CloudError.notOwner("another Mac"))
        model.draft = "Make it blue"
        await model.send()
        XCTAssertEqual(model.error, "Another Mac runs this item.")
        XCTAssertEqual(model.draft, "Make it blue")
        XCTAssertFalse(model.sending)
    }

    func testAFinishedErrandTakesNoMessages() async throws {
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.session("s1", seq: 5, status: "finished").record))
        await eventually("finished") { !self.model.canSend }
        model.draft = "more"
        await model.send()
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }
}
