import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class HistoryModelTests: XCTestCase {
    private var rig: Rig!

    override func setUp() async throws {
        rig = Rig(self)
    }

    private func closed(_ id: String, seq: Int64, name: String, updated: String, workID: String = "") -> RawRecord {
        Samples.session(id, seq: seq, name: name, status: "finished", workID: workID, updated: updated, closed: true,
                        extra: ["branch": "guild/\(id)"])
    }

    func testItListsClosedErrandsOfEveryRepoNewestFirst() async {
        rig.cloud.store([closed("d1", seq: 1, name: "Fix the docs", updated: "2026-12-20T09:00:00Z")], in: Samples.docs)
        let home = await rig.loadedHome(
            machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop, Samples.docs])],
            records: [
                closed("s1", seq: 1, name: "Old footer", updated: "2026-12-18T09:00:00Z"),
                Samples.session("s2", seq: 2, name: "Still open"),
                closed("s3", seq: 3, name: "New header", updated: "2026-12-21T09:00:00Z"),
                closed("s4", seq: 4, name: "A piece", updated: "2026-12-22T09:00:00Z", workID: "w1"),
            ])
        let history = HistoryModel(home: home)
        XCTAssertEqual(history.entries.map(\.name), ["New header", "Fix the docs", "Old footer"],
                       "closed errands only, last closed first; open errands and commission agents left out")
        XCTAssertEqual(history.entries.map(\.destination), [
            .errand(repo: Samples.shop, id: "s3"), .errand(repo: Samples.docs, id: "d1"), .errand(repo: Samples.shop, id: "s1"),
        ])
    }

    func testEqualTimesKeepOneOrder() async {
        let home = await rig.loadedHome(records: [
            closed("b", seq: 1, name: "B", updated: "2026-12-21T09:00:00Z"),
            closed("a", seq: 2, name: "A", updated: "2026-12-21T09:00:00Z"),
        ])
        XCTAssertEqual(HistoryModel(home: home).entries.map(\.name), ["A", "B"])
    }

    func testRowsShowBranchAndModelToEngineersOnly() async throws {
        let home = await rig.loadedHome(records: [closed("s1", seq: 1, name: "Footer", updated: "2026-12-21T09:00:00Z")])
        let entry = try XCTUnwrap(HistoryModel(home: home).entries.first)
        XCTAssertEqual(HistoryModel(home: home).subtitle(entry), "octo/shop · guild/s1 · sonnet · 2026-12-21")
        XCTAssertEqual(HistoryModel(home: home, audience: .domainExpert).subtitle(entry), "octo/shop · 2026-12-21")
    }

    func testSearchNeedsEveryWord() async {
        let home = await rig.loadedHome(records: [
            closed("s1", seq: 1, name: "Fix the footer", updated: "2026-12-21T09:00:00Z"),
            closed("s2", seq: 2, name: "Fix the header", updated: "2026-12-20T09:00:00Z"),
        ])
        let history = HistoryModel(home: home)
        history.query = "fix FOOTER"
        XCTAssertEqual(history.entries.map(\.name), ["Fix the footer"])
        history.query = "guild/s2"
        XCTAssertEqual(history.entries.map(\.name), ["Fix the header"], "the branch is searched too")
        history.query = "nothing"
        XCTAssertTrue(history.entries.isEmpty)
    }

    func testAReopenedErrandLeavesHistory() async throws {
        let home = await rig.loadedHome(records: [closed("s1", seq: 1, name: "Footer", updated: "2026-12-21T09:00:00Z")])
        XCTAssertEqual(HistoryModel(home: home).entries.count, 1)
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.session("s1", seq: 2, name: "Footer", status: "idle").record))
        await eventually("reopened") { HistoryModel(home: home).entries.isEmpty }
    }

    func testAnErrandOpenedFromHistoryIsReadOnlyWithReopen() async throws {
        let home = await rig.loadedHome(records: [closed("s1", seq: 1, name: "Footer", updated: "2026-12-21T09:00:00Z")])
        let entry = try XCTUnwrap(HistoryModel(home: home).entries.first)
        guard case .errand(let repo, let id) = entry.destination else { return XCTFail("not an errand") }
        let chat = ChatModel(repo: repo, sessionID: id, home: home)
        XCTAssertTrue(chat.isReadOnly)
        XCTAssertFalse(chat.canSend)
        XCTAssertFalse(chat.canShip)
        XCTAssertFalse(chat.canMerge)
        XCTAssertTrue(chat.canReopen)
        let reopened = await chat.reopen()
        XCTAssertTrue(reopened)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.sessionReopen])
    }

    func testNothingClosedListsNothing() async {
        let home = await rig.loadedHome(records: [Samples.session("s1", seq: 1)])
        XCTAssertTrue(HistoryModel(home: home).entries.isEmpty)
    }

    // MARK: Forget

    private func forgettable() async throws -> (HomeModel, HistoryModel, HistoryEntry) {
        let home = await rig.loadedHome(records: [closed("s1", seq: 1, name: "Footer", updated: "2026-12-21T09:00:00Z")])
        let history = HistoryModel(home: home)
        return (home, history, try XCTUnwrap(history.entries.first))
    }

    func testForgetAsksWithTheMacsWordsAndSendsTheSessionForget() async throws {
        let (_, history, entry) = try await forgettable()
        XCTAssertEqual(history.forgetQuestion(entry), "Forget \u{201C}Footer\u{201D}?")
        XCTAssertEqual(HistoryModel.forgetWarning, "It disappears from history. Its worktree and branch are not touched.")
        XCTAssertTrue(rig.cloud.sent.isEmpty, "asking sends nothing")
        let sent = await history.forget(entry)
        XCTAssertTrue(sent)
        let command = try XCTUnwrap(rig.cloud.sent.first)
        XCTAssertEqual(command.action, .sessionForget)
        XCTAssertEqual(command.target, "s1")
        XCTAssertEqual(command.repo, Samples.shop)
        XCTAssertEqual(history.entries.count, 1, "the row stays until the deletion syncs")
        XCTAssertNil(history.forgetRefusals()[entry.id])
    }

    func testTheRowLeavesWhenTheDeletionSyncs() async throws {
        let (home, history, entry) = try await forgettable()
        await history.forget(entry)
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.record("session", "s1", seq: 2, body: nil).record))
        await eventually("forgotten") { HistoryModel(home: home).entries.isEmpty }
    }

    func testAnErrandTheMacWillNotForgetShowsItsMessage() async throws {
        let (_, history, entry) = try await forgettable()
        await history.forget(entry)
        let command = try XCTUnwrap(rig.cloud.sent.first)
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish("cmd-\(command.idemKey)", .rejected, message: "Close it first.")))
        await eventually("refused") { history.forgetRefusals()[entry.id] != nil }
        XCTAssertEqual(history.forgetRefusals()[entry.id], "Turned down: Close it first.")
        XCTAssertEqual(history.entries.count, 1)
    }

    func testAForgetTheCloudRefusesSaysWhy() async throws {
        let (_, history, entry) = try await forgettable()
        rig.cloud.failNextSend(CloudError.noRepoAccess("needs push"))
        let sent = await history.forget(entry)
        XCTAssertFalse(sent)
        XCTAssertEqual(history.error, "Your GitHub account can't do this in that repo.")
    }

    func testEachRowGetsItsOwnNewestRefusal() async throws {
        let home = await rig.loadedHome(records: [
            closed("s1", seq: 1, name: "One", updated: "2026-12-21T09:00:00Z"),
            closed("s2", seq: 2, name: "Two", updated: "2026-12-20T09:00:00Z"),
            closed("s3", seq: 3, name: "Three", updated: "2026-12-19T09:00:00Z"),
        ])
        let history = HistoryModel(home: home)
        let entries = history.entries
        XCTAssertEqual(entries.map(\.name), ["One", "Two", "Three"])
        for entry in entries { await history.forget(entry) }
        let ids = Dictionary(uniqueKeysWithValues: rig.cloud.sent.map { ($0.target, "cmd-\($0.idemKey)") })
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.commandResult(rig.cloud.finish(try XCTUnwrap(ids["s1"]), .rejected, message: "Close it first.")))
        feed.continuation.yield(.commandResult(rig.cloud.finish(try XCTUnwrap(ids["s2"]), .failed, message: "Mac is busy.")))
        feed.continuation.yield(.commandResult(rig.cloud.finish(try XCTUnwrap(ids["s3"]), .done)))
        await eventually("answers") { history.forgetRefusals().count == 2 }
        let refusals = history.forgetRefusals()
        XCTAssertEqual(refusals[entries[0].id], "Turned down: Close it first.")
        XCTAssertEqual(refusals[entries[1].id], "Didn't work: Mac is busy.")
        XCTAssertNil(refusals[entries[2].id], "a forgotten errand has no refusal")
    }
}
