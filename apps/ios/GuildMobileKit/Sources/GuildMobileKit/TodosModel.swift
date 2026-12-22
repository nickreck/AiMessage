import AgentKit
import Foundation
import Observation

/// A to-do of a followed repo, and whose it is.
public struct TodoItem: Identifiable, Equatable, Sendable {
    public let repo: CloudRepo
    /// The GitHub login of the Mac that keeps it.
    public let login: String
    public let todo: CloudTodo

    public var id: String { "\(repo.slug)/\(todo.id)" }

    /// Every live to-do the mirrors hold: open ones first, then the newest change first.
    static func all(_ mirrors: [CloudRepo: RepoMirror]) -> [TodoItem] {
        mirrors.values.flatMap { mirror in
            mirror.todos.map { TodoItem(repo: mirror.repo, login: $0.record.login, todo: $0.body) }
        }.sorted { a, b in
            if a.todo.done != b.todo.done { return !a.todo.done }
            let (at, bt) = (a.todo.updatedAt ?? .distantPast, b.todo.updatedAt ?? .distantPast)
            return at != bt ? at > bt : a.id < b.id
        }
    }

    /// Whether it matches the search words: its title, notes, repo and owner, any case.
    func matches(_ query: String) -> Bool {
        let hay = [todo.title, todo.notes, repo.slug, login].joined(separator: " ").lowercased()
        return query.lowercased().split(whereSeparator: \.isWhitespace).allSatisfy { hay.contains($0) }
    }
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
    /// Why the last command was not sent.
    public private(set) var error: String?

    @ObservationIgnored private let home: HomeModel

    public init(home: HomeModel) { self.home = home }

    /// The to-dos of the chosen repo, or of every repo.
    public var todos: [TodoItem] {
        TodoItem.all(home.mirrors).filter { repo == nil || $0.repo == repo }
    }

    /// The repos that have to-dos, for the filter.
    public var repos: [CloudRepo] { Set(TodoItem.all(home.mirrors).map(\.repo)).sorted() }

    /// The to-do with id as the mirrors hold it now, so a page shows the Mac's latest write.
    public func item(_ id: String) -> TodoItem? { TodoItem.all(home.mirrors).first { $0.id == id } }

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

    /// Asks the Mac that keeps it to change the title and the notes; only the fields that
    /// changed are sent, and nothing when neither did. Returns whether it was sent or nothing
    /// needed sending.
    public func edit(_ item: TodoItem, title: String, notes: String) async -> Bool {
        let title = title.trimmingCharacters(in: .whitespacesAndNewlines)
        let notes = notes.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !title.isEmpty else {
            error = "A to-do needs a title."
            return false
        }
        let newTitle = title == item.todo.title ? nil : title
        let newNotes = notes == item.todo.notes ? nil : notes
        guard newTitle != nil || newNotes != nil else { return true }
        return await send(.todoUpdate(title: newTitle, notes: newNotes), to: item, about: "Edit the to-do \(item.todo.title)")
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
            error = nil
            return true
        } catch {
            self.error = CloudLink.text(error)
            return false
        }
    }
}

/// The New to-do form: a title, notes, and the repo and Mac it goes to, one of the person's own
/// Macs that syncs the repo.
@MainActor
@Observable
public final class TodoDraft {
    /// The repo and the Mac it is added to.
    public let choice: MacChoice
    public var title = ""
    public var notes = ""
    public private(set) var busy = false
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
