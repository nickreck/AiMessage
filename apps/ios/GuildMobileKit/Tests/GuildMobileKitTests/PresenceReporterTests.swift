import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class PresenceReporterTests: XCTestCase {
    /// The puts a reporter made, and what each answer says; a repo can be set to refuse.
    private final class Puts {
        var made: [(repo: CloudRepo, items: [CloudPresenceItem])] = []
        var refusing: Set<CloudRepo> = []
        var failing = false
        var answer: [CloudViewer] = []
    }

    private let ticker = StubTicker()
    private let puts = Puts()
    private let clock = StubClock()
    private var reporters: [PresenceReporter] = []

    private let shopWork = PresenceReporter.Target(repo: Samples.shop, kind: CloudKind.work, id: "w1")
    private let docsErrand = PresenceReporter.Target(repo: Samples.docs, kind: CloudKind.session, id: "s1")

    override func tearDown() async throws {
        reporters.forEach { $0.stop() }
        ticker.tick()
        try await super.tearDown()
    }

    private func reporter() -> PresenceReporter {
        let puts = self.puts
        let reporter = PresenceReporter(
            put: { repo, items in
                if puts.refusing.contains(repo) { throw CloudError.tooManyDevices("too many phones") }
                if puts.failing { throw CloudError.unreachable("offline") }
                puts.made.append((repo, items))
                return puts.answer
            },
            now: { [clock] in clock.now }, wait: ticker.wait)
        reporters.append(reporter)
        return reporter
    }

    private var lastItems: [CloudPresenceItem]? { puts.made.last?.items }

    func testItPutsTheOpenItemEveryIntervalAndTellsWhoIsLooking() async {
        let reporter = reporter()
        let bob = Samples.viewer("bob", id: "w1")
        puts.answer = [bob]
        var heard: [(CloudRepo, [CloudViewer])] = []
        reporter.onHeard = { heard.append(($0, $1)) }

        reporter.show(shopWork)
        await eventually("the first put") { puts.made.count == 1 && ticker.held == 1 }
        XCTAssertEqual(puts.made.first?.repo, Samples.shop)
        XCTAssertEqual(lastItems, [CloudPresenceItem(kind: CloudKind.work, id: "w1", active: false)])
        XCTAssertEqual(ticker.waits, [PresenceReporter.interval])
        XCTAssertEqual(heard.map(\.0), [Samples.shop])
        XCTAssertEqual(heard.first?.1, [bob])

        for count in 2...4 {
            ticker.tick()
            await eventually("put \(count)") { puts.made.count == count && ticker.held == 1 }
        }
        XCTAssertEqual(ticker.waits.count, 4, "one wait after each put; no put without one")
    }

    func testItIsActiveForAMinuteAfterTyping() async {
        let reporter = reporter()
        reporter.show(shopWork)
        await eventually("the first put") { ticker.held == 1 }
        reporter.noteActivity()
        ticker.tick()
        await eventually("active") { puts.made.count == 2 && ticker.held == 1 }
        XCTAssertEqual(lastItems?.map(\.active), [true])

        clock.now += PresenceReporter.activeFor - 1
        ticker.tick()
        await eventually("still active") { puts.made.count == 3 && ticker.held == 1 }
        XCTAssertEqual(lastItems?.map(\.active), [true])

        clock.now += 1
        ticker.tick()
        await eventually("quiet again") { puts.made.count == 4 && ticker.held == 1 }
        XCTAssertEqual(lastItems?.map(\.active), [false])
    }

    func testTheBackgroundPutsNothingAndTheForegroundPutsTheItemAgain() async {
        let reporter = reporter()
        reporter.show(shopWork)
        await eventually("the first put") { ticker.held == 1 }

        reporter.setForeground(false)
        await eventually("nothing on screen") { puts.made.count == 2 }
        XCTAssertEqual(puts.made.last?.repo, Samples.shop)
        XCTAssertEqual(lastItems, [])
        XCTAssertEqual(ticker.held, 0, "no more puts in the background")
        ticker.tick()
        XCTAssertEqual(puts.made.count, 2)

        reporter.setForeground(true)
        await eventually("back") { puts.made.count == 3 && ticker.held == 1 }
        XCTAssertEqual(lastItems?.map(\.id), ["w1"])
    }

    func testClosingThePageOrMovingToAnotherRepoClearsTheOldOne() async {
        let reporter = reporter()
        reporter.show(shopWork)
        await eventually("the first put") { ticker.held == 1 }

        reporter.show(docsErrand)
        await eventually("the errand") { puts.made.count == 3 && ticker.held == 1 }
        XCTAssertEqual(puts.made[1].repo, Samples.shop)
        XCTAssertEqual(puts.made[1].items, [], "the old repo is told first")
        XCTAssertEqual(puts.made[2].repo, Samples.docs)
        XCTAssertEqual(puts.made[2].items, [CloudPresenceItem(kind: CloudKind.session, id: "s1")])

        reporter.show(PresenceReporter.Target(repo: Samples.docs, kind: CloudKind.work, id: "w2"))
        await eventually("the next item") { puts.made.count == 4 && ticker.held == 1 }
        XCTAssertEqual(lastItems?.map(\.id), ["w2"], "the same repo needs no clearing: the put replaces what was there")

        reporter.show(nil)
        await eventually("closed") { puts.made.count == 5 }
        XCTAssertEqual(puts.made.last?.repo, Samples.docs)
        XCTAssertEqual(lastItems, [])
    }

    func testARepoThatRefusesThePhoneIsNotTriedAgain() async {
        let reporter = reporter()
        puts.refusing = [Samples.shop]
        reporter.show(shopWork)
        await eventually("refused") { reporter.refused == [Samples.shop] }
        XCTAssertTrue(ticker.waits.isEmpty, "no retry is waited for")

        reporter.show(docsErrand)
        await eventually("another repo still works") { puts.made.count == 1 && ticker.held == 1 }
        XCTAssertEqual(puts.made.first?.repo, Samples.docs)

        puts.refusing = []
        reporter.show(shopWork)
        await eventually("docs cleared") { puts.made.count == 2 }
        XCTAssertEqual(puts.made.last?.repo, Samples.docs)
        XCTAssertEqual(lastItems, [])
        XCTAssertEqual(reporter.refused, [Samples.shop], "until the next launch")
        XCTAssertEqual(ticker.held, 0)
    }

    func testAFailedPutIsMadeGoodByTheNextOne() async {
        let reporter = reporter()
        puts.failing = true
        reporter.show(shopWork)
        await eventually("waiting after the failure") { ticker.held == 1 }
        XCTAssertTrue(puts.made.isEmpty)
        puts.failing = false
        ticker.tick()
        await eventually("the next put") { puts.made.count == 1 }
        XCTAssertEqual(lastItems?.map(\.id), ["w1"])
    }

    func testAPutWhoseAnswerWasLostIsStillClearedOnLeaving() async {
        let reporter = reporter()
        puts.failing = true
        reporter.show(shopWork)
        await eventually("waiting after the failure") { ticker.held == 1 }
        puts.failing = false
        reporter.show(nil)
        await eventually("cleared") { puts.made.count == 1 }
        XCTAssertEqual(puts.made.first?.repo, Samples.shop, "the lost put may have reached the cloud")
        XCTAssertEqual(lastItems, [])
    }

    func testAStoppedReporterPutsTheItemAwayThenNothingMore() async {
        let reporter = reporter()
        reporter.show(shopWork)
        await eventually("the first put") { ticker.held == 1 }
        reporter.stop()
        await eventually("put away") { puts.made.count == 2 }
        XCTAssertEqual(puts.made.last?.repo, Samples.shop)
        XCTAssertEqual(lastItems, [], "signing out with a page open clears the face")
        XCTAssertEqual(ticker.held, 0)
        reporter.show(docsErrand)
        reporter.setForeground(false)
        reporter.stop()
        ticker.tick()
        XCTAssertEqual(puts.made.count, 2)
    }

    func testStoppingWithNothingOnScreenPutsNothing() async {
        let reporter = reporter()
        reporter.show(shopWork)
        await eventually("the first put") { ticker.held == 1 }
        reporter.show(nil)
        await eventually("cleared") { puts.made.count == 2 }
        reporter.stop()
        ticker.tick()
        XCTAssertEqual(puts.made.count, 2)
    }
}
