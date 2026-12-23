import AgentKit
import Foundation
import XCTest
@testable import GuildMobileKit

/// Analytics on the phone: what each tab asks the chosen Mac, how the replies read, what is kept and for how long, and
/// what shows when the Mac doesn't answer.
@MainActor
final class AnalyticsModelTests: XCTestCase {
    private var rig: Rig!
    private let clock = StubClock()
    private let ticker = StubTicker()
    private static let studio = Samples.machine("m1", name: "Studio", repos: [Samples.shop, Samples.docs])

    override func setUp() async throws {
        rig = Rig(self)
    }

    override func tearDown() async throws {
        ticker.tick()
        rig = nil
    }

    /// Home with the person's Macs, and the Mac answering each analytics.report from its own fixtures.
    private func model(machines: [CloudMachine] = [studio], records: [RawRecord] = [], answering: Bool = true,
                       pollLimit: Int = 2) async -> AnalyticsModel {
        if answering { rig.cloud.answerEachCommand(Self.macReply) }
        let home = await rig.loadedHome(machines: machines, records: records)
        return AnalyticsModel(home: home, now: { [clock] in clock.now }, wait: ticker.wait, pollEvery: .seconds(2), pollLimit: pollLimit)
    }

    /// What the Mac replies to an analytics.report, from the Mac's own fixtures.
    private static let macReply: @Sendable (CloudCommand) -> CloudReply? = { command in
        guard case let .analyticsReport(view, _, _, explore)? = command.request else { return nil }
        return Samples.analyticsReply(command.id, body: body(view, explore))
    }

    nonisolated private static func body(_ view: CloudAnalyticsView, _ explore: ExploreQuery?) -> JSON {
        switch view {
        case .overview: return MacFixtures.analyticsReport
        case .business: return MacFixtures.businessReport
        case .delivery: return MacFixtures.deliveryReport
        case .quality: return MacFixtures.qualityReport
        case .questions: return MacFixtures.questions
        case .schema: return MacFixtures.schema
        case .explore: return ExploreFixture.answer(explore ?? ExploreQuery())
        }
    }

    /// The actions once each, in first-seen order.
    private func distinct(_ actions: [CloudAction]) -> [CloudAction] {
        actions.reduce(into: []) { kept, action in if !kept.contains(action) { kept.append(action) } }
    }

    /// The analytics.report commands sent, in order.
    private var asked: [CloudAction] { rig.cloud.sent.map(\.action).filter { $0.name == "analytics.report" } }

    /// Runs work while ticking the poll clock, until it ends.
    private func ticking(_ work: @escaping @MainActor () async -> Void) async {
        var done = false
        let task = Task { @MainActor in
            await work()
            done = true
        }
        await eventually("the asks to end") {
            if ticker.held > 0 { ticker.tick() }
            return done
        }
        await task.value
    }

    // MARK: Which Mac

    func testStartsWithTheMacSeenMostRecentlyAndOffersOnlyYourOwn() async {
        let old: CloudMachine = Samples.decode(["machine_id": "m-old", "name": "Old", "repos": ["octo/shop"], "last_seen_at": "2026-12-01T10:00:00Z"])
        let new: CloudMachine = Samples.decode(["machine_id": "m-new", "name": "New", "repos": ["octo/shop"], "last_seen_at": "2026-12-21T10:00:00Z"])
        let never = Samples.machine("m-never", name: "Never", repos: [Samples.shop])
        let model = await model(machines: [old, new, never])
        XCTAssertEqual(model.machineID, "m-new")
        XCTAssertEqual(model.machines.map(\.machineID), ["m-old", "m-new", "m-never"])
        model.machineID = "m-old"
        await model.load()
        XCTAssertEqual(Set(rig.cloud.sent.map(\.target)), ["m-old"])
    }

    func testAMacThatSyncsNoRepoCannotBeAskedAndSaysSo() async {
        let model = await model(machines: [Samples.machine("m1", name: "Studio", repos: [])])
        await model.load()
        XCTAssertTrue(asked.isEmpty)
        XCTAssertEqual(model.figure(.report(.business)).problem, "This Mac syncs no repos, so it can't be asked.")
    }

    // MARK: What each tab asks

    func testEachTabAsksTheChosenMacForWhatItShowsInItsFirstRepo() async throws {
        let model = await model()
        for tab in AnalyticsTab.allCases {
            model.tab = tab
            await model.load()
        }
        let exploreQuestion = try XCTUnwrap(model.exploreAsk).action(.month, page: 0)
        let expected = distinct(AnalyticsTab.allCases.flatMap { $0.asks.map { $0.action(.month, page: 0) } } + [exploreQuestion])
        XCTAssertEqual(asked.count, expected.count, "an answer kept is not asked for again")
        XCTAssertTrue(expected.allSatisfy(asked.contains))
        XCTAssertTrue(rig.cloud.sent.allSatisfy { $0.target == "m1" && $0.repo == Samples.shop && $0.token == "ghu_old" })
        XCTAssertEqual(Set(rig.cloud.sent.map(\.idemKey)).count, rig.cloud.sent.count, "each ask is its own command")
    }

    func testTheArgsCarryThePeriodAndPageExceptForTheSchemaAndQuestions() async throws {
        let model = await model()
        model.period = .week
        model.page = 2
        model.tab = .overview
        await model.load()
        let args = asked.map(Samples.args)
        XCTAssertTrue(args.contains { NSDictionary(dictionary: $0).isEqual(to: ["view": "overview", "period": "week", "page": 2]) })
        XCTAssertTrue(args.contains { NSDictionary(dictionary: $0).isEqual(to: ["view": "business", "period": "week", "page": 2]) })
        let previous = try XCTUnwrap(args.first { $0["page"] as? Int == 3 })
        XCTAssertEqual(previous["view"] as? String, "explore")
        XCTAssertEqual((previous["explore"] as? JSON)?["dataset"] as? String, "activity")

        model.tab = .questions
        await model.load()
        model.tab = .explore
        await model.load()
        XCTAssertTrue(asked.map(Samples.args).contains { NSDictionary(dictionary: $0).isEqual(to: ["view": "questions"]) })
        XCTAssertTrue(asked.map(Samples.args).contains { NSDictionary(dictionary: $0).isEqual(to: ["view": "schema"]) })
    }

    func testChoosingAnotherPeriodGoesBackToTheCurrentOne() async {
        let model = await model()
        model.page = 3
        model.period = .month
        XCTAssertEqual(model.page, 3)
        model.period = .quarter
        XCTAssertEqual(model.page, 0)
    }

    func testAtMostFourQuestionsAreAskedAtOnce() async {
        let model = await model()
        model.tab = .agents
        rig.cloud.holdSends()
        let load = Task { await model.load() }
        await eventually("four asks on their way") { rig.cloud.sent.count == 4 }
        for _ in 0..<50 { await Task.yield() }
        XCTAssertEqual(rig.cloud.sent.count, 4)
        rig.cloud.releaseSends()
        await load.value
        XCTAssertEqual(rig.cloud.sent.count, AnalyticsTab.agents.asks.count)
    }

    // MARK: Reading the replies

    func testEachViewReadsWithTheAgentKitTypes() async throws {
        let model = await model()
        for tab in AnalyticsTab.allCases {
            model.tab = tab
            await model.load()
        }
        XCTAssertEqual(model.hours.obj("overview").int("prompts"), 412)
        XCTAssertEqual(model.hoursCSV, MacFixtures.analyticsReport.str("hours_csv"))
        XCTAssertTrue(model.hoursCSV.hasPrefix("day,typed,viewed,agents,meetings\n2026-12-01,"))
        let business = try XCTUnwrap(model.business)
        XCTAssertEqual(business.delivered, .init(value: 9, previous: 7))
        XCTAssertEqual(business.requests.count, 10)
        XCTAssertEqual(model.delivery?.inFlight.count, 8)
        XCTAssertEqual(model.delivery?.inFlightByProject.map(\.project), ["Billing", "Customer portal", "Data pipeline"])
        XCTAssertEqual(model.quality?.counts.found, 9)
        XCTAssertEqual(model.quality?.prFlow.autoMend.runs, 5)
        XCTAssertEqual(model.questions?.items.map(\.id), [31, 30, 29])
        XCTAssertEqual(model.questions?.summary.asked, 3)
        XCTAssertEqual(model.schema.datasets.map { $0.str("key") }, ["activity", "git"])
        let totals = try XCTUnwrap(model.answer(AnalyticsQuestions.Agents.totals))
        XCTAssertEqual(totals.total("prompts"), ExploreAnswer(raw: ExploreFixture.answer(AnalyticsQuestions.Agents.totals)).total("prompts"))
        XCTAssertNil(model.answer(AnalyticsQuestions.Agents.totals, previous: true))
        XCTAssertNotNil(model.answer(AnalyticsQuestions.Overview.totals, previous: true))
    }

    func testTheRangeComesFromTheBusinessReportAndQuestionsHasNone() async {
        let model = await model()
        await model.load()
        XCTAssertEqual(model.rangeText, "Oct 1 to Dec 31, 2026")
        model.tab = .questions
        XCTAssertEqual(model.rangeText, "")
    }

    func testExploreAsksTheSchemaFirstThenItsQuestion() async throws {
        let model = await model()
        model.tab = .explore
        XCTAssertNil(model.exploreAsk)
        await model.load()
        let ask = try XCTUnwrap(model.exploreAsk)
        let expected = ExploreQuery(dataset: "activity", by: ["day"], measures: ["active_sec"], facets: ["day", "repo", "model"])
        XCTAssertEqual(ask, .question(expected))
        let schema = try XCTUnwrap(asked.firstIndex(of: .analyticsReport(view: .schema)))
        let question = try XCTUnwrap(asked.firstIndex(of: .analyticsReport(view: .explore, period: .month, page: 0, explore: expected)))
        XCTAssertLessThan(schema, question)
        XCTAssertNotNil(model.figure(ask).json)
        let before = asked.count
        await model.loadExplore()
        XCTAssertEqual(asked.count, before, "the question's answer is kept")
    }

    func testExploreAsksItsQuestionAgainForAnotherPeriodOrPage() async throws {
        let model = await model()
        model.tab = .explore
        await model.load()
        await model.loadExplore()
        let query = try XCTUnwrap(model.exploreAsk?.explore)
        model.period = .week
        await model.load()
        XCTAssertEqual(asked.last, .analyticsReport(view: .explore, period: .week, page: 0, explore: query))
        model.page = 1
        await model.load()
        XCTAssertEqual(asked.last, .analyticsReport(view: .explore, period: .week, page: 1, explore: query))
    }

    func testExploresQuestionAlreadyOnItsWayIsNotAskedAgain() async throws {
        rig.cloud.answerEachCommand { command in
            guard case let .analyticsReport(view, _, _, explore)? = command.request, view != .explore else { return nil }
            return Samples.analyticsReply(command.id, body: Self.body(view, explore))
        }
        let model = await model(answering: false)
        model.tab = .explore
        let load = Task { await model.load() }
        await eventually("the question waits for its reply") { ticker.held == 1 }
        var secondEnded = false
        Task { @MainActor in
            await model.loadExplore()
            secondEnded = true
        }
        func questions() -> [StubCloud.Sent] { rig.cloud.sent.filter { Samples.args($0.action)["view"] as? String == "explore" } }
        await eventually("the second ask to end, or a second question to go") { secondEnded || questions().count > 1 }
        XCTAssertEqual(questions().count, 1)
        let id = try XCTUnwrap(questions().first).idemKey
        rig.cloud.answerReply("cmd-\(id)", Samples.analyticsReply("cmd-\(id)", body: Self.body(.explore, model.exploreAsk?.explore)))
        ticker.tick()
        await load.value
        XCTAssertNotNil(model.exploreAsk.map(model.figure)?.json)
    }

    func testAnotherMacStartsExploresFiltersOver() async {
        rig.cloud.answerEachCommand { command in
            guard case let .analyticsReport(view, _, _, explore)? = command.request else { return nil }
            var body = Self.body(view, explore)
            if view == .explore { body["facets"] = ["repo": [["value": "guild"]]] }
            return Samples.analyticsReply(command.id, body: body)
        }
        let model = await model(machines: [Self.studio, Samples.machine("m2", name: "Laptop", repos: [Samples.shop])], answering: false)
        model.machineID = "m1"
        model.tab = .explore
        await model.load()
        XCTAssertFalse(model.facets.isEmpty)
        model.machineID = "m1"
        XCTAssertFalse(model.facets.isEmpty, "the same Mac keeps them")
        model.machineID = "m2"
        XCTAssertTrue(model.facets.isEmpty)
    }

    func testExploreTakesItsFiltersFromTheFirstAnswerAndADatasetStartsThemOver() async throws {
        rig.cloud.answerEachCommand { command in
            guard case let .analyticsReport(view, _, _, explore)? = command.request else { return nil }
            var body = Self.body(view, explore)
            if view == .explore { body["facets"] = ["repo": [["value": "guild"], ["value": "website"]]] }
            return Samples.analyticsReply(command.id, body: body)
        }
        let model = await model(answering: false)
        model.tab = .explore
        await model.load()
        await model.loadExplore()
        XCTAssertEqual(model.facets["repo"]?.map { $0.str("value") }, ["guild", "website"])
        model.chooseDataset("git")
        XCTAssertTrue(model.facets.isEmpty)
        XCTAssertEqual(model.explore.query, ExploreQuery(dataset: "git", by: ["kind"], measures: ["commits"]))
    }

    func testTheNotesOfTheTabsAnswersShowOnceEach() async {
        rig.cloud.answerEachCommand { command in
            guard case let .analyticsReport(view, _, _, explore)? = command.request else { return nil }
            var body = Self.body(view, explore)
            if view == .explore { body["notes"] = explore?.by.isEmpty == true ? ["Spend is estimated."] : ["Spend is estimated.", "Days are UTC."] }
            return Samples.analyticsReply(command.id, body: body)
        }
        let model = await model(answering: false)
        await model.load()
        XCTAssertEqual(model.notes, ["Days are UTC.", "Spend is estimated."])
    }

    // MARK: Kept answers and their age

    func testAnswersAreKeptPerQuestionSoAnotherTabOnlyAsksWhatIsNew() async {
        let model = await model()
        await model.load()
        XCTAssertEqual(asked.count, AnalyticsTab.overview.asks.count)
        await model.load()
        XCTAssertEqual(asked.count, AnalyticsTab.overview.asks.count, "fresh answers are not asked again")
        model.tab = .costs
        await model.load()
        XCTAssertEqual(asked.count, AnalyticsTab.overview.asks.count + 5, "the hours and business reports are shared")
        model.machineID = "m2"
        XCTAssertNil(model.business, "another Mac's answers are its own")
    }

    func testTheCurrentPeriodIsAskedAgainAfterAMinuteButPastPeriodsAreKept() async {
        let model = await model()
        await model.load()
        model.page = 1
        await model.load()
        let before = asked.count
        clock.now += 61
        await model.load()
        XCTAssertEqual(asked.count, before, "a past period does not change")
        model.page = 0
        await model.load()
        // Everything of the current period again, but not the period before, which the previous totals are.
        XCTAssertEqual(asked.count, before + AnalyticsTab.overview.asks.count - 1)
    }

    func testThePeriodBeforesTotalsAreThatPeriodsOwnSoGoingBackAsksOneLess() async {
        let model = await model()
        await model.load()
        let before = asked.count
        model.page = 1
        await model.load()
        XCTAssertEqual(asked.count, before + AnalyticsTab.overview.asks.count - 1)
        XCTAssertFalse(asked.dropFirst(before).contains(.analyticsReport(view: .explore, period: .month, page: 1,
                                                                         explore: AnalyticsQuestions.Overview.totals)))
    }

    func testRefreshAsksForEverythingAgain() async {
        let model = await model()
        model.tab = .explore
        await model.load()
        await model.loadExplore()
        let before = asked.count
        await model.refresh()
        XCTAssertEqual(asked.count, before * 2)
    }

    func testAtMostSixtyFourAnswersAreKeptTheLeastRecentlyUsedGoingFirst() async {
        let model = await model()
        for page in 0..<14 {
            model.page = page
            await model.load()
        }
        XCTAssertGreaterThan(asked.count, AnalyticsModel.capacity)
        XCTAssertEqual(model.keptCount, AnalyticsModel.capacity)
        let before = asked.count
        model.page = 13
        await model.load()
        XCTAssertEqual(asked.count, before, "the newest are kept")
        model.page = 0
        await model.load()
        XCTAssertGreaterThan(asked.count, before, "the oldest went")
        XCTAssertEqual(model.keptCount, AnalyticsModel.capacity)
    }

    func testTheAgeSaysHowLongAgoTheFiguresCame() async {
        let model = await model()
        XCTAssertNil(model.ageText)
        await model.load()
        XCTAssertEqual(model.ageText, "Fetched just now.")
        clock.now += 180
        XCTAssertEqual(model.ageText, "Fetched 3 min ago.")
        model.tab = .delivery
        XCTAssertEqual(model.ageText, "Fetched 3 min ago.", "the business report the tab shares is as old")
    }

    // MARK: When the Mac doesn't answer

    func testWhenTheMacDoesNotAnswerTheLastFiguresShowAndSaySo() async throws {
        let model = await model(pollLimit: 3)
        await model.load()
        clock.now += 2 * 3600
        rig.cloud.answerEachCommand(nil)
        await ticking { await model.load() }
        XCTAssertEqual(ticker.waits.count, 3 * (AnalyticsTab.overview.asks.count - 1), "each live ask looked pollLimit times")
        XCTAssertTrue(ticker.waits.allSatisfy { $0 == .seconds(2) })
        XCTAssertEqual(model.ageText, "Your Mac didn't answer, so these are the last figures fetched, 2 hrs ago.")
        XCTAssertEqual(try XCTUnwrap(model.business).delivered.value, 9)
        let figure = model.figure(.report(.business))
        XCTAssertNotNil(figure.json)
        XCTAssertFalse(figure.loading)
        XCTAssertEqual(figure.problem, "Your Mac didn't answer. Pull down to try again when it is online.")

        rig.cloud.answerEachCommand(Self.macReply)
        await model.refresh()
        XCTAssertEqual(model.ageText, "Fetched just now.")
        XCTAssertNil(model.figure(.report(.business)).problem)
    }

    func testFailedAsksAreRememberedOnlyForTheTabOnScreenAndAnswersKept() async {
        let model = await model(answering: false, pollLimit: 1)
        for page in 0..<12 {
            model.page = page
            await ticking { await model.load() }
            XCTAssertLessThanOrEqual(model.problemCount, AnalyticsTab.overview.asks.count, "page \(page)")
        }
        XCTAssertGreaterThan(asked.count, AnalyticsModel.capacity)
        XCTAssertEqual(model.figure(.report(.business)).problem, "Your Mac didn't answer. Pull down to try again when it is online.")
    }

    func testWithNothingKeptAQuestionTheMacDoesNotAnswerSaysToTryAgain() async {
        let model = await model(answering: false)
        model.tab = .delivery
        await ticking { await model.load() }
        let figure = model.figure(.report(.delivery))
        XCTAssertNil(figure.json)
        XCTAssertEqual(figure.problem, "Your Mac didn't answer. Pull down to try again when it is online.")
        XCTAssertNil(model.ageText)
    }

    func testAReplyThatArrivesWhileWaitingIsTaken() async {
        let model = await model(answering: false, pollLimit: 5)
        model.tab = .questions
        let load = Task { await model.load() }
        await eventually("the first wait") { ticker.held == 1 }
        let id = rig.cloud.sent[0].idemKey
        rig.cloud.answerReply("cmd-\(id)", Samples.analyticsReply("cmd-\(id)", body: MacFixtures.questions))
        ticker.tick()
        await load.value
        XCTAssertEqual(model.questions?.items.count, 3)
        XCTAssertEqual(rig.cloud.calls.filter { $0.hasPrefix("command cmd-") }.count, 1)
    }

    func testAReplyThatArrivesDuringTheLastWaitIsTaken() async {
        let model = await model(answering: false, pollLimit: 2)
        model.tab = .questions
        let load = Task { await model.load() }
        await eventually("the first wait") { ticker.held == 1 }
        ticker.tick()
        await eventually("the last wait") { ticker.waits.count == 2 && ticker.held == 1 }
        let id = rig.cloud.sent[0].idemKey
        rig.cloud.answerReply("cmd-\(id)", Samples.analyticsReply("cmd-\(id)", body: MacFixtures.questions))
        ticker.tick()
        await load.value
        XCTAssertEqual(model.questions?.items.count, 3)
        XCTAssertNil(model.figure(.report(.questions)).problem)
        XCTAssertEqual(ticker.waits.count, 2)
    }

    func testAnErrorReplySaysWhy() async {
        rig.cloud.answerEachCommand { Samples.analyticsReply($0.id, body: NSNull(), error: "the daemon is not running") }
        let model = await model(answering: false)
        model.tab = .quality
        await model.load()
        XCTAssertNil(model.quality)
        XCTAssertEqual(model.figure(.report(.quality)).problem, "The Mac couldn't work these figures out: the daemon is not running")
        rig.cloud.answerEachCommand { Samples.analyticsReply($0.id, body: NSNull(), error: "") }
        await model.refresh()
        XCTAssertEqual(model.figure(.report(.quality)).problem, "The Mac couldn't work these figures out.")
    }

    func testAReplyThatIsNotAnObjectCannotBeRead() async {
        rig.cloud.answerEachCommand { Samples.analyticsReply($0.id, body: [1, 2]) }
        let model = await model(answering: false)
        model.tab = .questions
        await model.load()
        XCTAssertEqual(model.figure(.report(.questions)).problem, "The Mac sent figures this app can't read.")
    }

    func testACommandTurnedDownOrEndedWithoutAReplySaysSo() async {
        let model = await model(answering: false, pollLimit: 5)
        model.tab = .questions
        let load = Task { await model.load() }
        await eventually("the first wait") { ticker.held == 1 }
        rig.cloud.finish("cmd-\(rig.cloud.sent[0].idemKey)", .rejected, message: "Not your Mac")
        ticker.tick()
        await load.value
        XCTAssertEqual(model.figure(.report(.questions)).problem, "Turned down: Not your Mac")

        let again = Task { await model.refresh() }
        await eventually("the second wait") { ticker.held == 1 }
        rig.cloud.finish("cmd-\(rig.cloud.sent[1].idemKey)", .done)
        ticker.tick()
        await again.value
        XCTAssertEqual(model.figure(.report(.questions)).problem, "The Mac sent no figures. Try again.")
    }

    func testAFailedSendSaysWhy() async {
        let model = await model()
        model.tab = .questions
        rig.cloud.failNextSend(CloudError.notFound("no such machine"))
        await model.load()
        XCTAssertEqual(model.figure(.report(.questions)).problem, "It's no longer there.")
        XCTAssertNil(model.questions)
    }

    // MARK: Opening what a row names

    func testARowOpensItsCommissionOrErrandNameWhenItIsFollowed() async {
        let model = await model(records: [Samples.work(MacFixtures.workID, seq: 1), Samples.session("a1b2c3d4e5", seq: 2, name: "Fix login timeout")])
        XCTAssertEqual(model.destination(ofWork: MacFixtures.workID), .commission(repo: Samples.shop, id: MacFixtures.workID))
        XCTAssertNil(model.destination(ofWork: "elsewhere"))
        XCTAssertNil(model.destination(ofWork: "a1b2c3d4e5"), "an errand is not a commission")
        XCTAssertEqual(model.sessionName("a1b2c3d4e5"), "Fix login timeout")
        XCTAssertEqual(model.sessionName("0e1f2a3b4c"), "0e1f2a3b")
    }
}
