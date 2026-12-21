import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class MacConnectionTests: XCTestCase {
    private var refusals: [RemoteAuthPart] = []

    override func setUp() async throws { refusals = [] }

    private func follow(_ transport: StubTransport, _ wait: WaitRecorder) -> MacConnection {
        let connection = connection(transport, wait: wait)
        connection.onRefused = { [unowned self] in refusals.append($0) }
        return connection
    }

    func testReopeningAnEndedStreamBacksOffUpToACapAndStartsOverAfterAnEvent() async {
        let empty = StubTransport.Script(events: [])
        let transport = StubTransport(scripts: Array(repeating: empty, count: 7) + [.init(events: [Events.hello]), empty])
        let wait = WaitRecorder(stopAt: 9)
        let connection = follow(transport, wait)
        await connection.listen()

        XCTAssertEqual(wait.waits, [1, 2, 4, 8, 16, 30, 30, 1, 2].map { Duration.seconds($0) })
        XCTAssertEqual(transport.streamsOpened, 9)
        XCTAssertEqual(connection.state, .reconnecting)
        XCTAssertTrue(refusals.isEmpty)
    }

    func testADropShowsReconnectingAndTheNextEventShowsConnected() async {
        let transport = StubTransport(scripts: [.init(events: [Events.hello, Events.disconnected])])
        let wait = WaitRecorder(stopAt: 1)
        let connection = follow(transport, wait)
        let receiver = Receiver()
        connection.register(receiver)
        XCTAssertEqual(connection.state, .connecting)
        XCTAssertEqual(connection.state.banner, "Connecting to your Mac…")
        await connection.listen()
        XCTAssertEqual(receiver.types, ["hello"], "the transport's own events are not passed on")
        XCTAssertEqual(connection.state.banner, "Reconnecting to your Mac…")
    }

    func testARefusalEndsTheStreamWithoutWaitingOrReopening() async {
        for part in [RemoteAuthPart.github, .device] {
            refusals = []
            let transport = StubTransport(scripts: [.init(events: [Events.hello, Events.refused(part), Events.hello])])
            let wait = WaitRecorder()
            let connection = follow(transport, wait)
            let receiver = Receiver()
            connection.register(receiver)
            await connection.listen()
            XCTAssertEqual(refusals, [part])
            XCTAssertEqual(receiver.types, ["hello"], "nothing after the refusal is read")
            XCTAssertTrue(wait.waits.isEmpty)
            XCTAssertEqual(transport.streamsOpened, 1)

            connection.start()
            XCTAssertNil(connection.listener, "a refused connection never starts again")
            connection.reconnect()
            XCTAssertEqual(transport.streamsOpened, 1)
        }
    }

    func testACantReachGitHubEventShowsUntilTheNextEvent() async {
        let transport = StubTransport(scripts: [.init(events: [Events.githubUnreachable], ends: false)])
        let connection = follow(transport, WaitRecorder())
        connection.start()
        await eventually("the 503") { connection.state == .githubUnreachable }
        XCTAssertEqual(connection.state.banner, "Your Mac can't reach GitHub right now.")
        XCTAssertTrue(refusals.isEmpty, "a 503 keeps both sign-ins")
        connection.stop()
    }

    func testReconnectOpensANewStreamAtOnceAndForgetsTheBackoff() async {
        let transport = StubTransport()
        let wait = WaitRecorder()
        let connection = follow(transport, wait)
        connection.start()
        await eventually("the first stream") { transport.streamsOpened == 1 }
        connection.reconnect()
        await eventually("the second stream") { transport.streamsOpened == 2 }
        XCTAssertTrue(wait.waits.isEmpty, "a reconnect does not wait")
        XCTAssertEqual(connection.state, .connecting)
        connection.stop()
    }

    func testFailedRequestsAreExplainedInPlainWords() {
        let connection = follow(StubTransport(), WaitRecorder())
        XCTAssertEqual(connection.explain(DaemonError.http(404, "no such work item", Data())), "no such work item")
        XCTAssertEqual(connection.explain(RemoteError.unreachable("timed out")), "Can't reach your Mac.")
        XCTAssertEqual(connection.state, .connecting)
        XCTAssertEqual(connection.explain(RemoteError.githubUnreachable), "Your Mac can't reach GitHub right now.")
        XCTAssertEqual(connection.state, .githubUnreachable)
        XCTAssertTrue(refusals.isEmpty)
        XCTAssertEqual(connection.explain(RemoteError.unauthorized(part: .device)), "This phone was disconnected. Pair again.")
        XCTAssertEqual(refusals, [.device])
    }

    func testAReceiverThatIsGoneIsDropped() async {
        let transport = StubTransport(scripts: [.init(events: [Events.hello])])
        let connection = follow(transport, WaitRecorder(stopAt: 1))
        var receiver: Receiver? = Receiver()
        connection.register(receiver!)
        weak let gone = receiver
        receiver = nil
        XCTAssertNil(gone, "the connection does not keep a receiver alive")
        await connection.listen()
    }
}

@MainActor
private final class Receiver: MacEventReceiver {
    var types: [String] = []
    func receive(_ event: MacEvent) { types.append(event.type) }
}
