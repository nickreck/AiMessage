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
        try XCTUnwrap(model.list.items.first { $0.repo == Samples.shop && $0.todo.id == id }, file: file, line: line)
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
        XCTAssertEqual(model.list.items.map(\.todo.title), ["New", "Old", "Finished"], "a deleted one and other kinds are left out")
        XCTAssertEqual(model.list.repos, [Samples.shop])
    }

    func testTheRepoFilterListsOneRepoAlone() async {
        rig.cloud.store([Samples.todo("d1", seq: 1, title: "Write the guide")], in: Samples.docs)
        let (_, model) = await todos([Samples.todo("t1", seq: 1)],
                                     machines: [Samples.machine("m1", name: "Studio", repos: [Samples.shop, Samples.docs])])
        let list = model.list
        XCTAssertEqual(list.repos, [Samples.docs, Samples.shop])
        XCTAssertEqual(list.items(in: nil).count, 2)
        XCTAssertEqual(list.items(in: Samples.docs).map(\.todo.title), ["Write the guide"])
        XCTAssertEqual(list.items(in: Samples.shop).map(\.todo.title), ["Buy milk"])
    }

    func testAChangeOnTheFeedReachesTheList() async throws {
        let (_, model) = await todos([Samples.todo("t1", seq: 1, title: "Buy milk")])
        let opened = try item(model, "t1")
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.todo("t1", seq: 2, title: "Buy oat milk", done: true).record))
        await eventually("the new title") { model.list.items.first?.todo.title == "Buy oat milk" }
        XCTAssertEqual(model.current(opened)?.todo.done, true, "a page reads the newest write too")

        feed.continuation.yield(.record(Samples.record("todo", "t1", seq: 3, body: nil).record))
        await eventually("the to-do gone") { model.current(opened) == nil }
        XCTAssertEqual(TodoEditor(item: opened, model: model).item, opened, "a page whose to-do is gone shows it as opened")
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
        let titled = TodoEditor(item: try item(model, "t1"), model: model)
        titled.title = " Buy oat milk "
        XCTAssertTrue(titled.canSave)
        let sentTitle = await titled.save()
        XCTAssertTrue(sentTitle)
        let noted = TodoEditor(item: try item(model, "t1"), model: model)
        noted.notes = "Two litres"
        let sentNotes = await noted.save()
        XCTAssertTrue(sentNotes)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.todoUpdate(title: "Buy oat milk"), .todoUpdate(notes: "Two litres")])
        XCTAssertEqual(rig.cloud.sent.map(\.target), ["t1", "t1"], "sent to the to-do itself")
        XCTAssertEqual(home.sent.first?.title, "Edit the to-do Buy milk")
    }

    func testAFieldLeftAloneFollowsTheMacSoSavingDoesNotRevertIt() async throws {
        let (_, model) = await todos([Samples.todo("t1", seq: 1, title: "Buy milk", notes: "Oat")])
        let editor = TodoEditor(item: try item(model, "t1"), model: model)
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.todo("t1", seq: 2, title: "Buy oat milk", notes: "Oat").record))
        await eventually("the Mac's new title") { editor.title == "Buy oat milk" }

        editor.notes = "Two litres"
        let saved = await editor.save()
        XCTAssertTrue(saved)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.todoUpdate(notes: "Two litres")], "the notes only, not the old title")
    }

    func testAFieldThePersonEditedKeepsTheEditWhenTheMacWrites() async throws {
        let (_, model) = await todos([Samples.todo("t1", seq: 1, title: "Buy milk", notes: "Oat")])
        let editor = TodoEditor(item: try item(model, "t1"), model: model)
        editor.title = "Buy bread"
        let feed = try await unwrap(rig.openFeed())
        feed.continuation.yield(.record(Samples.todo("t1", seq: 2, title: "Buy oat milk", notes: "Soy").record))
        await eventually("the Mac's new notes") { editor.notes == "Soy" }
        XCTAssertEqual(editor.title, "Buy bread")

        let saved = await editor.save()
        XCTAssertTrue(saved)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.todoUpdate(title: "Buy bread")])
    }

    func testAnUnchangedEditSendsNothingAndAnEmptyTitleIsRefused() async throws {
        let (_, model) = await todos([Samples.todo("t1", seq: 1, title: "Buy milk", notes: "Oat")])
        let todo = try item(model, "t1")
        let editor = TodoEditor(item: todo, model: model)
        XCTAssertFalse(editor.canSave, "nothing typed")
        editor.title = "Buy milk "
        editor.notes = " Oat"
        XCTAssertFalse(editor.canSave, "the same words")
        let unchanged = await editor.save()
        XCTAssertTrue(unchanged)

        editor.title = "  "
        XCTAssertTrue(editor.canSave)
        let empty = await editor.save()
        XCTAssertFalse(empty)
        XCTAssertEqual(editor.error, "A to-do needs a title.")
        XCTAssertEqual(model.error(for: todo), "A to-do needs a title.")
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }

    func testEditRefusesABlankTitleAndTrimsWhatItSends() async throws {
        let (_, model) = await todos([Samples.todo("t1", seq: 1, title: "Buy milk", notes: "Oat")])
        let todo = try item(model, "t1")
        let blank = await model.edit(todo, title: "  ", notes: nil)
        XCTAssertFalse(blank)
        XCTAssertEqual(model.error(for: todo), "A to-do needs a title.")
        XCTAssertTrue(rig.cloud.sent.isEmpty, "a blank title is never sent")

        let sent = await model.edit(todo, title: " Buy bread\n", notes: " Two ")
        XCTAssertTrue(sent)
        XCTAssertEqual(rig.cloud.sent.map(\.action), [.todoUpdate(title: "Buy bread", notes: "Two")])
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

    func testARefusalIsKeptForItsOwnTodoUntilItsPageOpensAgain() async throws {
        let (_, model) = await todos([Samples.todo("t1", seq: 1), Samples.todo("t2", seq: 2, title: "Call Bob")])
        let (milk, bob) = (try item(model, "t1"), try item(model, "t2"))
        rig.cloud.failNextSend(CloudError.machineRefused("That to-do is gone."))
        await model.setDone(milk, true)
        XCTAssertEqual(model.error(for: milk), "That to-do is gone.")
        XCTAssertNil(model.error(for: bob), "another to-do's error is its own")
        XCTAssertFalse(model.acting)

        rig.cloud.failNextSend(CloudError.machineRefused("Bob's Mac is busy."))
        await model.setDone(bob, true)
        TodoEditor(item: milk, model: model).open()
        XCTAssertNil(model.error(for: milk), "opening its page clears the stale error")
        XCTAssertEqual(model.error(for: bob), "Bob's Mac is busy.")

        await model.setDone(bob, true)
        XCTAssertNil(model.error(for: bob), "a command that goes through clears it")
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
