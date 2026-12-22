import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class TodosModelTests: XCTestCase {
    private var rig: Rig!

    override func setUp() async throws {
        rig = Rig(self)
        rig.cloud.answerMe("alice")
    }

    private func todos(_ records: [RawRecord], machines: [CloudMachine]? = nil) async -> (HomeModel, TodosModel) {
        let home = await rig.loadedHome(machines: machines ?? [Samples.machine("m1", name: "Studio", repos: [Samples.shop])],
                                        records: records)
        return (home, TodosModel(home: home))
    }

    private func item(_ model: TodosModel, _ id: String, file: StaticString = #filePath, line: UInt = #line) throws -> TodoItem {
        try XCTUnwrap(model.item("\(Samples.shop.slug)/\(id)"), file: file, line: line)
    }

    // MARK: Listing

    func testItListsTheReposTodosOpenOnesFirstThenTheNewest() async {
        let (_, model) = await todos([
            Samples.todo("t1", seq: 1, title: "Old", updated: "2026-12-20T10:00:00Z"),
            Samples.todo("t2", seq: 2, title: "Finished", done: true, updated: "2026-12-22T10:00:00Z"),
            Samples.todo("t3", seq: 3, title: "New", updated: "2026-12-21T10:00:00Z"),
            Samples.record("todo", "t4", seq: 4, body: nil),
            Samples.work("w1", seq: 5),
        ])
        XCTAssertEqual(model.todos.map(\.todo.title), ["New", "Old", "Finished"], "a deleted one and other kinds are left out")
        XCTAssertEqual(model.repos, [Samples.shop])
    }

    func testTheRepoFilterListsOneRepoAlone() async {
        rig.cloud.store([Samples.todo("d1", seq: 1, title: "Write the guide")], in: Samples.docs)
        let (_, model) = await todos([Samples.todo("t1", seq: 1)],
                                     machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop, Samples.docs])])
        XCTAssertEqual(model.repos, [Samples.docs, Samples.shop])
        XCTAssertEqual(model.todos.count, 2)
        model.repo = Samples.docs
        XCTAssertEqual(model.todos.map(\.todo.title), ["Write the guide"])
        model.repo = nil
        XCTAssertEqual(model.todos.count, 2)
    }

    func testAChangeOnTheFeedReachesTheList() async throws {
        let (_, model) = await todos([Samples.todo("t1", seq: 1, title: "Buy milk")])
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.todo("t1", seq: 2, title: "Buy oat milk", done: true).record))
        await eventually("the new title") { model.todos.first?.todo.title == "Buy oat milk" }
        XCTAssertEqual(try item(model, "t1").todo.done, true, "the page reads the newest write too")
    }

    func testATeammatesTodoSaysWhoseItIs() async throws {
        let (_, model) = await todos([Samples.todo("t1", seq: 1), Samples.todo("t2", seq: 2, login: "bob")])
        XCTAssertEqual(model.place(try item(model, "t1")), "octo/shop")
        XCTAssertEqual(model.place(try item(model, "t2")), "octo/shop · bob")
    }

    // MARK: Adding

    func testAddingSendsTodoCreateToTheChosenMac() async {
        let (home, _) = await todos([], machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop]),
                                                   Samples.machine("m2", name: "Laptop", repos: [Samples.shop])])
        let draft = TodoDraft(home: home)
        XCTAssertFalse(draft.canAdd, "it needs a title")
        draft.title = "  Buy milk \n"
        draft.notes = " Oat, not cow \n"
        draft.choice.machineID = "m2"
        XCTAssertTrue(draft.canAdd)

        let added = await draft.add()
        XCTAssertTrue(added)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.todoCreate(title: "Buy milk", notes: "Oat, not cow")])
        XCTAssertEqual(rig.cloud.sent.first?.target, "m2", "a to-do is created on a Mac, not a record")
        XCTAssertEqual(rig.cloud.sent.first?.repo, Samples.shop)
        XCTAssertEqual(home.sent.first?.title, "Add the to-do Buy milk")
        XCTAssertNil(draft.error)
    }

    func testAddingStartsInTheFilteredRepo() async {
        let (home, _) = await todos([], machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop]),
                                                   Samples.machine("m2", name: "Laptop", repos: [Samples.docs])])
        let draft = TodoDraft(home: home, repo: Samples.docs)
        XCTAssertEqual(draft.choice.repo, Samples.docs)
        XCTAssertEqual(draft.choice.machineID, "m2")
    }

    func testWithoutAMacNothingCanBeAdded() async {
        let (home, _) = await todos([], machines: [])
        let draft = TodoDraft(home: home)
        draft.title = "Buy milk"
        XCTAssertFalse(draft.canAdd)
        let added = await draft.add()
        XCTAssertFalse(added)
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    func testARefusedAddSaysWhyAndKeepsTheWords() async {
        let (home, _) = await todos([])
        rig.cloud.failNextSend(CloudError.machineRefused("That Mac does not sync octo/shop."))
        let draft = TodoDraft(home: home)
        draft.title = "Buy milk"
        let added = await draft.add()
        XCTAssertFalse(added)
        XCTAssertEqual(draft.error, "That Mac does not sync octo/shop.")
        XCTAssertEqual(draft.title, "Buy milk")
        XCTAssertFalse(draft.busy)
    }

    // MARK: Editing and finishing

    func testEditingSendsOnlyTheFieldsThatChanged() async throws {
        let (home, model) = await todos([Samples.todo("t1", seq: 1, title: "Buy milk", notes: "Oat")])
        let todo = try item(model, "t1")

        let titled = await model.edit(todo, title: " Buy oat milk ", notes: "Oat")
        XCTAssertTrue(titled)
        let noted = await model.edit(todo, title: "Buy milk", notes: "Two litres")
        XCTAssertTrue(noted)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.todoUpdate(title: "Buy oat milk"), .todoUpdate(notes: "Two litres")])
        XCTAssertEqual(rig.cloud.sent.map(\.target), ["t1", "t1"], "sent to the to-do itself")
        XCTAssertEqual(home.sent.first?.title, "Edit the to-do Buy milk")
    }

    func testAnUnchangedEditSendsNothingAndAnEmptyTitleIsRefused() async throws {
        let (_, model) = await todos([Samples.todo("t1", seq: 1, title: "Buy milk", notes: "Oat")])
        let todo = try item(model, "t1")
        let unchanged = await model.edit(todo, title: "Buy milk ", notes: " Oat")
        XCTAssertTrue(unchanged)
        let empty = await model.edit(todo, title: "  ", notes: "Oat")
        XCTAssertFalse(empty)
        XCTAssertEqual(model.error, "A to-do needs a title.")
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    func testMarkingDoneAndOpenAgainSendTodoUpdate() async throws {
        let (home, model) = await todos([Samples.todo("t1", seq: 1), Samples.todo("t2", seq: 2, title: "Call Bob", done: true)])
        await model.setDone(try item(model, "t1"), true)
        await model.setDone(try item(model, "t2"), false)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.todoUpdate(done: true), .todoUpdate(done: false)])
        XCTAssertEqual(rig.cloud.sent.map(\.target), ["t1", "t2"])
        XCTAssertEqual(home.sent.map(\.title), ["Open Call Bob again", "Mark Buy milk done"])
        XCTAssertEqual(model.latest(for: try item(model, "t1"))?.action, .todoUpdate(done: true), "the page shows how it went")
    }

    func testMarkingDoneTwiceBeforeTheMacAnswersIsOneCommand() async throws {
        let (_, model) = await todos([Samples.todo("t1", seq: 1)])
        let todo = try item(model, "t1")
        await model.setDone(todo, true)
        await model.setDone(todo, true)
        XCTAssertEqual(rig.cloud.sent.count, 2)
        XCTAssertEqual(Set(rig.cloud.sent.map(\.idemKey)).count, 1, "the same key, so the cloud keeps one command")
    }

    func testARefusedUpdateSaysWhy() async throws {
        let (_, model) = await todos([Samples.todo("t1", seq: 1)])
        rig.cloud.failNextSend(CloudError.machineRefused("That to-do is gone."))
        await model.setDone(try item(model, "t1"), true)
        XCTAssertEqual(model.error, "That to-do is gone.")
        XCTAssertFalse(model.acting)
    }

    // MARK: Running

    func testRunningAsAnErrandOrPlanningAsACommissionSendsTodoRun() async throws {
        let (home, model) = await todos([Samples.todo("t1", seq: 1)])
        let todo = try item(model, "t1")
        await model.run(todo, .runAsTask)
        await model.run(todo, .planAsJob)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.todoRun(as: .errand), .todoRun(as: .commission)])
        XCTAssertEqual(rig.cloud.sent.map(\.target), ["t1", "t1"])
        XCTAssertEqual(home.sent.map(\.title), ["Plan Buy milk as a commission", "Run Buy milk as an errand"])
    }

    func testWhatATodoOffersFollowsTheMac() async throws {
        let (_, model) = await todos([
            Samples.todo("open", seq: 1),
            Samples.todo("planned", seq: 2, workID: "w1"),
            Samples.todo("running", seq: 3, sessionID: "s1"),
            Samples.todo("ran", seq: 4, sessionID: "s2"),
            Samples.todo("done", seq: 5, done: true),
            Samples.session("s1", seq: 6),
            Samples.session("s2", seq: 7, closed: true),
        ])
        XCTAssertEqual(model.actions(try item(model, "open")), [.runAsTask, .planAsJob])
        XCTAssertEqual(model.actions(try item(model, "planned")), [.runAsTask])
        XCTAssertEqual(model.actions(try item(model, "running")), [.planAsJob], "an open errand works on it")
        XCTAssertEqual(model.actions(try item(model, "ran")), [.runAsTask, .planAsJob], "its errand is closed")
        XCTAssertEqual(model.actions(try item(model, "done")), [])

        XCTAssertEqual(model.startNote(try item(model, "done")), "Open it again to start work on it.")
        XCTAssertEqual(model.startNote(try item(model, "planned")), "It is planned as a commission.")
        XCTAssertEqual(model.startNote(try item(model, "running")), "An errand works on it.")
        XCTAssertTrue(model.startNote(try item(model, "open")).hasPrefix("An errand: one agent"))
    }
}
