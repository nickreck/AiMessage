import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class CommissionModelTests: XCTestCase {
    private var rig: Rig!
    private var home: HomeModel!
    private var model: CommissionModel!

    static func checkout(seq: Int64 = 1, phase: String = "awaiting_approval", status: String = "open") -> RawRecord {
        Samples.work("w1", seq: seq, title: "Checkout", phase: phase, status: status,
                     questions: [Samples.question(entry: 7, "Which provider?", options: ["Stripe", "Adyen"]),
                                 Samples.question(entry: 7, "Which currency?", options: ["EUR", "USD"]),
                                 Samples.question(entry: 9, "Anything else?")],
                     plan: 2,
                     entries: [["id": 3, "kind": "progress", "title": "Planned", "body": "Three pieces"],
                               ["id": 4, "kind": "owner_question", "body": "Which provider?"]])
    }

    override func setUp() async throws {
        rig = Rig(self)
        home = await rig.loadedHome(records: [Self.checkout()])
        model = CommissionModel(repo: Samples.shop, id: "w1", home: home)
    }

    func testItShowsThePlanWaitingAndTheQuestionsByEntry() {
        XCTAssertEqual(model.work?.title, "Checkout")
        XCTAssertEqual(model.planWaiting?.version, 2)
        XCTAssertEqual(model.questions.map(\.entry), [7, 9])
        XCTAssertEqual(model.questions[0].parts.map(\.text), ["Which provider?", "Which currency?"])
        XCTAssertEqual(model.questions[0].context, "For checkout")
        XCTAssertFalse(model.questions[0].isFreeText)
        XCTAssertTrue(model.questions[1].isFreeText)
        XCTAssertEqual(model.activity.map(\.id), [4, 3], "newest first")
        XCTAssertFalse(model.isReadOnly)
    }

    func testAClosedCommissionWaitsOnNobody() async throws {
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Self.checkout(seq: 2, phase: "cancelled").record))
        await eventually("cancelled") { self.model.isReadOnly }
        XCTAssertTrue(model.questions.isEmpty)
        XCTAssertNil(model.planWaiting)
    }

    func testAMissingCommissionIsReadOnly() {
        let gone = CommissionModel(repo: Samples.shop, id: "nope", home: home)
        XCTAssertNil(gone.work)
        XCTAssertTrue(gone.isReadOnly)
        XCTAssertTrue(gone.questions.isEmpty)
    }

    func testAnsweringWithOptionsSendsTheAnswersKeyedByQuestion() async throws {
        let incomplete = await model.answer(model.questions[0], choices: ["Which provider?": "Stripe", "Which currency?": " "])
        XCTAssertFalse(incomplete)
        XCTAssertTrue(rig.cloud.sent.isEmpty, "every part needs an answer")

        let done = await model.answer(model.questions[0], choices: ["Which provider?": "Stripe", "Which currency?": " EUR "])
        XCTAssertTrue(done)
        let sent = try XCTUnwrap(rig.cloud.sent.first)
        XCTAssertEqual(sent.action, .workAnswer(entry: 7, answers: ["Which provider?": "Stripe", "Which currency?": "EUR"]))
        XCTAssertEqual(sent.target, "w1")
        XCTAssertEqual(sent.repo, Samples.shop)
        XCTAssertFalse(sent.idemKey.isEmpty)
        XCTAssertEqual(model.lastCommand?.title, "Answer a question on Checkout")
        XCTAssertEqual(model.lastCommand?.statusText, "Waiting for the Mac that runs it…")
    }

    func testAnsweringInOwnWordsSendsTheText() async {
        let empty = await model.answer(model.questions[1], text: " \n ")
        XCTAssertFalse(empty)
        await model.answer(model.questions[1], text: "  Use whichever is cheaper ")
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workAnswer(entry: 9, text: "Use whichever is cheaper")])
    }

    func testLeavingTheChoiceToTheMasterSendsYouDecide() async {
        await model.leaveToMaster(model.questions[0])
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workAnswer(entry: 7, youDecide: true)])
    }

    func testApprovingAndSendingBackNameThePlanVersion() async throws {
        let plan = try XCTUnwrap(model.planWaiting)
        let noReason = await model.reject(plan, reason: " \n ")
        XCTAssertFalse(noReason)
        XCTAssertTrue(rig.cloud.sent.isEmpty, "sending back needs a reason")
        await model.reject(plan, reason: " Keep the old checkout \n")
        await model.approve(plan)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workReject(version: 2, reason: "Keep the old checkout"),
                                                     .workApprove(version: 2)])
        XCTAssertNotEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey, "two actions are two commands")
    }

    func testMessagingTheMasterSendsTheText() async {
        let empty = await model.message("  ")
        XCTAssertFalse(empty)
        await model.message(" Please hurry ")
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workMessage(text: "Please hurry")])
        XCTAssertEqual(model.lastCommand?.title, "Message the master of Checkout")
    }

    func testADoubleTapSendsOneCommand() async throws {
        let plan = try XCTUnwrap(model.planWaiting)
        rig.cloud.holdSends()
        let first = Task { await self.model.approve(plan) }
        let second = Task { await self.model.approve(plan) }
        await eventually("both taps reach the cloud") { self.rig.cloud.sent.count == 2 }
        rig.cloud.releaseSends()
        _ = await (first.value, second.value)

        XCTAssertEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey, "the second tap reuses the key")
        XCTAssertEqual(home.sent.count, 1, "the cloud keeps one command, and so does the list")
    }

    func testARetryAfterALostAnswerReusesTheKeyButOneAfterTheResultDoesNot() async throws {
        let plan = try XCTUnwrap(model.planWaiting)
        rig.cloud.failNextSend(CloudError.unreachable("offline"))
        let lost = await model.approve(plan)
        XCTAssertFalse(lost)
        XCTAssertEqual(model.error, "Can't reach Guild cloud.")
        await model.approve(plan)
        XCTAssertNil(model.error)
        XCTAssertEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey, "the cloud may have the first one")

        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish(try XCTUnwrap(model.lastCommand).id, .done)))
        await eventually("done") { self.model.lastCommand?.status == .done }
        await model.approve(plan)
        XCTAssertNotEqual(rig.cloud.sent[2].idemKey, rig.cloud.sent[1].idemKey, "a finished command is not sent again")
    }

    func testARefusedCommandSaysWhyAndTheNextTryIsANewOne() async throws {
        let plan = try XCTUnwrap(model.planWaiting)
        rig.cloud.failNextSend(CloudError.noRepoAccess("needs push"))
        let refused = await model.approve(plan)
        XCTAssertFalse(refused)
        XCTAssertEqual(model.error, "Your GitHub account can't do this in that repo.")
        XCTAssertFalse(model.acting)
        await model.approve(plan)
        XCTAssertNotEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey)
    }

    // MARK: The page

    /// A commission with everything the page can show.
    static let full: [String: Any] = [
        "paused": false, "pieces_done": 2, "pieces_total": 4, "cap_usd": 5.0,
        "pieces": [["id": "p1", "title": "Cart", "state": "merged", "model": "opus", "cost_usd": 0.5]],
        "pull_request": ["url": "https://github.com/octo/shop/pull/3", "number": 3, "state": "open", "checks": "passing"],
        "overlaps": [["name": "Search", "kind": "work", "files": ["a.go", "b.go"]]],
        "consults": [["entry": 11, "kind": "question", "question": "Which table?"]],
        "health": ["rounds": 3, "restarts": 1, "send_failures": 0, "panics": 0, "last_reconcile_at": ""],
        "agents": [["session_id": "s1", "role": "builder", "name": "cart", "model": "opus"]],
        "final_report": ["title": "Checkout", "body": "Done"],
    ]

    private func page(_ extra: [String: Any], phase: String = "implementing", status: String = "open",
                      audience: UserAudience = .engineer) async -> CommissionModel {
        rig = Rig(self)
        home = await rig.loadedHome(records: [Samples.work("w1", seq: 1, title: "Checkout", phase: phase, status: status,
                                                           extra: extra)])
        return CommissionModel(repo: Samples.shop, id: "w1", home: home, audience: audience)
    }

    func testTheSectionsFollowTheMacsOverviewOrder() async {
        let model = await page(Self.full.merging(["plan_waiting": 2, "budget_waiting": ["version": 4, "kind": "cap", "cap_usd": 5.0]]) { $1 },
                               phase: "awaiting_approval")
        XCTAssertEqual(model.sections, [.decisions, .overlaps, .builderWaiting, .asked, .progress, .pieces, .pullRequest, .agents,
                                        .spend, .summary, .bugs, .involvement, .message, .activity, .details])
    }

    func testASectionWithNothingToShowIsLeftOut() async {
        let model = await page([:])
        XCTAssertEqual(model.sections, [.asked, .progress, .spend, .bugs, .involvement, .message, .activity])
    }

    func testAClosedCommissionKeepsTheStoryAndLosesTheControls() async {
        let model = await page(Self.full, phase: "delivered", status: "closed")
        XCTAssertTrue(model.isReadOnly)
        XCTAssertFalse(model.sections.contains(.involvement))
        XCTAssertFalse(model.sections.contains(.message))
        XCTAssertFalse(model.sections.contains(.decisions))
        XCTAssertTrue(model.sections.contains(.spend))
        let pause = await model.pause()
        let budget = await model.changeBudget(text: "9")
        let level = await model.setInvolvement(3)
        XCTAssertFalse(pause || budget || level)
        XCTAssertTrue(rig.cloud.sent.isEmpty, "a closed commission takes no command")
    }

    func testEngineersSeeModelsFilesAndDetailsAndDomainExpertsDoNot() async throws {
        let engineer = await page(Self.full)
        XCTAssertEqual(engineer.overlapFiles(try XCTUnwrap(engineer.work?.overlaps.first)), ["a.go", "b.go"])
        XCTAssertEqual(engineer.pieceModel(try XCTUnwrap(engineer.work?.pieces.first)), "opus")
        XCTAssertEqual(engineer.agentWords(try XCTUnwrap(engineer.work?.agents.first)), "Builder cart, opus")
        XCTAssertEqual(engineer.detailLines.first?.label, "Rounds without a change")

        let expert = await page(Self.full, audience: .domainExpert)
        XCTAssertEqual(expert.overlapFiles(try XCTUnwrap(expert.work?.overlaps.first)), [])
        XCTAssertNil(expert.pieceModel(try XCTUnwrap(expert.work?.pieces.first)))
        XCTAssertEqual(expert.agentWords(try XCTUnwrap(expert.work?.agents.first)), "Builder cart")
        XCTAssertTrue(expert.detailLines.isEmpty)
        XCTAssertFalse(expert.sections.contains(.details))
    }

    func testProgressAndSpendUseThePiecesAndTheCap() async {
        let model = await page(Self.full)
        XCTAssertEqual(model.piecesWords, "2 of 4 pieces")
        XCTAssertEqual(model.progress, 0.5)
        XCTAssertEqual(model.spendWords, "$1.50 of $5.00")
        XCTAssertEqual(model.spendShare ?? 0, 0.3, accuracy: 0.001)

        let uncapped = await page(["cap_usd": 0.0])
        XCTAssertEqual(uncapped.spendWords, "$1.50")
        XCTAssertNil(uncapped.spendShare)
        XCTAssertNil(uncapped.piecesWords)
    }

    // MARK: The budget approval

    func testABudgetApprovalIsSaidPlainlyAndIsNotAPlan() async throws {
        let cap = await page(["budget_waiting": ["version": 4, "kind": "cap", "cap_usd": 5.0]], phase: "awaiting_approval")
        XCTAssertEqual(cap.budgetWords, "The budget is used up")
        XCTAssertNil(cap.planWaiting, "a held budget is not a plan to approve")
        let start = await page(["budget_waiting": ["version": 4, "kind": "start", "cap_usd": 0.0]])
        XCTAssertEqual(start.budgetWords, "Starting would go over the budget")
        let none = await page([:])
        XCTAssertNil(none.budgetWords)
    }

    func testApprovingAndSendingBackTheBudgetNameItsVersion() async throws {
        let model = await page(["budget_waiting": ["version": 4, "kind": "cap", "cap_usd": 5.0]])
        let budget = try XCTUnwrap(model.budgetWaiting)
        let noReason = await model.reject(budget, reason: "  ")
        XCTAssertFalse(noReason)
        await model.reject(budget, reason: " Raise it to ten ")
        await model.approve(budget)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workReject(version: 4, reason: "Raise it to ten"), .workApprove(version: 4)])
    }

    func testAPlanWaitingVersionComesFromTheMacsPlanWaiting() async throws {
        let model = await page(["plan_waiting": 3, "plan": ["version": 3, "body": "# Plan"]], phase: "planning")
        XCTAssertEqual(model.planWaiting?.version, 3)
    }

    // MARK: Controls

    func testEachControlSendsItsActionToTheCommissionWithAKey() async throws {
        let model = await page([:])
        await model.pause()
        await model.resume()
        await model.cancel()
        await model.close()
        await model.changeBudget(text: "12.5", locale: Locale(identifier: "en_US"))
        await model.setInvolvement(7)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workPause, .workResume, .workCancel, .workClose,
                                                      .workCap(usd: 12.5), .workAutonomy(level: 7)])
        XCTAssertTrue(rig.cloud.sent.allSatisfy { $0.target == "w1" && $0.repo == Samples.shop && !$0.idemKey.isEmpty })
        XCTAssertEqual(Set(rig.cloud.sent.map(\.idemKey)).count, 6, "six actions are six commands")
    }

    func testTheSameControlTappedTwiceIsOneCommand() async {
        let model = await page([:])
        rig.cloud.holdSends()
        let first = Task { await model.pause() }
        let second = Task { await model.pause() }
        await eventually("both taps reach the cloud") { self.rig.cloud.sent.count == 2 }
        rig.cloud.releaseSends()
        _ = await (first.value, second.value)
        XCTAssertEqual(rig.cloud.sent[0].idemKey, rig.cloud.sent[1].idemKey)
        XCTAssertEqual(home.sent.count, 1)
    }

    func testTheBudgetIsReadInThePersonsLocale() async {
        let model = await page([:])
        await model.changeBudget(text: " 12,5 ", locale: Locale(identifier: "de_DE"))
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workCap(usd: 12.5)])
    }

    func testABudgetThatIsNotAnAmountAboveZeroSaysSoAndIsNotSent() async {
        let model = await page([:])
        for text in ["0", "-3", "", "ten", "5 dollars"] {
            let sent = await model.changeBudget(text: text, locale: Locale(identifier: "en_US"))
            XCTAssertFalse(sent, text)
            XCTAssertEqual(model.error, "Enter an amount above zero.", text)
        }
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    func testAPausedCommissionOffersResume() async {
        let running = await page([:])
        XCTAssertFalse(running.isPaused)
        let paused = await page(["paused": true])
        XCTAssertTrue(paused.isPaused)
    }

    func testARefusedControlSaysWhy() async {
        let model = await page([:])
        rig.cloud.failNextSend(CloudError.noRepoAccess("needs push"))
        let refused = await model.cancel()
        XCTAssertFalse(refused)
        XCTAssertEqual(model.error, "Your GitHub account can't do this in that repo.")
    }

    func testInvolvementShowsTheNewLevelAtOnceAndSnapsBackWhenRefused() async {
        let model = await page(["autonomy": 3])
        XCTAssertEqual(model.involvement, 3)
        rig.cloud.holdSends()
        let change = Task { await model.setInvolvement(8) }
        await eventually("sent") { self.rig.cloud.sent.count == 1 }
        XCTAssertEqual(model.involvement, 8, "shown while it is on its way")
        rig.cloud.failNextSend(CloudError.noRepoAccess("needs push"))
        rig.cloud.releaseSends()
        let kept = await change.value
        XCTAssertFalse(kept)
        XCTAssertEqual(model.involvement, 3, "refused: back to the commission's own level")
        XCTAssertNotNil(model.error)
    }

    func testARequestedLevelIsDroppedOnceTheCommissionPublishesItsOwn() async throws {
        let model = await page(["autonomy": 3])
        await model.setInvolvement(8)
        XCTAssertEqual(model.requestedLevel, 8, "sent, and the Mac has not published yet")
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.work("w1", seq: 2, title: "Checkout", extra: ["autonomy": 8]).record))
        await eventually("the Mac's level") { model.work?.autonomy == 8 }
        XCTAssertEqual(model.involvement, 8)
        XCTAssertNil(model.requestedLevel)
    }

    func testAnotherLevelFromTheMacWinsOverTheRequest() async throws {
        let model = await page(["autonomy": 3])
        await model.setInvolvement(8)
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.work("w1", seq: 2, title: "Checkout", extra: ["autonomy": 5]).record))
        await eventually("the Mac's level") { model.work?.autonomy == 5 }
        XCTAssertEqual(model.involvement, 5)
        XCTAssertNil(model.requestedLevel)
    }

    func testCancelAndCloseAreRefusedOnAClosedCommission() async {
        let model = await page([:], phase: "delivered", status: "closed")
        let cancel = await model.cancel()
        let close = await model.close()
        XCTAssertFalse(cancel || close)
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    func testACancelledCommissionIsReadOnlyAndTakesNoControls() async {
        let model = await page([:], phase: "cancelled")
        XCTAssertTrue(model.isReadOnly)
        XCTAssertFalse(model.sections.contains(.decisions))
        XCTAssertFalse(model.sections.contains(.involvement))
        let resume = await model.resume()
        XCTAssertFalse(resume)
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    func testPlanWaitingBeatsAConflictingPhase() async {
        let plan: [String: Any] = ["plan_waiting": 3, "plan": ["version": 3, "body": "# Plan"]]
        let building = await page(plan, phase: "implementing")
        XCTAssertEqual(building.planWaiting?.version, 3)
        let budgetToo = await page(plan.merging(["budget_waiting": ["version": 4, "kind": "cap", "cap_usd": 5.0]]) { $1 },
                                   phase: "awaiting_approval")
        XCTAssertEqual(budgetToo.planWaiting?.version, 3, "both wait: the plan is still a plan")
    }

    func testWhatYouSentShowsWhetherOrNotDecisionsRemain() async {
        let model = await page([:])
        XCTAssertFalse(model.sections.contains(.decisions))
        XCTAssertFalse(model.sections.contains(.sent))
        await model.pause()
        XCTAssertEqual(Array(model.sections.prefix(1)), [.sent])
    }

    func testInvolvementOutsideOneToNineIsClamped() async {
        let model = await page([:])
        await model.setInvolvement(40)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workAutonomy(level: 9)])
    }

    // MARK: Activity

    private func ledger(_ n: Int) -> [[String: Any]] {
        (1...n).map { ["id": $0, "kind": "progress", "title": "Step \($0)", "body": "", "at": "2026-12-21T10:00:00Z"] }
    }

    func testActivityIsNewestFirstInPlainSentencesAndShowsFortyMore() async {
        rig = Rig(self)
        home = await rig.loadedHome(records: [Samples.work("w1", seq: 1, entries: ledger(100))])
        let model = CommissionModel(repo: Samples.shop, id: "w1", home: home)
        XCTAssertEqual(model.activityLines.count, 40)
        XCTAssertEqual(model.activityLines.first?.id, 100)
        XCTAssertEqual(model.moreActivity, 40)
        model.showMoreActivity()
        model.showMoreActivity()
        XCTAssertEqual(model.activityLines.count, 100)
        XCTAssertEqual(model.moreActivity, 0)
    }

    func testActivityFiltersNarrowTheFeedAndStartOverFromTheFirstPage() async {
        let entries = ledger(3) + [["id": 9, "kind": "owner_question", "title": "", "body": "Which?", "at": "2026-12-21T10:00:00Z"]]
        rig = Rig(self)
        home = await rig.loadedHome(records: [Samples.work("w1", seq: 1, entries: entries)])
        let model = CommissionModel(repo: Samples.shop, id: "w1", home: home)
        XCTAssertEqual(model.activityLines.count, 4)
        model.filters = [.messages]
        XCTAssertEqual(model.activityLines.map(\.id), [9])
    }

    // MARK: Bugs

    private static func bug(_ id: String, state: String, suggested: String = "", severity: String = "high", impact: String = "some") -> [String: Any] {
        ["id": id, "title": "Bug \(id)", "state": state, "severity": severity, "impact": impact, "fix_kind_suggested": suggested]
    }

    /// A pull request as an old Mac sends it, or with the state a current Mac publishes when `flags` are given.
    private static func pr(_ state: String = "open", _ flags: [String: Bool] = [:]) -> [String: Any] {
        let fields: [String: Any] = ["url": "https://github.com/octo/shop/pull/7", "number": 7, "state": state, "checks": "passing"]
        return ["pull_request": fields.merging(flags) { $1 }]
    }

    private static let current: [String: Bool] = ["draft": false, "merge_waiting": false, "mend_running": false]

    func testEachBugOffersWhatTheMacOffersForItsState() async {
        let bugs = ["open", "fixing", "awaiting_deploy", "fixed", "wont_fix", "duplicate"].map { Self.bug($0, state: $0) }
        let model = await page(["bugs": bugs])
        let by = Dictionary(uniqueKeysWithValues: model.work!.bugs.map { ($0.state, $0) })
        XCTAssertEqual(by.filter { $0.value.canStart }.keys.sorted(), ["open"])
        XCTAssertEqual(by.filter { $0.value.canReopen }.keys.sorted(), ["awaiting_deploy", "duplicate", "fixed", "wont_fix"])
        XCTAssertEqual(by.filter { $0.value.canMarkDeployed }.keys.sorted(), ["awaiting_deploy"])
    }

    func testReportingABugSendsTheWordsAndNeedsSome() async {
        let model = await page([:])
        let blank = await model.fileBug("  ")
        XCTAssertFalse(blank)
        XCTAssertTrue(rig.cloud.sent.isEmpty)
        let sent = await model.fileBug(" The cart empties ")
        XCTAssertTrue(sent)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.bugFile(description: "The cart empties")])
    }

    func testStartFixTakesTheSuggestedKindElseAnErrandAndOffersTheOther() async {
        let model = await page(["bugs": [Self.bug("a", state: "open", suggested: "commission"), Self.bug("b", state: "open"),
                                         Self.bug("c", state: "fixed")]])
        let bugs = model.work!.bugs
        XCTAssertEqual(bugs.map(\.suggestedFix), [.commission, .errand, .errand])
        let first = await model.startFix(bugs[0], as: bugs[0].suggestedFix)
        let second = await model.startFix(bugs[1], as: .commission)
        let refused = await model.startFix(bugs[2], as: .errand)
        XCTAssertTrue(first && second)
        XCTAssertFalse(refused, "only an open bug starts a fix")
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.bugStart(bugID: "a", as: .commission), .bugStart(bugID: "b", as: .commission)])
    }

    func testReopenAndMarkDeployedSendTheirActionsAndRefuseOtherStates() async {
        let model = await page(["bugs": [Self.bug("a", state: "awaiting_deploy"), Self.bug("b", state: "open")]])
        let bugs = model.work!.bugs
        let reopened = await model.reopen(bugs[0])
        let deployed = await model.markDeployed(bugs[0])
        let notReopened = await model.reopen(bugs[1])
        let notDeployed = await model.markDeployed(bugs[1])
        XCTAssertTrue(reopened && deployed)
        XCTAssertFalse(notReopened || notDeployed)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.bugReopen(bugID: "a"), .bugDeployed(bugID: "a")])
    }

    func testABudgetRefusalOfAFixShowsItsMessage() async {
        let model = await page(["bugs": [Self.bug("a", state: "open")]])
        rig.cloud.failNextSend(CloudError.noRepoAccess("over the budget"))
        let sent = await model.startFix(model.work!.bugs[0], as: .errand)
        XCTAssertFalse(sent)
        XCTAssertEqual(model.error, CloudLink.text(CloudError.noRepoAccess("over the budget")))
    }

    func testBugWordsFollowTheAudience() async {
        let extra: [String: Any] = ["bugs": [Self.bug("a", state: "awaiting_deploy", severity: "high", impact: "everyone")]]
        let engineer = await page(extra)
        XCTAssertEqual(engineer.bugLine(engineer.work!.bugs[0]), "Waiting for a deploy · High")
        let expert = await page(extra, audience: .domainExpert)
        XCTAssertEqual(expert.bugLine(expert.work!.bugs[0]), "Waiting for a deploy · Hits everyone")
    }

    func testAClosedCommissionTakesNoBugActions() async {
        let model = await page(["bugs": [Self.bug("a", state: "open")]], phase: "merged", status: "closed")
        let filed = await model.fileBug("x")
        let started = await model.startFix(model.work!.bugs[0], as: .errand)
        XCTAssertFalse(filed || started)
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    // MARK: Pull request

    func testReadyShowsForADraftOnly() async {
        for (phase, shown) in [("pr_open", true), ("draft_ready", true), ("in_review", false), ("tweaking", false)] {
            let model = await page(Self.pr(), phase: phase)
            XCTAssertEqual(model.canMarkReady, shown, phase)
        }
        let closedPR = await page(Self.pr("merged"), phase: "draft_ready")
        XCTAssertFalse(closedPR.canMarkReady)
        let ready = await page(Self.pr(), phase: "pr_open")
        let sent = await ready.markReady()
        XCTAssertTrue(sent)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workPRReady])
    }

    func testReadyAsksFirstOnlyWhenTheChecksAreNotGreen() async {
        func withChecks(_ checks: String) async -> CommissionModel {
            await page(["pull_request": ["url": "u", "number": 7, "state": "open", "checks": checks]], phase: "draft_ready")
        }
        for green in ["passing", "none", ""] {
            let model = await withChecks(green)
            XCTAssertNil(model.readyWarning, green)
        }
        let failing = await withChecks("failing")
        XCTAssertEqual(failing.readyWarning, "Its checks are failing. Mark it ready for review anyway?")
        let pending = await withChecks("pending")
        XCTAssertEqual(pending.readyWarning, "Its checks are still running. Mark it ready for review anyway?")
        XCTAssertTrue(rig.cloud.sent.isEmpty, "asking sends nothing; only markReady does")
        let confirmed = await pending.markReady()
        XCTAssertTrue(confirmed)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workPRReady])
    }

    func testADraftShowsReadyAndANonDraftDoesNot() async {
        let draft = await page(Self.pr("open", Self.current.merging(["draft": true]) { $1 }), phase: "pr_open")
        XCTAssertTrue(draft.canMarkReady)
        let notDraft = await page(Self.pr("open", Self.current), phase: "pr_open")
        XCTAssertFalse(notDraft.canMarkReady, "the Mac read it out of draft, so the phase alone does not show Ready")
        let inReview = await page(Self.pr("open", Self.current.merging(["draft": true]) { $1 }), phase: "in_review")
        XCTAssertFalse(inReview.canMarkReady, "as on the Mac, only while the commission waits on the owner")
    }

    func testAMergeAskedForOnTheMacShowsCancelMergeOnThePhone() async {
        let model = await page(Self.pr("open", Self.current.merging(["merge_waiting": true]) { $1 }), phase: "in_review")
        XCTAssertNil(model.lastCommand, "this phone asked for nothing")
        XCTAssertTrue(model.mergeWaiting)
        XCTAssertFalse(model.canMerge)
        let cancelled = await model.cancelMerge()
        XCTAssertTrue(cancelled)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workPRMergeCancel])
    }

    func testTheMacsMergeStateWinsOverThisPhonesLastCommand() async {
        let model = await page(Self.pr("open", Self.current), phase: "in_review")
        let merged = await model.mergePullRequest()
        XCTAssertTrue(merged)
        await eventually("the merge is this phone's last command") { model.lastCommand?.action == .workPRMerge }
        XCTAssertFalse(model.mergeWaiting, "the Mac says no merge waits, so it was cancelled or done elsewhere")
        XCTAssertTrue(model.canMerge)
    }

    func testARunningMendHidesMendAndSaysWhy() async {
        let mending = Self.current.merging(["mend_running": true]) { $1 }
        let running = await page(Self.pr("open", mending), phase: "in_review")
        XCTAssertEqual(running.mendBlockedText, "A Mend run is already working on it.")
        XCTAssertFalse(running.canMend)
        let idle = await page(Self.pr("open", Self.current), phase: "in_review")
        XCTAssertNil(idle.mendBlockedText)
        XCTAssertTrue(idle.canMend)
    }

    func testMendSaysWhyItIsBlockedInTheMacsOrder() async {
        let mending = Self.current.merging(["mend_running": true]) { $1 }
        let merged = await page(Self.pr("merged", mending), phase: "tweaking")
        XCTAssertEqual(merged.mendBlockedText, "The pull request is no longer open.")
        XCTAssertFalse(merged.canMend)
        let tweaking = await page(Self.pr("open", mending), phase: "tweaking")
        XCTAssertEqual(tweaking.mendBlockedText, "Changes are being made to this pull request.")
        let closed = await page(Self.pr("open", mending), phase: "in_review", status: "closed")
        XCTAssertNil(closed.mendBlockedText, "a closed commission offers no Mend to explain")
        let none = await page([:], phase: "done")
        XCTAssertNil(none.mendBlockedText)
        XCTAssertFalse(none.canMend)
    }

    func testAnOldMacWithoutThePullRequestStateFallsBackToThePhase() async {
        let draftReady = await page(Self.pr(), phase: "draft_ready")
        XCTAssertTrue(draftReady.canMarkReady)
        XCTAssertNil(draftReady.mendBlockedText)
        XCTAssertTrue(draftReady.canMend)
        let inReview = await page(Self.pr(), phase: "in_review")
        XCTAssertFalse(inReview.mergeWaiting)
        XCTAssertTrue(inReview.canMerge)
    }

    func testMergeShowsInReviewAndWaitsOnceAskedOnAnOldMac() async {
        let model = await page(Self.pr(), phase: "in_review")
        XCTAssertTrue(model.canMerge)
        XCTAssertFalse(model.mergeWaiting)
        let merged = await model.mergePullRequest()
        XCTAssertTrue(merged)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workPRMerge])
        await eventually("the merge waits") { model.mergeWaiting }
        XCTAssertFalse(model.canMerge)
        let cancelled = await model.cancelMerge()
        XCTAssertTrue(cancelled)
        XCTAssertEqual(rig.cloud.sent.map(\.action).last, .workPRMergeCancel)
    }

    func testRetryShowsOnlyWhenTheWorkIsDoneAndHasNoPullRequest() async {
        let failed = await page([:], phase: "done")
        XCTAssertTrue(failed.canRetryPullRequest)
        XCTAssertTrue(failed.sections.contains(.pullRequest))
        let retried = await failed.retryPullRequest()
        XCTAssertTrue(retried)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workPRRetry])
        let opened = await page(Self.pr(), phase: "done")
        XCTAssertFalse(opened.canRetryPullRequest)
        let building = await page([:], phase: "implementing")
        XCTAssertFalse(building.canRetryPullRequest)
        XCTAssertFalse(building.sections.contains(.pullRequest))
    }

    func testMendSendsTheFixAndNoteAndWaitsOutATweakRound() async {
        let model = await page(Self.pr(), phase: "in_review")
        XCTAssertTrue(model.canMend)
        let sent = await model.mend(fix: .ci, note: " use the cache ")
        XCTAssertTrue(sent)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workMend(fix: .ci, note: "use the cache")])
        let tweaking = await page(Self.pr(), phase: "tweaking")
        XCTAssertFalse(tweaking.canMend)
    }

    func testMendSendsTheChosenModel() async {
        let model = await page(Self.pr(), phase: "in_review")
        let sent = await model.mend(fix: .both, note: "", model: "sonnet")
        XCTAssertTrue(sent)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workMend(fix: .both, note: "", model: "sonnet")])
    }

    func testTheMendModelsComeFromTheMacThatRunsTheCommissionWhenItIsTheirs() async {
        rig = Rig(self)
        rig.cloud.answerOptions()
        home = await rig.loadedHome(machines: [Samples.machine("m-alice", name: "Studio", repos: [Samples.shop])],
                                    records: [Samples.work("w1", seq: 1, phase: "in_review", extra: Self.pr())])
        let model = CommissionModel(repo: Samples.shop, id: "w1", home: home)
        await model.loadOptions()
        XCTAssertEqual(rig.cloud.sent.first?.target, "m-alice")
        XCTAssertEqual(model.options.models.map(\.id), ["opus", "sonnet", "grok-4"])
    }

    func testACommissionOfAnotherPersonsMacAsksNoOne() async {
        let model = await page(Self.pr(), phase: "in_review")
        rig.cloud.answerOptions()
        await model.loadOptions()
        XCTAssertEqual(rig.cloud.sent.map(\.target), ["m1"], "m-alice is not one of this person's Macs; only m1 is asked, for its policy")
        XCTAssertEqual(model.options.models, [], "only the Mac's default model is offered")
    }

    func testAClosedCommissionTakesNoPullRequestActions() async {
        let model = await page(Self.pr(), phase: "in_review", status: "closed")
        let results = [await model.markReady(), await model.mergePullRequest(), await model.mend(fix: .both, note: "")]
        XCTAssertEqual(results, [false, false, false])
        XCTAssertFalse(model.canMerge || model.canMend)
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    // MARK: Presence

    func testTheFacesAreThePeopleLookingAtThisCommissionButNotThisPhone() async throws {
        let model = await page([:])
        let feed = try await unwrap(rig.openFeed())
        let bob = Samples.viewer("bob", device: .phone, id: "w1")
        let mine = Samples.viewer("alice", device: .phone, id: "w1", machineID: home.deviceID)
        let other = Samples.viewer("carol", id: "w2")
        feed.continuation.yield(.presence([bob, mine, other]))
        await eventually("the faces") { model.viewers == [bob] }
    }

    // MARK: Pieces, restart and dials

    private static let pieceList: [String: Any] = ["pieces": [
        ["id": "p1", "title": "Cart", "state": "merged", "model": "opus"],
        ["id": "p2", "title": "Pay", "state": "failed", "model": "sonnet"],
        ["id": "p3", "title": "Ship", "state": "blocked", "model": "sonnet"],
        ["id": "p4", "title": "Mail", "state": "building", "model": "sonnet"],
        ["id": "p5", "title": "Docs", "state": "ready", "model": "sonnet"],
    ]]

    /// A commission on a Mac of the signed-in person (alice) or of another; the Mac lists its models when it is alice's.
    private func piecesPage(owner: String = "alice", audience: UserAudience = .engineer) async -> CommissionModel {
        rig = Rig(self)
        rig.cloud.answerOptions()
        home = await rig.loadedHome(machines: [Samples.machine("m-\(owner)", name: "Studio", repos: [Samples.shop])],
                                    records: [Samples.work("w1", seq: 1, login: owner, extra: Self.pieceList)])
        let model = CommissionModel(repo: Samples.shop, id: "w1", home: home, audience: audience)
        await model.loadOptions()
        return model
    }

    private func piece(_ model: CommissionModel, _ id: String) throws -> CloudPiece {
        try XCTUnwrap(model.work?.pieces.first { $0.id == id })
    }

    func testEachPieceOffersWhatItsStatusAllows() async throws {
        let model = await piecesPage()
        let offered = try ["p1", "p2", "p3", "p4", "p5"].map { model.controls(for: try piece(model, $0)) }
        XCTAssertEqual(offered.map(\.canReroute), [false, true, true, false, true], "until a builder works on it")
        XCTAssertEqual(offered.map(\.canRetry), [false, true, true, false, false], "failed or blocked")
        XCTAssertEqual(offered.map(\.canSkip), [false, true, true, false, false])
        XCTAssertEqual(offered.map(\.canRestartBuilder), [false, false, false, true, false], "a builder is working")
    }

    func testWithoutTheMacsModelsThereIsNoBuilderToPick() async throws {
        let model = await page(Self.pieceList)
        rig.cloud.answerOptions()
        await model.loadOptions()
        let failed = try piece(model, "p2")
        XCTAssertFalse(model.controls(for: failed).canReroute)
        XCTAssertTrue(model.controls(for: failed).canRetry)
        let routed = await model.route(failed, model: "opus")
        XCTAssertFalse(routed)
        XCTAssertTrue(rig.cloud.sent.filter { $0.action != .machineOptions(repo: Samples.shop) }.isEmpty, "no route is sent")
    }

    func testRoutingSendsTheModelAndAnEffortItTakes() async throws {
        let model = await piecesPage()
        let failed = try piece(model, "p2")
        let routed = await model.route(failed, model: "opus", effort: "high")
        XCTAssertTrue(routed)
        let again = await model.route(failed, model: "grok-4", effort: "xhigh")
        XCTAssertTrue(again)
        let unlisted = await model.route(failed, model: "gpt-9")
        XCTAssertFalse(unlisted, "only the Mac's models")
        let commands = rig.cloud.sent.filter { $0.action != .machineOptions(repo: Samples.shop) }
        XCTAssertEqual(commands.map(\.action), [.workPieceRoute(piece: "p2", model: "opus", effort: "high"),
                                                .workPieceRoute(piece: "p2", model: "grok-4", effort: "")],
                       "an effort the model's tool does not take is left out")
        XCTAssertTrue(commands.allSatisfy { $0.target == "w1" && $0.repo == Samples.shop })
        let building = try piece(model, "p4")
        let late = await model.route(building, model: "opus")
        XCTAssertFalse(late)
        XCTAssertEqual(rig.cloud.sent.filter { $0.action != .machineOptions(repo: Samples.shop) }.count, 2)
    }

    func testRetryIsOnlyForAFailedOrBlockedPiece() async throws {
        let model = await piecesPage()
        let results = [await model.retry(try piece(model, "p2")), await model.retry(try piece(model, "p3")),
                       await model.retry(try piece(model, "p1")), await model.retry(try piece(model, "p4"))]
        XCTAssertEqual(results, [true, true, false, false])
        XCTAssertEqual(rig.cloud.sent.map(\.action).filter { $0 != .machineOptions(repo: Samples.shop) },
                       [.workPieceRetry(piece: "p2"), .workPieceRetry(piece: "p3")])
    }

    func testTheOwnerSkipsAStuckPieceOnly() async throws {
        let model = await piecesPage()
        XCTAssertTrue(model.isOwner)
        let skipped = await model.skip(try piece(model, "p3"))
        let running = await model.skip(try piece(model, "p4"))
        XCTAssertEqual([skipped, running], [true, false])
        XCTAssertEqual(rig.cloud.sent.map(\.action).last, .workPieceSkip(piece: "p3"))
        XCTAssertEqual(rig.cloud.sent.filter { $0.action == .workPieceSkip(piece: "p4") }.count, 0)
    }

    func testATeammateSeesNoSkipAndSendsNone() async throws {
        let model = await piecesPage(owner: "bob")
        XCTAssertFalse(model.isOwner)
        let failed = try piece(model, "p2")
        XCTAssertTrue(model.controls(for: failed).canRetry, "retry stays for anyone who may send work commands")
        XCTAssertFalse(model.controls(for: failed).canSkip)
        let skipped = await model.skip(failed)
        XCTAssertFalse(skipped)
        XCTAssertTrue(rig.cloud.sent.filter { $0.action != .machineOptions(repo: Samples.shop) }.isEmpty)
    }

    func testTheCloudsOwnerOnlyRefusalOfASkipIsShown() async throws {
        let model = await piecesPage()
        rig.cloud.failNextSend(CloudError.ownerOnly("only the owner"))
        let skipped = await model.skip(try piece(model, "p2"))
        XCTAssertFalse(skipped)
        XCTAssertEqual(model.error, "Only the commission's owner can skip a piece.")
    }

    func testAClosedCommissionOffersNoPieceControls() async throws {
        rig = Rig(self)
        rig.cloud.answerOptions()
        home = await rig.loadedHome(machines: [Samples.machine("m-alice", name: "Studio", repos: [Samples.shop])],
                                    records: [Samples.work("w1", seq: 1, status: "closed", extra: Self.pieceList)])
        let model = CommissionModel(repo: Samples.shop, id: "w1", home: home)
        await model.loadOptions()
        let failed = try piece(model, "p2")
        XCTAssertEqual(model.controls(for: failed), .init(canReroute: false, canRetry: false, canSkip: false, canRestartBuilder: false))
        let results = [await model.retry(failed), await model.skip(failed), await model.restart(.manager)]
        XCTAssertEqual(results, [false, false, false])
        XCTAssertEqual(rig.cloud.sent.filter { $0.action != .machineOptions(repo: Samples.shop) }.count, 0)
    }

    func testRestartingTheMasterAndABuilder() async throws {
        let model = await page(Self.pieceList)
        let master = await model.restart(.manager)
        let builder = await model.restart(.worker(piece: "p4"))
        XCTAssertTrue(master && builder)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.workRestart(.manager), .workRestart(.worker(piece: "p4"))])
        XCTAssertEqual(Samples.args(.workRestart(.worker(piece: "p4")))["role"] as? String, "worker")
        XCTAssertEqual(CommissionModel.restartTitle(.manager), "Restart Master")
        XCTAssertEqual(CommissionModel.restartTitle(.worker(piece: "p4")), "Restart Builder")
        XCTAssertEqual(model.restartQuestion(.manager), "Restart Master for \u{201C}Checkout\u{201D}?")
    }

    func testARefusedRestartSaysWhy() async {
        let model = await page(Self.pieceList)
        rig.cloud.failNextSend(CloudError.noRepoAccess("needs push"))
        let restarted = await model.restart(.manager)
        XCTAssertFalse(restarted)
        XCTAssertEqual(model.error, "Your GitHub account can't do this in that repo.")
    }

    // MARK: Skip

    private func skipPage(_ pieces: [[String: Any]]) async -> CommissionModel {
        rig = Rig(self)
        rig.cloud.answerOptions()
        home = await rig.loadedHome(machines: [Samples.machine("m-alice", name: "Studio", repos: [Samples.shop])],
                                    records: [Samples.work("w1", seq: 1, extra: ["pieces": pieces])])
        return CommissionModel(repo: Samples.shop, id: "w1", home: home)
    }

    func testTheSkipConfirmationNamesWhatWaitsOnThePiece() async throws {
        let model = await skipPage([
            ["id": "a", "title": "Backend", "state": "failed"],
            ["id": "b", "title": "Tests", "state": "planned", "depends_on": ["a"]],
            ["id": "c", "title": "Docs", "state": "ready", "depends_on": ["a", "b"]],
            ["id": "d", "title": "Done one", "state": "merged", "depends_on": ["a"]],
            ["id": "e", "title": "Apart", "state": "ready", "depends_on": ["d"]],
        ])
        let left = "What it has done so far is left behind"
        XCTAssertEqual(model.skipWarning(try piece(model, "a")), left + ", and Tests and Docs will go ahead without it.",
                       "unfinished dependents only")
        XCTAssertEqual(model.skipWarning(try piece(model, "b")), left + ", and Docs will go ahead without it.")
        XCTAssertEqual(model.skipWarning(try piece(model, "c")), left + ".")
    }

    func testSeveralDependentsAreListedWithCommasAndAnAnd() async throws {
        let model = await skipPage([
            ["id": "a", "title": "Backend", "state": "blocked"],
            ["id": "b", "title": "Tests", "state": "planned", "depends_on": ["a"]],
            ["id": "c", "title": "Docs", "state": "planned", "depends_on": ["a"]],
            ["id": "d", "title": "Site", "state": "planned", "depends_on": ["a"]],
        ])
        XCTAssertEqual(model.skipWarning(try piece(model, "a")),
                       "What it has done so far is left behind, and Tests, Docs and Site will go ahead without it.")
    }

    // MARK: Dials

    private static let balanced = Samples.dials(["code_review": 5, "test_level": 5])

    /// A commission of the person's own Mac, at level 5, with the dials the Mac published and the policy its Mac sent.
    private func dialsPage(published: [String: Int]? = balanced, policy: [String: Any]? = Samples.policy,
                           audience: UserAudience = .engineer) async -> CommissionModel {
        rig = Rig(self)
        rig.cloud.answerOptions(policy: policy)
        var extra: [String: Any] = ["autonomy": 5]
        extra["dials"] = published
        home = await rig.loadedHome(machines: [Samples.machine("m-alice", name: "Studio", repos: [Samples.shop])],
                                    records: [Samples.work("w1", seq: 1, extra: extra)])
        let model = CommissionModel(repo: Samples.shop, id: "w1", home: home, audience: audience)
        await model.loadOptions()
        return model
    }

    private var commands: [StubCloud.Sent] { rig.cloud.sent.filter { $0.action != .machineOptions(repo: Samples.shop) } }

    private func dialsCommand(_ changes: [String: Int], level: Int = 5) -> CloudAction {
        .workAutonomy(level: level, dials: WorkDials(values: Samples.dials(changes).merging(["code_review": 5, "test_level": 5]) { $1 }))
    }

    func testTheEditorStartsFromTheDialsTheMacPublishedWithTheMacsWords() async throws {
        let model = await dialsPage(published: Samples.dials(["discovery": 4, "code_review": 5, "test_level": 5]))
        XCTAssertTrue(model.dialsEditable)
        XCTAssertEqual(model.dials?["discovery"], 4)
        XCTAssertEqual(model.dials?["supervision"], 3)
        XCTAssertEqual(model.dialDefinitions.map(\.id), WorkDials.tunableIDs, "only the dials the person can fine-tune")
        XCTAssertEqual(model.dialDefinitions.first?.label, "Label of discovery")
        XCTAssertEqual(model.dialDefinitions.first?.position(4)?.description, "Sentence of discovery 4")
        XCTAssertEqual(model.dialsCaption, "Custom (from Balanced)")
        XCTAssertEqual(model.involvementChoice, .fineTune)
        XCTAssertTrue(model.dialsAreFineTuned)
        XCTAssertTrue(commands.isEmpty, "looking sends nothing")
    }

    func testDialsAtThePresetAreNotFineTuned() async {
        let model = await dialsPage()
        XCTAssertEqual(model.dialsCaption, "Starting from Balanced")
        XCTAssertEqual(model.involvementChoice, .preset)
        XCTAssertFalse(model.dialsAreFineTuned)
    }

    func testTheEditorIsReadOnlyWhenTheMacPublishedNoDials() async {
        let model = await dialsPage(published: nil)
        await expectNothingChanges(model)
        XCTAssertNil(model.dials)
    }

    func testTheEditorIsReadOnlyWhenNoMacSentItsPolicy() async {
        let model = await dialsPage(policy: nil)
        await expectNothingChanges(model)
    }

    func testTheEditorIsReadOnlyWhenThePolicyHasNoDialsOrNoPresets() async {
        var noDials = Samples.policy
        noDials["dials"] = [[String: Any]]()
        var noPresets = Samples.policy
        noPresets["presets"] = [[String: Any]]()
        for policy in [noDials, noPresets] {
            let model = await dialsPage(policy: policy)
            await expectNothingChanges(model)
        }
    }

    private func expectNothingChanges(_ model: CommissionModel, file: StaticString = #filePath, line: UInt = #line) async {
        XCTAssertFalse(model.dialsEditable, file: file, line: line)
        let moved = await model.setDial("discovery", to: 5)
        let reset = await model.resetDials()
        XCTAssertFalse(moved || reset, file: file, line: line)
        XCTAssertTrue(commands.isEmpty, "nothing is sent from what is not known", file: file, line: line)
    }

    func testAnotherOfThePersonsMacsGivesThePolicyWhenTheCommissionsMacIsNotTheirs() async {
        rig = Rig(self)
        rig.cloud.answerOptions(policy: Samples.policy)
        home = await rig.loadedHome(machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop])],
                                    records: [Samples.work("w1", seq: 1, login: "bob", extra: ["autonomy": 5, "dials": Self.balanced])])
        let model = CommissionModel(repo: Samples.shop, id: "w1", home: home)
        await model.loadOptions()
        XCTAssertEqual(rig.cloud.sent.map(\.target), ["m1"], "bob's Mac is not asked")
        XCTAssertTrue(model.dialsEditable)
        XCTAssertEqual(model.dialsCaption, "Starting from Balanced")
    }

    func testMovingADialSendsTheLevelAndAllTheDialsAsPublished() async {
        let model = await dialsPage()
        let moved = await model.setDial("supervision", to: 5)
        XCTAssertTrue(moved)
        XCTAssertEqual(commands.map(\.action), [dialsCommand(["supervision": 5])])
        XCTAssertEqual(model.dials?["supervision"], 5, "shown at once")
        XCTAssertTrue(model.dialsAreFineTuned)
        let same = await model.setDial("supervision", to: 5)
        XCTAssertFalse(same)
        XCTAssertEqual(commands.count, 1)
    }

    func testBackAtThePresetNoDialsAreSent() async throws {
        let model = await dialsPage(published: Samples.dials(["discovery": 4, "code_review": 5, "test_level": 5]))
        let moved = await model.setDial("discovery", to: 3)
        XCTAssertTrue(moved)
        XCTAssertEqual(commands.map(\.action), [.workAutonomy(level: 5, dials: nil)], "the preset applies as it is")
        XCTAssertNil(Samples.args(try XCTUnwrap(commands.first?.action))["dials"])
    }

    func testOnlyTheTunableDialsMove() async {
        let model = await dialsPage()
        let review = await model.setDial("code_review", to: 1)
        let testing = await model.setDial("test_level", to: 1)
        let unknown = await model.setDial("mood", to: 1)
        XCTAssertFalse(review || testing || unknown)
        XCTAssertTrue(commands.isEmpty)
    }

    func testADialSnapsBackToThePublishedOnesWhenTheCloudRefuses() async {
        let model = await dialsPage()
        rig.cloud.failNextSend(CloudError.noRepoAccess("needs push"))
        let moved = await model.setDial("discovery", to: 1)
        XCTAssertFalse(moved)
        XCTAssertEqual(model.dials, WorkDials(values: Self.balanced))
        XCTAssertNotNil(model.error)
    }

    func testADialTheMacTurnsDownSnapsBack() async throws {
        let model = await dialsPage()
        await model.setDial("requirements", to: 5)
        XCTAssertEqual(model.dials?["requirements"], 5)
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish(try XCTUnwrap(model.lastCommand).id, .rejected, message: "closed")))
        await eventually("turned down") { model.lastCommand?.status == .rejected }
        XCTAssertEqual(model.dials?["requirements"], 3, "the dials the Mac published")
    }

    func testTwoQuickChangesWithTheFirstRefusedEndOnTheSecond() async throws {
        let model = await dialsPage()
        await model.setDial("discovery", to: 5)
        let first = try XCTUnwrap(model.lastCommand).id
        await model.setDial("supervision", to: 1)
        XCTAssertEqual(commands.count, 2)
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish(first, .rejected, message: "busy")))
        await eventually("the first is refused") { self.home.sent.contains { $0.id == first && $0.status == .rejected } }
        XCTAssertEqual(model.dials?["supervision"], 1, "the second change survives")
        let second = try XCTUnwrap(model.lastCommand).id
        feed.continuation.yield(.commandResult(rig.cloud.finish(second, .rejected, message: "busy")))
        await eventually("both refused") { model.dials == WorkDials(values: Self.balanced) }
    }

    func testTheMacPublishingItsDialsEndsTheRequest() async throws {
        let model = await dialsPage()
        await model.setDial("discovery", to: 5)
        let feed = try await unwrap(rig.openFeed())
        let now = Samples.dials(["discovery": 2, "code_review": 5, "test_level": 5])
        feed.continuation.yield(.record(Samples.work("w1", seq: 2, extra: ["autonomy": 5, "dials": now]).record))
        await eventually("published") { model.work?.dials?["discovery"] == 2 }
        XCTAssertEqual(model.dials?["discovery"], 2, "what the Mac publishes wins over the request")
    }

    func testTheRequestsEndWhenTheMacPublishesItsDials() async throws {
        let model = await dialsPage()
        for (id, value) in [("discovery", 5), ("supervision", 1), ("plan_detail", 2)] { await model.setDial(id, to: value) }
        XCTAssertEqual(model.dialChangesWaiting, 3, "all three wait for the Mac")
        let feed = try await unwrap(rig.openFeed())
        let now = Samples.dials(["discovery": 5, "supervision": 1, "plan_detail": 2, "code_review": 5, "test_level": 5])
        feed.continuation.yield(.record(Samples.work("w1", seq: 2, extra: ["autonomy": 5, "dials": now]).record))
        await eventually("published") { model.work?.dials?["plan_detail"] == 2 }
        XCTAssertEqual(model.dialChangesWaiting, 0, "nothing is kept once the Mac has published")
        XCTAssertEqual(model.dials, WorkDials(values: now))
    }

    func testARefusedResetShowsThePublishedFineTuningAgain() async throws {
        let model = await dialsPage(published: Samples.dials(["discovery": 4, "code_review": 5, "test_level": 5]))
        await model.resetDials()
        XCTAssertFalse(model.dialsAreFineTuned, "shown at once")
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish(try XCTUnwrap(model.lastCommand).id, .rejected, message: "closed")))
        await eventually("turned down") { model.lastCommand?.status == .rejected }
        XCTAssertEqual(model.dials?["discovery"], 4)
        XCTAssertTrue(model.dialsAreFineTuned)
        XCTAssertEqual(model.dialChangesWaiting, 0)
    }

    func testAResetTheCloudRefusesShowsThePublishedFineTuningAgain() async {
        let model = await dialsPage(published: Samples.dials(["discovery": 4, "code_review": 5, "test_level": 5]))
        rig.cloud.failNextSend(CloudError.noRepoAccess("needs push"))
        let reset = await model.resetDials()
        XCTAssertFalse(reset)
        XCTAssertEqual(model.dials?["discovery"], 4)
        XCTAssertNotNil(model.error)
    }

    func testResettingGoesBackToThePresetWithoutDials() async {
        let model = await dialsPage(published: Samples.dials(["discovery": 4, "code_review": 5, "test_level": 5]))
        let reset = await model.resetDials()
        XCTAssertTrue(reset)
        XCTAssertEqual(commands.map(\.action), [.workAutonomy(level: 5)])
        XCTAssertFalse(model.dialsAreFineTuned)
        XCTAssertEqual(model.dials, WorkDials(values: Self.balanced))
        let again = await model.resetDials()
        XCTAssertFalse(again, "nothing to reset")
    }

    func testEngineersGetTheDialsAndDomainExpertsChooseBetweenPresetAndDials() async {
        let engineer = await page([:])
        let expert = await page([:], audience: .domainExpert)
        XCTAssertEqual(engineer.involvementLayout, .dialsOnly)
        XCTAssertEqual(expert.involvementLayout, .presetOrFineTune)
    }
}
