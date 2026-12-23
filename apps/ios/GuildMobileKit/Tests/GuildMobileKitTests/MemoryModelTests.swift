import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class MemoryModelTests: XCTestCase {
    private var rig: Rig!

    override func setUp() async throws {
        rig = Rig(self)
    }

    private func memory(_ records: [RawRecord]) async -> MemoryModel {
        MemoryModel(home: await rig.loadedHome(records: records))
    }

    func testEveryWordMustMatchAcrossNameSummaryAndAliases() async {
        var model = await memory([
            Samples.memory("k1", seq: 1, name: "Use SQLite", summary: "One file per Mac", aliases: ["database choice"]),
            Samples.memory("k2", seq: 2, name: "Squash merges", summary: "Keep master linear"),
        ])
        model.query = "sqlite"
        XCTAssertEqual(model.entries.map(\.memory.key), ["k1"], "the name, in any case")
        model.query = "FILE mac"
        XCTAssertEqual(model.entries.map(\.memory.key), ["k1"], "the summary")
        model.query = "database"
        XCTAssertEqual(model.entries.map(\.memory.key), ["k1"], "an alias")
        model.query = "sqlite choice"
        XCTAssertEqual(model.entries.map(\.memory.key), ["k1"], "words may come from different fields")
        model.query = "sqlite linear"
        XCTAssertEqual(model.entries, [], "every word must match the same record")
        model.query = "  "
        XCTAssertEqual(Set(model.entries.map(\.memory.key)), ["k1", "k2"], "no words keep everything")
    }

    func testSupersededAndFlaggedRecordsAreLeftOutAsOnTheMac() async {
        let model = await memory([
            Samples.memory("k1", seq: 1, name: "Current", status: "active"),
            Samples.memory("k2", seq: 2, name: "Dropped idea", status: "abandoned"),
            Samples.memory("k3", seq: 3, name: "Old rule", status: "superseded"),
            Samples.memory("k4", seq: 4, name: "Wrong fact", status: "flagged"),
        ])
        XCTAssertEqual(Set(model.entries.map(\.memory.name)), ["Current", "Dropped idea"])
    }

    func testItSearchesEveryRepoFollowedNewestFirst() async {
        rig.cloud.store([Samples.memory("d1", seq: 1, name: "Docs decision", updated: "2026-12-20T09:00:00Z")], in: Samples.docs)
        rig.credentials.saveAddedRepos([Samples.docs])
        var model = await memory([
            Samples.memory("s1", seq: 1, name: "Old decision", updated: "2026-12-18T09:00:00Z"),
            Samples.memory("s2", seq: 2, name: "New decision", updated: "2026-12-21T09:00:00Z"),
            Samples.todo("t1", seq: 3, title: "A decision to make"),
        ])
        model.query = "decision"
        XCTAssertEqual(model.entries.map(\.memory.name), ["New decision", "Docs decision", "Old decision"],
                       "memory records only, of both repos, the last changed first")
        XCTAssertEqual(model.entries.map(\.repo), [Samples.shop, Samples.docs, Samples.shop])
    }

    func testEqualTimesKeepOneOrder() async {
        let model = await memory([
            Samples.memory("b", seq: 1, name: "B", updated: "2026-12-21T09:00:00Z"),
            Samples.memory("a", seq: 2, name: "A", updated: "2026-12-21T09:00:00Z"),
        ])
        XCTAssertEqual(model.entries.map(\.memory.key), ["a", "b"], "by id when the times are equal")
    }

    func testARowSaysWhoRecordedItWhenAndInWhichRepo() async throws {
        let model = await memory([Samples.memory("k1", seq: 1, name: "Use SQLite", login: "bob", updated: "2026-12-21T09:00:00Z")])
        let entry = try XCTUnwrap(model.entries.first)
        XCTAssertEqual(entry.memory.label, "Decision")
        let now = try XCTUnwrap(entry.memory.updatedAt).addingTimeInterval(2 * 86_400)
        XCTAssertEqual(model.subtitle(entry, now: now),
                       "bob · \(RequestList.relativeTime(entry.memory.updatedAt, now: now)) · octo/shop")
    }

    func testARecordDeletedOnTheMacLeavesTheList() async throws {
        let home = await rig.loadedHome(records: [Samples.memory("k1", seq: 1, name: "Use SQLite")])
        let model = MemoryModel(home: home)
        XCTAssertEqual(model.entries.count, 1)
        let feed = try unwrap(await rig.openFeed())
        feed.continuation.yield(.record(Samples.record("memory", "k1", seq: 2, body: nil).record))
        await eventually("the deleted record leaves") { model.entries.isEmpty }
    }

    func testWithNoMemoryThereIsNothingToList() async {
        let model = await memory([])
        XCTAssertEqual(model.entries, [])
    }
}
