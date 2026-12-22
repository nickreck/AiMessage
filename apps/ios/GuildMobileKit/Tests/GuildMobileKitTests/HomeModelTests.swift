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

    func testPagesAreReadToTheEnd() async {
        let rig = Rig(self)
        rig.cloud.answerMachines([Samples.machine("m1", name: "Studio", repos: [Samples.shop])])
        rig.cloud.store((1...5).map { Samples.work("w\($0)", seq: Int64($0)) }, in: Samples.shop)
        let home = rig.home(pageSize: 2)
        await home.reload()
        XCTAssertEqual(rig.cloud.calls.filter { $0.hasPrefix("records") },
                       ["records octo/shop after=0 limit=2 ghu_old", "records octo/shop after=2 limit=2 ghu_old",
                        "records octo/shop after=4 limit=2 ghu_old"])
        XCTAssertEqual(home.items.count, 5)
        XCTAssertEqual(home.mirrors[Samples.shop]?.seq, 5)

        await home.reload()
        XCTAssertEqual(rig.cloud.calls.filter { $0.hasPrefix("records") }.last, "records octo/shop after=5 limit=2 ghu_old",
                       "a reload reads only what is new")
    }

    func testAFeedRecordUpdatesHome() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome(records: [Samples.work("w1", seq: 1, title: "Checkout")])
        XCTAssertEqual(home.titles("repo-octo/shop"), ["Checkout"])
        let feed = try await unwrap(rig.openFeed())

        feed.continuation.yield(.record(Samples.work("w1", seq: 2, title: "Checkout",
                                                     questions: [Samples.question(entry: 7, "Which provider?")]).record))
        await eventually("the question shows") { home.titles("needs-me") == ["Checkout"] }
        XCTAssertTrue(home.titles("repo-octo/shop").isEmpty)

        feed.continuation.yield(.record(Samples.record("work", "w1", seq: 3, body: nil).record))
        await eventually("the deleted commission goes") { home.items.isEmpty }

        feed.continuation.yield(.record(Samples.work("w1", seq: 2, title: "Checkout").record))
        feed.continuation.yield(.record(Samples.session("s1", seq: 4).record))
        await eventually("the next record") { home.items.count == 1 }
        XCTAssertEqual(home.items.map(\.kind), [.errand], "an older write does not bring a deleted record back")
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
        await eventually("the lookup and the next event") { home.items.count == 1 }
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
        await eventually("the next event") { home.items.count == 1 }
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
        XCTAssertEqual(home.items.count, 1)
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
        XCTAssertEqual(home.items.map(\.recordID), ["s1"])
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
        XCTAssertTrue(home.items.isEmpty)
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
        XCTAssertEqual(home.items.count, 2)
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

    // MARK: The list

    func testHomeListsNeedsMeThenEachRepoThenEarlier() async throws {
        let rig = Rig(self)
        rig.credentials.saveAddedRepos([Samples.docs])
        rig.cloud.store([Samples.session("d1", seq: 1, name: "Docs fix", updated: "2026-12-21T09:30:00Z")], in: Samples.docs)
        let home = await rig.loadedHome(records: [
            Samples.work("w1", seq: 1, title: "Quiet", updated: "2026-12-21T09:00:00Z"),
            Samples.work("w2", seq: 2, title: "Asks", questions: [Samples.question(entry: 7, "Which provider?")],
                         updated: "2026-12-21T10:00:00Z"),
            Samples.work("w3", seq: 3, title: "Plan", phase: "awaiting_approval", plan: 2, updated: "2026-12-21T10:30:00Z"),
            Samples.work("w4", seq: 4, title: "Gone", phase: "merged", status: "closed", updated: "2026-12-21T08:00:00Z"),
            Samples.work("w5", seq: 5, title: "Newer", updated: "2026-12-21T11:00:00Z"),
            Samples.session("s1", seq: 6, name: "Footer", status: "approval", updated: "2026-12-21T10:15:00Z"),
            Samples.session("s2", seq: 7, name: "Header", status: "working", updated: "2026-12-21T10:45:00Z"),
            Samples.session("s3", seq: 8, name: "Builder", status: "working", workID: "w1"),
            Samples.session("s4", seq: 9, name: "Done", status: "finished", updated: "2026-12-21T12:00:00Z"),
            Samples.chat("s2", 0, seq: 10, parts: [["type": "text", "text": "hi"]]),
        ])
        let groups = home.list.layout.groups
        XCTAssertEqual(groups.map(\.id), ["needs-me", "repo-octo/shop", "repo-octo/docs", "earlier"])
        XCTAssertEqual(groups.map(\.title), ["Needs me", "octo/shop", "octo/docs", "Earlier"])
        XCTAssertEqual(home.titles("needs-me"), ["Done", "Plan", "Footer", "Asks"],
                       "a decision or a result to review, newest first")
        XCTAssertEqual(home.titles("repo-octo/shop"), ["Newer", "Header", "Quiet"],
                       "commissions and errands together, newest first; a commission's own sessions are its agents")
        XCTAssertEqual(home.titles("repo-octo/docs"), ["Docs fix"])
        XCTAssertEqual(home.titles("earlier"), ["Gone"])

        let gone = try XCTUnwrap(groups.last?.entries.first)
        XCTAssertTrue(gone.isFinished, "Earlier is drawn greyed")
        let quiet = try XCTUnwrap(groups[1].entries.last)
        XCTAssertEqual(HomeRowView.line(quiet), "Commission · octo/shop · \(quiet.status)")
        XCTAssertNotNil(quiet.request, "a commission draws its ring")
        XCTAssertEqual(quiet.request?.mark, RequestList.mark(phase: "implementing", closed: false))
        let header = try XCTUnwrap(groups[1].entries.first { $0.title == "Header" })
        XCTAssertNil(header.request, "an errand draws its status dot")
        XCTAssertEqual(header.sessionStatus, "working")
        XCTAssertEqual(home.destination(of: header), .errand(repo: Samples.shop, id: "s2"))
        XCTAssertEqual(home.destination(of: quiet), .commission(repo: Samples.shop, id: "w1"))
        XCTAssertTrue(groups[0].entries.allSatisfy(\.needsAttention), "each carries the red dot")
    }

    func testOnlyThePersonsOwnItemsNeedThem() async {
        let rig = Rig(self)
        let home = await rig.loadedHome(records: [
            Samples.work("w1", seq: 1, title: "Mine", questions: [Samples.question(entry: 7, "Which provider?")]),
            Samples.work("w2", seq: 2, title: "Bobs", questions: [Samples.question(entry: 8, "Which provider?")], login: "bob"),
            Samples.session("s1", seq: 3, name: "Bobs errand", status: "approval", login: "bob"),
        ])
        XCTAssertEqual(home.titles("needs-me"), ["Mine"])
        XCTAssertEqual(Set(home.titles("repo-octo/shop")), ["Bobs", "Bobs errand"], "a teammate's item is theirs to act on")
        let bobs = home.list.layout.groups[1].entries.first { $0.title == "Bobs" }
        XCTAssertEqual(bobs?.subtitle, "bob · octo/shop", "a teammate's item names them")
        XCTAssertEqual(bobs?.needsAttention, false, "no red dot on someone else's item")
    }

    func testNothingIsMineUntilTheLoginArrivesAndAFailedLookupKeepsIt() async {
        let rig = Rig(self)
        rig.cloud.failMe(CloudError.unreachable("offline"))
        let home = await rig.loadedHome(records: [
            Samples.work("w1", seq: 1, title: "Asks", questions: [Samples.question(entry: 7, "Which provider?")]),
        ])
        XCTAssertEqual(home.me, "")
        XCTAssertTrue(home.titles("needs-me").isEmpty, "before the cloud says who is signed in, nothing is the person's")

        rig.cloud.answerMe("Alice")
        await home.reload()
        XCTAssertEqual(home.me, "Alice")
        XCTAssertEqual(home.titles("needs-me"), ["Asks"], "logins match whatever their letter case")

        rig.cloud.failMe(CloudError.unreachable("offline"))
        await home.reload()
        XCTAssertEqual(home.me, "Alice")
        XCTAssertEqual(home.titles("needs-me"), ["Asks"], "a failed lookup keeps the login known")
    }

    func testEarlierShowsAPageAtATime() async {
        let rig = Rig(self)
        let closed = (1...(NavList.pageSize + 5)).map {
            Samples.work("w\($0)", seq: Int64($0), title: "Old \($0)", phase: "merged", status: "closed")
        }
        let home = await rig.loadedHome(records: closed + [Samples.work("live", seq: 100, title: "Live")])
        XCTAssertEqual(home.titles("repo-octo/shop"), ["Live"])
        let earlier = home.list.layout.groups.first { $0.id == "earlier" }
        XCTAssertEqual(earlier?.entries.count, NavList.pageSize)
        XCTAssertEqual(earlier?.hidden, 5)

        home.showMore("earlier")
        XCTAssertEqual(home.titles("earlier").count, NavList.pageSize + 5)
        XCTAssertEqual(home.list.layout.hidden, 0)

        home.filters.kind = .jobs
        XCTAssertEqual(home.titles("earlier").count, NavList.pageSize, "a new filter starts from the first page")
        home.showMore("earlier")
        home.filters.kind = .jobs
        XCTAssertEqual(home.titles("earlier").count, NavList.pageSize + 5, "choosing the same filter again keeps the page")
    }

    /// Mine (alice): a working commission, a closed one, an errand asking for approval, and one in
    /// docs; others': bob's commission and carol's errand.
    private func filteredHome() async -> (Rig, HomeModel) {
        let rig = Rig(self)
        rig.credentials.saveAddedRepos([Samples.docs])
        rig.cloud.store([Samples.work("w9", seq: 1, title: "Docs", updated: "2026-12-21T09:00:00Z")], in: Samples.docs)
        let home = await rig.loadedHome(records: [
            Samples.work("w1", seq: 1, title: "Mine", updated: "2026-12-21T10:00:00Z"),
            Samples.work("w2", seq: 2, title: "Bobs", updated: "2026-12-21T10:10:00Z", login: "bob"),
            Samples.work("w3", seq: 3, title: "Old", phase: "merged", status: "closed"),
            Samples.session("s1", seq: 4, name: "Carols footer fix", status: "working", updated: "2026-12-21T10:20:00Z",
                            login: "carol"),
            Samples.session("s2", seq: 5, name: "Ask", status: "approval"),
        ])
        return (rig, home)
    }

    func testTheFiltersAndTheirCounts() async {
        let (_, home) = await filteredHome()
        var list = home.list
        XCTAssertEqual(list.total, 6)
        XCTAssertEqual(list.stateCounts, [.all: 6, .needsYou: 1, .working: 4, .finished: 1])
        XCTAssertEqual(list.kindCounts, [.all: 6, .jobs: 4, .tasks: 2])
        XCTAssertEqual(list.projectCounts.map(\.repo), ["octo/docs", "octo/shop"], "by name")
        XCTAssertEqual(list.projectCounts.map(\.count), [1, 5])
        XCTAssertEqual(list.ownerCounts, [.all: 6, .mine: 4, .others: 2])
        XCTAssertEqual(list.people.map(\.login), ["bob", "carol"])

        home.filters.state = .working
        list = home.list
        XCTAssertEqual(Set(home.allTitles), ["Mine", "Bobs", "Carols footer fix", "Docs"])
        XCTAssertEqual(list.stateCounts[.all], 6, "each filter's counts leave that filter out")
        XCTAssertEqual(list.kindCounts, [.all: 4, .jobs: 3, .tasks: 1])
        XCTAssertEqual(list.ownerCounts, [.all: 4, .mine: 2, .others: 2])

        home.filters.state = .needsYou
        XCTAssertEqual(home.allTitles, ["Ask"])
        home.filters.state = .finished
        XCTAssertEqual(home.allTitles, ["Old"])

        home.filters = HomeFilters()
        home.filters.kind = .tasks
        XCTAssertEqual(Set(home.allTitles), ["Ask", "Carols footer fix"])

        home.filters = HomeFilters()
        home.filters.project = "octo/docs"
        XCTAssertEqual(home.allTitles, ["Docs"])
        XCTAssertEqual(home.list.projectCounts.map(\.count), [1, 5], "the repo counts leave the repo filter out")

        home.filters = HomeFilters()
        home.filters.owner = .mine
        XCTAssertEqual(Set(home.allTitles), ["Mine", "Old", "Ask", "Docs"])
        home.filters.owner = .others
        XCTAssertEqual(Set(home.allTitles), ["Bobs", "Carols footer fix"])
        XCTAssertEqual(home.list.people.map(\.count), [1, 1])
        home.filters.person = "BOB"
        XCTAssertEqual(home.allTitles, ["Bobs"], "one person, whatever the letter case")
        XCTAssertEqual(home.list.ownerCounts[.others], 2, "the person does not change the Whose counts")
    }

    func testSearchFindsTitlesPeopleAndRepos() async {
        let (_, home) = await filteredHome()
        home.filters.query = "footer fix"
        XCTAssertEqual(home.allTitles, ["Carols footer fix"], "every word must match")
        home.filters.query = "BOB"
        XCTAssertEqual(home.allTitles, ["Bobs"], "by owner, any case")
        home.filters.query = "octo/docs"
        XCTAssertEqual(home.allTitles, ["Docs"], "by repo")
        home.filters.query = "  "
        XCTAssertEqual(home.allTitles.count, 6, "blank words find everything")
        home.filters.query = "nothing like it"
        XCTAssertTrue(home.list.layout.isEmpty)
        XCTAssertEqual(home.list.total, 6)
    }

    // MARK: Presence

    func testPresenceEventsReachTheRowsButNotThisPhone() async throws {
        let rig = Rig(self)
        let home = await rig.loadedHome(records: [Samples.work("w1", seq: 1), Samples.session("s1", seq: 2)])
        let feed = try await unwrap(rig.openFeed())
        let bob = Samples.viewer("bob", device: .phone, id: "w1")
        let me = Samples.viewer("alice", device: .phone, id: "w1", machineID: home.deviceID)
        let carol = Samples.viewer("carol", kind: "session", id: "s1", active: true)
        feed.continuation.yield(.presence([bob, me, carol]))
        let work = try XCTUnwrap(home.list.layout.groups.flatMap(\.entries).first { $0.title == "Checkout" })
        await eventually("the faces") { home.viewers(of: work) == [bob] }
        let errand = try XCTUnwrap(home.list.layout.groups.flatMap(\.entries).first { $0.title == "Fix the footer" })
        XCTAssertEqual(home.viewers(of: errand), [carol])
        XCTAssertEqual(CloudPresence.label(bob, me: home.me), "bob is watching on a phone")

        feed.continuation.yield(.presence([]))
        await eventually("the faces go") { home.viewers(of: work).isEmpty }
    }

    func testTheOpenPageIsReportedUntilItClosesOrTheAppLeaves() async throws {
        let rig = Rig(self)
        let bob = Samples.viewer("bob", id: "w1")
        rig.cloud.answerPresence([bob])
        let home = await rig.loadedHome(records: [Samples.work("w1", seq: 1)])
        let work = CloudPresenceItem(kind: CloudKind.work, id: "w1")

        home.look(at: .commission(repo: Samples.shop, id: "w1"))
        await eventually("the first put") { rig.cloud.presencePuts.count == 1 }
        let first = try XCTUnwrap(rig.cloud.presencePuts.first)
        XCTAssertEqual(first, StubCloud.PresencePut(repo: Samples.shop, deviceID: rig.credentials.phoneID, device: .phone,
                                                    items: [work]))
        let entry = try XCTUnwrap(home.list.layout.groups.first?.entries.first)
        await eventually("the answer's viewers") { home.viewers(of: entry) == [bob] }

        await eventually("waiting") { rig.ticker.held == 1 }
        XCTAssertEqual(rig.ticker.waits, [PresenceReporter.interval])
        try await home.send(.workMessage(text: "hi"), to: "w1", in: Samples.shop, about: "Message")
        rig.ticker.tick()
        await eventually("the next put") { rig.cloud.presencePuts.count == 2 }
        XCTAssertEqual(rig.cloud.presencePuts.last?.items, [CloudPresenceItem(kind: CloudKind.work, id: "w1", active: true)],
                       "active after sending")

        home.setForeground(false)
        await eventually("nothing on screen") { rig.cloud.presencePuts.last?.items == [] }
        XCTAssertEqual(rig.cloud.presencePuts.count, 3)
        home.setForeground(true)
        await eventually("back") { rig.cloud.presencePuts.count == 4 }
        XCTAssertEqual(rig.cloud.presencePuts.last?.items.map(\.id), ["w1"])

        home.look(at: nil)
        await eventually("closed") { rig.cloud.presencePuts.last?.items == [] }
    }
}

extension HomeModel {
    /// The titles in one of the list's groups, by group id.
    func titles(_ group: String) -> [String] {
        list.layout.groups.first { $0.id == group }?.entries.map(\.title) ?? []
    }

    /// Every title the list shows, top to bottom.
    var allTitles: [String] { list.layout.groups.flatMap(\.entries).map(\.title) }
}
