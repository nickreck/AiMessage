import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class HomeModelTests: XCTestCase {
    func testTheReposAreTheOnesTheMacsSyncAndTheOnesAdded() async {
        let rig = Rig(self)
        let other = CloudRepo("bob/tools")!
        rig.credentials.saveAddedRepos([Samples.docs, Samples.shop])
        let home = await rig.loadedHome(machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop, other]),
                                                   Samples.machine("m2", name: "Laptop", repos: [Samples.shop])])
        XCTAssertEqual(home.repos, [other, Samples.docs, Samples.shop])
        XCTAssertNil(home.error)
        XCTAssertTrue(home.loaded)
        for repo in home.repos {
            XCTAssertTrue(rig.cloud.calls.contains("records \(repo) after=0 limit=500 ghu_old"), "\(repo)'s records")
            let feed = await rig.openFeed(repo)
            XCTAssertEqual(feed?.after, "0", "\(repo)'s feed carries on from the records read")
        }
        XCTAssertEqual(home.machines(syncing: other).map(\.machineID), ["m1"])
        XCTAssertEqual(home.machines(syncing: Samples.shop).map(\.machineID), ["m1", "m2"])
        XCTAssertEqual(home.machines(syncing: Samples.docs), [], "an added repo has no Mac of the person's")
    }

    func testRecordsAreSortedIntoNeedsYouCommissionsAndErrands() async {
        let rig = Rig(self)
        let home = await rig.loadedHome(records: [
            Samples.work("w1", seq: 1, title: "Quiet", updated: "2026-12-21T09:00:00Z"),
            Samples.work("w2", seq: 2, title: "Asks", questions: [Samples.question(entry: 7, "Which provider?")]),
            Samples.work("w3", seq: 3, title: "Plan", phase: "awaiting_approval", plan: 2),
            Samples.work("w4", seq: 4, title: "Gone", phase: "merged", status: "closed"),
            Samples.work("w5", seq: 5, title: "Newer", updated: "2026-12-21T11:00:00Z"),
            Samples.session("s1", seq: 6, name: "Footer", status: "approval"),
            Samples.session("s2", seq: 7, name: "Header", status: "working"),
            Samples.session("s3", seq: 8, name: "Builder", status: "working", workID: "w1"),
            Samples.session("s4", seq: 9, name: "Done", status: "finished", updated: "2026-12-21T12:00:00Z"),
            Samples.chat("s2", 0, seq: 10, parts: [["type": "text", "text": "hi"]]),
        ])
        XCTAssertEqual(home.sections.needsYou.map(\.title), ["Asks", "Plan", "Footer"])
        XCTAssertEqual(home.sections.needsYou.map(\.needsYou), [1, 1, 1])
        XCTAssertEqual(home.sections.commissions.map(\.title), ["Newer", "Quiet"], "newest first; closed ones left out")
        XCTAssertEqual(home.sections.errands.map(\.title), ["Header", "Done"],
                       "a commission's own sessions show on its page; working before finished")
        let row = home.sections.commissions[1]
        XCTAssertEqual(row.subtitle, "octo/shop · alice · Building")
        XCTAssertEqual(home.sections.errands[0].subtitle, "octo/shop · alice · Working")
    }

    func testPagesAreReadToTheEnd() async {
        let rig = Rig(self)
        rig.cloud.answerMachines([Samples.machine("m1", name: "Studio", repos: [Samples.shop])])
        rig.cloud.store((1...5).map { Samples.work("w\($0)", seq: Int64($0)) }, in: Samples.shop)
        let home = rig.home(pageSize: 2)
        await home.reload()
        XCTAssertEqual(rig.cloud.calls.filter { $0.hasPrefix("records") },
                       ["records octo/shop after=0 limit=2 ghu_old", "records octo/shop after=2 limit=2 ghu_old",
                        "records octo/shop after=4 limit=2 ghu_old"])
        XCTAssertEqual(home.sections.commissions.count, 5)
        XCTAssertEqual(home.mirrors[Samples.shop]?.seq, 5)

        await home.reload()
        XCTAssertEqual(rig.cloud.calls.filter { $0.hasPrefix("records") }.last, "records octo/shop after=5 limit=2 ghu_old",
                       "a reload reads only what is new")
    }

    func testAFeedRecordUpdatesHome() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome(records: [Samples.work("w1", seq: 1, title: "Checkout")])
        XCTAssertEqual(home.sections.commissions.map(\.title), ["Checkout"])
        let feed = try await unwrap(rig.openFeed())

        feed.continuation.yield(.record(Samples.work("w1", seq: 2, title: "Checkout",
                                                     questions: [Samples.question(entry: 7, "Which provider?")]).record))
        await eventually("the question shows") { home.sections.needsYou.map(\.itemID) == ["w1"] }
        XCTAssertTrue(home.sections.commissions.isEmpty)

        feed.continuation.yield(.record(Samples.record("work", "w1", seq: 3, body: nil).record))
        await eventually("the deleted commission goes") { home.sections.isEmpty }

        feed.continuation.yield(.record(Samples.work("w1", seq: 2, title: "Checkout").record))
        feed.continuation.yield(.record(Samples.session("s1", seq: 4).record))
        await eventually("the next record") { home.sections.errands.count == 1 }
        XCTAssertTrue(home.sections.commissions.isEmpty, "an older write does not bring a deleted record back")
        XCTAssertEqual(home.mirrors[Samples.shop]?.seq, 4)
    }

    func testACommandShowsPendingThenDone() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome(records: [Samples.work("w1", seq: 1)])
        let feed = try await unwrap(rig.openFeed())

        let sent = try await home.send(.workApprove(version: 2), to: "w1", in: Samples.shop, about: "Approve the plan of Checkout")
        XCTAssertEqual(home.sent.map(\.statusText), ["Waiting for the Mac that runs it…"])
        XCTAssertEqual(home.latest(for: "w1", in: Samples.shop)?.id, sent.id)
        XCTAssertNil(home.latest(for: "w1", in: Samples.docs))

        feed.continuation.yield(.commandResult(rig.cloud.finish(sent.id, .done)))
        await eventually("the result") { home.sent.first?.status == .done }
        XCTAssertEqual(home.sent.first?.statusText, "Done")
        XCTAssertEqual(home.sent.count, 1)
    }

    func testARejectedCommandShowsItsMessage() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome()
        let feed = try await unwrap(rig.openFeed())
        let sent = try await home.send(.workAnswer(entry: 7, text: "Stripe"), to: "w1", in: Samples.shop, about: "Answer")

        feed.continuation.yield(.commandResult(rig.cloud.finish(sent.id, .rejected, message: "question #7 is already answered")))
        await eventually("the result") { home.sent.first?.status == .rejected }
        XCTAssertEqual(home.sent.first?.statusText, "Turned down: question #7 is already answered")

        let failed = try await home.send(.workMessage(text: "hi"), to: "w1", in: Samples.shop, about: "Message")
        feed.continuation.yield(.commandResult(rig.cloud.finish(failed.id, .failed, message: "the Mac restarted before it ran this")))
        await eventually("the failure") { home.sent.first?.status == .failed }
        XCTAssertEqual(home.sent.first?.statusText, "Didn't work: the Mac restarted before it ran this")
    }

    func testResultsMissedWhileTheFeedWasDownAreAskedFor() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome()
        let feed = try await unwrap(rig.openFeed())
        let sent = try await home.send(.workMessage(text: "hi"), to: "w1", in: Samples.shop, about: "Message")
        feed.continuation.yield(.dropped(nil))
        await eventually("reconnecting") { home.connection == .reconnecting }
        rig.cloud.finish(sent.id, .done)

        feed.continuation.yield(.connected)
        await eventually("the result asked for") { home.sent.first?.status == .done }
        XCTAssertTrue(rig.cloud.calls.contains("command \(sent.id) ghu_old"))
        XCTAssertEqual(home.connection, .connected)
    }

    func testALookupTheCloudRefusesForGoodMarksTheCommandFailed() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome()
        let feed = try await unwrap(rig.openFeed())
        let sent = try await home.send(.workMessage(text: "hi"), to: "w1", in: Samples.shop, about: "Message")
        rig.cloud.failLookups(CloudError.notFound("no such command"))

        feed.continuation.yield(.connected)
        await eventually("failed") { home.sent.first?.status == .failed }
        XCTAssertEqual(home.sent.first?.statusText, "Didn't work: It's no longer there.")
        let again = try await home.send(.workMessage(text: "hi"), to: "w1", in: Samples.shop, about: "Message")
        XCTAssertNotEqual(again.idemKey, sent.idemKey, "a failed command is not sent again under its key")
    }

    func testALookupThatCannotReachTheCloudLeavesTheCommandWaitingUntilTheNextReconnect() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome()
        let feed = try await unwrap(rig.openFeed())
        let sent = try await home.send(.workMessage(text: "hi"), to: "w1", in: Samples.shop, about: "Message")
        rig.cloud.failLookups(CloudError.unreachable("offline"))
        feed.continuation.yield(.connected)
        feed.continuation.yield(.record(Samples.session("s1", seq: 1).record))
        await eventually("the lookup and the next event") { home.sections.errands.count == 1 }
        XCTAssertEqual(rig.cloud.calls.filter { $0.hasPrefix("command ") }.count, 1)
        XCTAssertEqual(home.sent.first?.status, .pending)
        XCTAssertEqual(home.sent.first?.statusText, "Waiting for the Mac that runs it…")

        rig.cloud.failLookups(nil)
        rig.cloud.finish(sent.id, .done)
        feed.continuation.yield(.dropped(nil))
        feed.continuation.yield(.connected)
        await eventually("asked again") { home.sent.first?.status == .done }
        XCTAssertEqual(rig.cloud.calls.filter { $0.hasPrefix("command ") }.count, 2)
    }

    func testResultsOfOthersCommandsAreIgnored() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome()
        let feed = try await unwrap(rig.openFeed())
        let theirs = Samples.command(id: "theirs", target: "w1", action: .workMessage(text: "hi"), status: .done)
        feed.continuation.yield(.commandResult(theirs))
        feed.continuation.yield(.record(Samples.session("s1", seq: 1).record))
        await eventually("the next event") { home.sections.errands.count == 1 }
        XCTAssertTrue(home.sent.isEmpty)
    }

    func testTheBannerFollowsTheFeeds() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome()
        XCTAssertEqual(home.connection, .connecting)
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.connected)
        await eventually("connected") { home.connection == .connected }
        XCTAssertNil(home.connection.banner)
        feed.continuation.yield(.dropped(.githubUnreachable))
        await eventually("GitHub unreachable") { home.connection == .githubUnreachable }
        XCTAssertEqual(home.connection.banner, "Guild cloud can't reach GitHub right now.")
        feed.continuation.yield(.dropped(.unreachable("offline")))
        await eventually("reconnecting") { home.connection == .reconnecting }
        XCTAssertEqual(home.connection.banner, "Reconnecting to Guild cloud…")
    }

    func testAFeedRefusedForItsTokenRenewsItAndOpensAgainWhereItWas() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome(records: [Samples.work("w1", seq: 3)])
        let first = try await unwrap(rig.openFeed())
        first.continuation.yield(.ended(.signInAgain))
        first.continuation.finish()

        await eventually("a feed with the new token") { rig.cloud.feed(Samples.shop)?.token == "ghu_new" }
        XCTAssertEqual(rig.cloud.feed(Samples.shop)?.after, "3")
        XCTAssertEqual(rig.auth.refreshes, ["ghr_old"])
        XCTAssertTrue(rig.signedOut.isEmpty)
        XCTAssertNotNil(home.feeds[Samples.shop])
    }

    func testAFeedRefusedAgainAfterARenewalEndsTheSignIn() async throws {
        let rig = Rig(self)
        _ = await rig.loadedHome()
        let first = try await unwrap(rig.openFeed())
        rig.cloud.refuse("ghu_new")
        first.continuation.yield(.ended(.signInAgain))
        first.continuation.finish()
        await eventually("signed out") { !rig.signedOut.isEmpty }
        XCTAssertEqual(rig.auth.refreshes.count, 1)
        XCTAssertNil(rig.credentials.tokens)
    }

    func testAFeedWhoseRenewalCannotReachGitHubStopsAndSaysWhy() async throws {
        let rig = Rig(self)
        rig.auth.answerRefresh(.failure(URLError(.notConnectedToInternet)))
        let home = await rig.loadedHome()
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.ended(.signInAgain))
        feed.continuation.finish()
        await eventually("the feed let go") { home.feeds[Samples.shop] == nil }
        XCTAssertEqual(home.repoErrors[Samples.shop], URLError(.notConnectedToInternet).localizedDescription)
        XCTAssertEqual(home.connection, .connected, "no banner for a feed no longer followed")
        XCTAssertTrue(rig.signedOut.isEmpty)
        XCTAssertEqual(rig.credentials.tokens, Samples.tokens)
    }

    func testAFeedThatEndsForGoodSaysWhy() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome()
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.ended(.noRepoAccess("no push")))
        feed.continuation.finish()
        await eventually("the reason") { home.repoErrors[Samples.shop] != nil }
        XCTAssertEqual(home.repoErrors[Samples.shop], "Your GitHub account can't do this in that repo.")
        await eventually("the feed let go") { home.feeds[Samples.shop] == nil }

        await home.reload()
        await eventually("a reload opens it again") { rig.cloud.feeds.count == 2 }
        XCTAssertNil(home.repoErrors[Samples.shop])
    }

    func testARepoTheAccountCannotSeeSaysSoAndTheOthersStillLoad() async {
        let rig = Rig(self)
        rig.cloud.failRecords(in: Samples.docs, CloudError.noRepoAccess("no pull"))
        rig.cloud.store([Samples.work("w1", seq: 1)], in: Samples.shop)
        rig.credentials.saveAddedRepos([Samples.docs])
        let home = await rig.loadedHome()
        XCTAssertEqual(home.repoErrors, [Samples.docs: "Your GitHub account can't do this in that repo."])
        XCTAssertEqual(home.sections.commissions.count, 1)
    }

    func testAFailedMachinesCallSaysWhyAndKeepsTheAddedRepos() async {
        let rig = Rig(self)
        rig.cloud.failMachines(CloudError.unreachable("offline"))
        rig.credentials.saveAddedRepos([Samples.docs])
        let home = rig.home()
        await home.reload()
        XCTAssertEqual(home.error, "Can't reach Guild cloud.")
        XCTAssertEqual(home.repos, [Samples.docs])
        XCTAssertTrue(home.loaded)
    }

    func testAddingAndRemovingARepo() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome()
        rig.cloud.store([Samples.session("s1", seq: 1)], in: Samples.docs)

        let added = await home.addRepo(" https://github.com/Octo/Docs.git ")
        XCTAssertNil(added)
        XCTAssertEqual(home.addedRepos, [Samples.docs])
        XCTAssertEqual(rig.credentials.addedRepos, [Samples.docs], "kept for the next launch")
        XCTAssertEqual(home.sections.errands.map(\.itemID), ["s1"])
        _ = await rig.openFeed(Samples.docs)

        let again = await home.addRepo("octo/docs")
        XCTAssertEqual(again, "You already follow octo/docs.")
        let synced = await home.addRepo("github.com/octo/shop")
        XCTAssertEqual(synced, "You already follow octo/shop.", "a repo a Mac syncs is followed already")
        let bad = await home.addRepo("just-a-name")
        XCTAssertEqual(bad, "Enter a repo as owner/name, such as octocat/hello-world.")
        let elsewhere = await home.addRepo("https://gitlab.com/octo/docs")
        XCTAssertNotNil(elsewhere, "only GitHub repos")

        let feed = try XCTUnwrap(home.feeds[Samples.docs])
        home.removeRepo(Samples.docs)
        XCTAssertEqual(home.addedRepos, [])
        XCTAssertEqual(rig.credentials.addedRepos, [])
        XCTAssertNil(home.mirrors[Samples.docs])
        XCTAssertTrue(home.sections.errands.isEmpty)
        await feed.task.value
        XCTAssertNil(home.feeds[Samples.docs])
    }

    func testResumingOpensTheFeedsAgainAndCatchesUp() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome(records: [Samples.work("w1", seq: 1)])
        let old = try XCTUnwrap(home.feeds[Samples.shop])
        _ = await rig.openFeed()
        rig.cloud.store([Samples.work("w2", seq: 2)], in: Samples.shop)

        await home.resume()
        await old.task.value
        XCTAssertEqual(home.sections.commissions.count, 2)
        await eventually("a new feed") { rig.cloud.feeds.count == 2 }
        XCTAssertEqual(rig.cloud.feeds.last?.after, "2")
    }

    func testStoppingLetsGoOfTheFeeds() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome()
        let feed = try XCTUnwrap(home.feeds[Samples.shop])
        home.stop()
        await feed.task.value
        XCTAssertTrue(home.feeds.isEmpty)
        await home.resume()
        await home.reload()
        XCTAssertEqual(rig.cloud.calls.filter { $0.hasPrefix("machines") }.count, 1, "a stopped Home loads no more")
    }

    func testTheSentListKeepsTheNewest() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome()
        for n in 0...HomeModel.sentLimit {
            try await home.send(.workMessage(text: "note \(n)"), to: "w1", in: Samples.shop, about: "Note \(n)")
        }
        XCTAssertEqual(home.sent.count, HomeModel.sentLimit)
        XCTAssertEqual(home.sent.first?.title, "Note \(HomeModel.sentLimit)")

        try await home.send(.workMessage(text: "note 0"), to: "w1", in: Samples.shop, about: "Note 0")
        XCTAssertNotEqual(rig.cloud.sent.last?.idemKey, rig.cloud.sent.first?.idemKey,
                          "a command dropped from the list keeps no key")
        try await home.send(.workMessage(text: "note 5"), to: "w1", in: Samples.shop, about: "Note 5")
        XCTAssertEqual(rig.cloud.sent.last?.idemKey, rig.cloud.sent[5].idemKey, "one still listed and waiting does")
    }
}
