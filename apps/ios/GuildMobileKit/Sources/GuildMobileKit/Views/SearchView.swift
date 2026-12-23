import AgentKit
import SwiftUI

/// What Search finds: the commissions, errands and to-dos whose title, repo or person (and a
/// to-do's notes) hold every word typed. Nothing before a word is typed.
struct SearchResults {
    /// The commissions and errands found, the newest change first.
    let work: [CloudTeammateItem]
    /// The to-dos found, open ones first.
    let todos: [TodoItem]

    init(query: String, items: [CloudTeammateItem], todos: [TodoItem]) {
        let query = query.trimmingCharacters(in: .whitespaces)
        guard !query.isEmpty else {
            work = []
            self.todos = []
            return
        }
        work = items.filter { CloudTeammates.matches($0, query: query, projectTitle: $0.project) }
            .sorted { a, b in
                let (at, bt) = (a.updatedAt ?? .distantPast, b.updatedAt ?? .distantPast)
                return at != bt ? at > bt : a.id < b.id
            }
        self.todos = todos.filter { $0.matches(query) }
    }

    var isEmpty: Bool { work.isEmpty && todos.isEmpty }
}

/// The phone's stand-in for the Mac's palette: finds any commission, errand or to-do and opens it.
struct SearchView: View {
    let home: HomeModel
    /// Opens a commission or errand on Home.
    let open: (Destination) -> Void
    @State private var query = ""
    @State private var todos: TodosModel
    @Environment(\.dismiss) private var dismiss

    init(home: HomeModel, open: @escaping (Destination) -> Void) {
        self.home = home
        self.open = open
        _todos = State(initialValue: TodosModel(home: home))
    }

    var body: some View {
        NavigationStack {
            let results = SearchResults(query: query, items: home.items, todos: todos.list.items)
            List {
                if !results.work.isEmpty {
                    Section("Commissions and errands") {
                        ForEach(results.work) { item in
                            let entry = CloudTeammates.entry(item, projectTitle: item.project, me: home.me)
                            Button { open(Destination(item)) } label: {
                                HomeRowView(entry: entry, viewers: home.viewers(of: entry), me: home.me)
                            }
                            .foregroundStyle(.primary)
                        }
                    }
                }
                if !results.todos.isEmpty {
                    Section("To-dos") {
                        ForEach(results.todos) { item in
                            NavigationLink { TodoDetailView(item: item, model: todos) } label: {
                                TodoRowView(item: item, place: todos.place(item), error: todos.error(for: item))
                            }
                        }
                    }
                }
            }
            .overlay {
                if query.trimmingCharacters(in: .whitespaces).isEmpty {
                    ContentUnavailableView("Search", systemImage: "magnifyingglass",
                                           description: Text("Find a commission, errand or to-do by its title, repo or person."))
                } else if results.isEmpty {
                    ContentUnavailableView.search(text: query)
                }
            }
            .searchable(text: $query, placement: .navigationBarDrawer(displayMode: .always),
                        prompt: "Title, repo or person")
            .navigationTitle("Search")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
    }
}
