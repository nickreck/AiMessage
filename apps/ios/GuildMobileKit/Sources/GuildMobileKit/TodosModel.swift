import AgentKit
import Foundation
import Observation

/// A to-do of a followed repo, and whose it is.
public struct TodoItem: Identifiable, Equatable, Sendable {
    /// The repo it belongs to.
    public let repo: CloudRepo
    /// The GitHub login of the Mac that keeps it.
    public let login: String
    /// The to-do as its Mac last wrote it.
    public let todo: CloudTodo

    public var id: String { "\(repo.slug)/\(todo.id)" }

    init(repo: CloudRepo, _ held: RepoMirror.Item<CloudTodo>) {
        self.repo = repo
        login = held.record.login
        todo = held.body
    }

    /// Whether it matches the search words: its title, notes, repo and owner, any case.
    func matches(_ query: String) -> Bool {
        let hay = [todo.title, todo.notes, repo.slug, login].joined(separator: " ").lowercased()
        return query.lowercased().split(whereSeparator: \.isWhitespace).allSatisfy { hay.contains($0) }
    }
}

/// Every live to-do the mirrors hold, made once per page draw: open ones first, then the newest
/// change first.
public struct TodoList {
    public let items: [TodoItem]

    init(_ mirrors: [CloudRepo: RepoMirror]) {
        items = mirrors.values.flatMap { mirror in mirror.todos.map { TodoItem(repo: mirror.repo, $0) } }
            .sorted { a, b in
                if a.todo.done != b.todo.done { return !a.todo.done }
                let (at, bt) = (a.todo.updatedAt ?? .distantPast, b.todo.updatedAt ?? .distantPast)
                return at != bt ? at > bt : a.id < b.id
            }
    }

    /// The repos that have to-dos, for the filter.
    public var repos: [CloudRepo] { Set(items.map(\.repo)).sorted() }

    /// The to-dos of repo, or of every repo for nil.
    public func items(in repo: CloudRepo?) -> [TodoItem] { repo.map { r in items.filter { $0.repo == r } } ?? items }
}

/// The To-dos page: the to-dos of every repo followed, kept by the Macs that sync them. A new one
/// goes to one of the person's own Macs that syncs its repo; editing, finishing and running one
/// asks the Mac that keeps it.
@MainActor
@Observable
public final class TodosModel {
    /// The repo to list alone; nil for every repo.
    public var repo: CloudRepo?
    /// True while a command is on its way to the cloud.
    public private(set) var acting = false
    /// Why the last command about each to-do was not sent, by to-do id.
    public private(set) var errors: [String: String] = [:]

    @ObservationIgnored private let home: HomeModel

    public init(home: HomeModel) { self.home = home }

    /// Every to-do the mirrors hold; a page reads it once per draw.
    public var list: TodoList { TodoList(home.mirrors) }

    /// The to-do as its Mac last wrote it; nil once it is gone.
    public func current(_ item: TodoItem) -> TodoItem? {
        home.mirrors[item.repo]?.todo(item.todo.id).map { TodoItem(repo: item.repo, $0) }
    }

    /// Why the last command about a to-do was not sent.
    public func error(for item: TodoItem) -> String? { errors[item.id] }

    /// Forgets why a to-do's last command was not sent, once it is stale.
    public func clearError(for item: TodoItem) { errors[item.id] = nil }

    /// Where a to-do is kept: its repo, and whose it is when it is a teammate's.
    public func place(_ item: TodoItem) -> String {
        item.login.isEmpty || NavOwnerFilter.sameLogin(item.login, home.me) ? item.repo.slug : "\(item.repo.slug) · \(item.login)"
    }

    /// The newest command sent from here about a to-do.
    public func latest(for item: TodoItem) -> SentCommand? { home.latest(for: item.todo.id, in: item.repo) }

    /// What a to-do offers, as on the Mac: Run as errand while no open errand works on it, and
    /// Plan as commission until it is planned; a done to-do offers neither.
    public func actions(_ item: TodoItem) -> [TodoStyle.Action] {
        TodoStyle.actions(done: item.todo.done, workID: item.todo.workID, linkedTaskOpen: errandOpen(item))
    }

    /// Why the start buttons are what they are: what a done or started to-do is waiting for, or
    /// what each way of starting means.
    public func startNote(_ item: TodoItem) -> String {
        if item.todo.done { return "Open it again to start work on it." }
        var notes: [String] = []
        if !item.todo.workID.isEmpty { notes.append("It is planned as a commission.") }
        if errandOpen(item) { notes.append("An errand works on it.") }
        guard notes.isEmpty else { return notes.joined(separator: " ") }
        return "An errand: one agent works on it straight away. A commission: a master plans it with you, then builders build it."
    }

    /// Whether an errand started from it is still open.
    private func errandOpen(_ item: TodoItem) -> Bool {
        guard !item.todo.sessionID.isEmpty, let errand = home.mirrors[item.repo]?.session(item.todo.sessionID) else { return false }
        return !errand.body.closed
    }

    /// Asks the Mac that keeps it to set the fields given, trimmed; nil leaves one as it is. A
    /// title cannot be emptied. Returns whether it was sent.
    func edit(_ item: TodoItem, title: String?, notes: String?) async -> Bool {
        let title = title?.trimmingCharacters(in: .whitespacesAndNewlines)
        let notes = notes?.trimmingCharacters(in: .whitespacesAndNewlines)
        if title?.isEmpty == true {
            errors[item.id] = "A to-do needs a title."
            return false
        }
        return await send(.todoUpdate(title: title, notes: notes), to: item, about: "Edit the to-do \(item.todo.title)")
    }

    /// Marks it done, or open again.
    public func setDone(_ item: TodoItem, _ done: Bool) async {
        let about = done ? "Mark \(item.todo.title) done" : "Open \(item.todo.title) again"
        await send(.todoUpdate(done: done), to: item, about: about)
    }

    /// Starts work on it: an errand, or a commission a master plans first.
    public func run(_ item: TodoItem, _ action: TodoStyle.Action) async {
        let kind: CloudWorkKind = action == .runAsTask ? .errand : .commission
        let about = kind == .errand ? "Run \(item.todo.title) as an errand" : "Plan \(item.todo.title) as a commission"
        await send(.todoRun(as: kind), to: item, about: about)
    }

    @discardableResult
    private func send(_ action: CloudAction, to item: TodoItem, about title: String) async -> Bool {
        acting = true
        defer { acting = false }
        do {
            try await home.send(action, to: item.todo.id, in: item.repo, about: title)
            errors[item.id] = nil
            return true
        } catch {
            errors[item.id] = CloudLink.text(error)
            return false
        }
    }
}

/// A to-do's page as the person edits it: a field left alone follows the Mac's newest write, and
/// saving sends only the fields the person changed.
@MainActor
@Observable
public final class TodoEditor {
    /// The person's edits; nil for a field left alone.
    private var titleEdit: String?
    private var notesEdit: String?

    @ObservationIgnored private let opened: TodoItem
    @ObservationIgnored private let model: TodosModel

    public init(item: TodoItem, model: TodosModel) {
        opened = item
        self.model = model
    }

    /// The to-do as its Mac last wrote it; as first opened once it is gone.
    public var item: TodoItem { model.current(opened) ?? opened }

    /// The title shown: the person's edit, else the newest write.
    public var title: String {
        get { titleEdit ?? item.todo.title }
        set { titleEdit = newValue }
    }

    /// The notes shown: the person's edit, else the newest write.
    public var notes: String {
        get { notesEdit ?? item.todo.notes }
        set { notesEdit = newValue }
    }

    /// Why the to-do's last command was not sent.
    public var error: String? { model.error(for: opened) }

    /// Whether Save can be pressed: a field differs from the newest write.
    public var canSave: Bool {
        let (title, notes) = changes(over: item)
        return !model.acting && (title != nil || notes != nil)
    }

    /// The page came on screen: an error from an earlier visit is stale.
    public func open() { model.clearError(for: opened) }

    /// Sends the fields the person changed. Returns whether it was sent or nothing needed sending.
    public func save() async -> Bool {
        let current = item
        let (title, notes) = changes(over: current)
        guard title != nil || notes != nil else { return true }
        return await model.edit(current, title: title, notes: notes)
    }

    /// The edited fields, trimmed, that differ from current; nil for one left alone or the same.
    private func changes(over current: TodoItem) -> (title: String?, notes: String?) {
        func changed(_ edit: String?, _ held: String) -> String? {
            guard let edit = edit?.trimmingCharacters(in: .whitespacesAndNewlines),
                  edit != held.trimmingCharacters(in: .whitespacesAndNewlines)
            else { return nil }
            return edit
        }
        return (changed(titleEdit, current.todo.title), changed(notesEdit, current.todo.notes))
    }
}

/// The New to-do form: a title, notes, and the repo and Mac it goes to, one of the person's own
/// Macs that syncs the repo.
@MainActor
@Observable
public final class TodoDraft {
    /// The repo and the Mac it is added to.
    public let choice: MacChoice
    /// What the to-do is, in a few words.
    public var title = ""
    /// More about it, if anything.
    public var notes = ""
    /// True while it is on its way to the cloud.
    public private(set) var busy = false
    /// Why it was not added.
    public private(set) var error: String?

    @ObservationIgnored private let home: HomeModel

    /// repo is the one to add to, when one of the person's Macs syncs it.
    public init(home: HomeModel, repo: CloudRepo? = nil) {
        self.home = home
        choice = MacChoice(home: home, repo: repo)
    }

    private var trimmedTitle: String { title.trimmingCharacters(in: .whitespacesAndNewlines) }

    /// Whether Add can be pressed.
    public var canAdd: Bool { !busy && !trimmedTitle.isEmpty && choice.machine != nil }

    /// Asks the chosen Mac to add it. Returns whether it was sent, with error saying why not.
    public func add() async -> Bool {
        guard canAdd, let repo = choice.repo, let mac = choice.machine else { return false }
        busy = true
        defer { busy = false }
        let notes = notes.trimmingCharacters(in: .whitespacesAndNewlines)
        do {
            try await home.send(.todoCreate(title: trimmedTitle, notes: notes), to: mac.machineID, in: repo,
                                about: "Add the to-do \(trimmedTitle)")
            error = nil
            return true
        } catch {
            self.error = CloudLink.text(error)
            return false
        }
    }
}
