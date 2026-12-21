import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class ChatModelTests: XCTestCase {
    private var transport: StubTransport!
    private var model: ChatModel!

    static let snapshot: JSON = [
        "epoch": "e1", "seq": 4, "status": "working",
        "messages": [["id": "m1", "role": "user", "parts": [["type": "text", "text": "Fix the footer"]]]],
        "permissions": [
            ["id": "p1", "tool": "Bash", "summary": "npm test"],
            ["id": "p2", "tool": "AskUserQuestion", "questions": [["question": "Which colour?", "options": [["label": "Blue"]]]]],
        ],
    ]

    override func setUp() async throws {
        transport = StubTransport()
        transport.answer("GET", "/v1/sessions/s1/chat", Self.snapshot)
        model = ChatModel(sessionID: "s1", connection: connection(transport))
        await model.load()
    }

    func testItLoadsTheNewestMessagesAndWhatTheAgentAsks() {
        XCTAssertEqual(transport.requests.map(\.path), ["/v1/sessions/s1/chat?limit=\(ChatState.initialLimit)"])
        XCTAssertEqual(model.state.messages.map(\.text), ["Fix the footer"])
        XCTAssertEqual(model.state.permissions.map(\.id), ["p1", "p2"])
        XCTAssertTrue(model.state.working)
    }

    func testSendingPostsTheTrimmedDraftAndClearsIt() async {
        model.draft = "   "
        await model.send()
        XCTAssertTrue(transport.posts.isEmpty, "nothing to send")

        model.draft = "  Also the header \n"
        await model.send()
        XCTAssertEqual(transport.posts, [.init(method: "POST", path: "/v1/sessions/s1/chat/send", body: #"{"text":"Also the header"}"#)])
        XCTAssertEqual(model.draft, "")
    }

    func testAFailedSendKeepsTheDraft() async {
        transport.fail("POST", "/v1/sessions/s1/chat/send", DaemonError.http(409, "the session has ended", Data()))
        model.draft = "Hello"
        await model.send()
        XCTAssertEqual(model.draft, "Hello")
        XCTAssertEqual(model.error, "the session has ended")
    }

    func testInterruptPostsAnEmptyBody() async {
        await model.interrupt()
        XCTAssertEqual(transport.posts, [.init(method: "POST", path: "/v1/sessions/s1/chat/interrupt", body: "{}")])
    }

    func testAllowingOrDenyingAStepPostsThePermission() async {
        let step = model.state.permissions[0]
        await model.reply(step, allow: true)
        await model.reply(step, allow: false)
        XCTAssertEqual(transport.posts, [
            .init(method: "POST", path: "/v1/sessions/s1/chat/permission", body: #"{"allow":true,"id":"p1"}"#),
            .init(method: "POST", path: "/v1/sessions/s1/chat/permission", body: #"{"allow":false,"id":"p1"}"#),
        ])
    }

    func testAnsweringTheAgentsQuestionPostsTheAnswers() async {
        let ask = model.state.permissions[1]
        var answers = ChatAnswers()
        answers.write(ask.questions[0], "Green, please")
        await model.reply(ask, answers: answers)
        XCTAssertEqual(transport.posts, [.init(method: "POST", path: "/v1/sessions/s1/chat/permission",
                                               body: #"{"answers":{"Which colour?":"Green, please"},"id":"p2"}"#)])
    }

    func testChatEventsForThisSessionApplyAndAGapFetchesAgain() async {
        let message: JSON = ["id": "m2", "role": "assistant", "parts": [["type": "text", "text": "On it"]]]
        model.receive(MacEvent(Events.event("chat", ["session": "other", "epoch": "e1", "seq": 5, "type": "message", "message": message]))!)
        XCTAssertEqual(model.state.messages.count, 1, "another session's change is ignored")

        model.receive(MacEvent(Events.event("chat", ["session": "s1", "epoch": "e1", "seq": 5, "type": "message", "message": message]))!)
        XCTAssertEqual(model.state.messages.map(\.text), ["Fix the footer", "On it"])
        XCTAssertNil(model.reloader.running)

        model.receive(MacEvent(Events.event("chat", ["session": "s1", "epoch": "e1", "seq": 9, "type": "status", "status": "idle"]))!)
        await model.reloader.running?.value
        XCTAssertEqual(transport.requests.filter { $0.method == "GET" }.count, 2, "a skipped change fetches the thread again")
    }
}
