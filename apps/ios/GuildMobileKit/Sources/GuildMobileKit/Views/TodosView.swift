import AgentKit
import SwiftUI

/// The To-dos page: every followed repo's to-dos, open ones first, with a repo filter and a way
/// to add one.
struct TodosView: View {
    let home: HomeModel
    @State private var model: TodosModel
    @State private var adding = false
    @Environment(\.dismiss) private var dismiss

    init(home: HomeModel) {
        self.home = home
        _model = State(initialValue: TodosModel(home: home))
    }

    var body: some View {
        NavigationStack {
            let todos = model.todos
            List {
                if model.repos.count > 1 {
                    Picker("Repo", selection: $model.repo) {
                        Text("All repos").tag(CloudRepo?.none)
                        ForEach(model.repos, id: \.self) { Text($0.slug).tag(Optional($0)) }
                    }
                }
                let open = todos.filter { !$0.todo.done }
                if !open.isEmpty {
                    Section("To do") { rows(open) }
                }
                let done = todos.filter(\.todo.done)
                if !done.isEmpty {
                    Section("Done") { rows(done) }
                }
                if let error = model.error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .overlay {
                if todos.isEmpty {
                    ContentUnavailableView("No to-dos", systemImage: "checklist",
                                           description: Text("Add one here or in Guild on your Mac."))
                }
            }
            .navigationTitle("To-dos")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Done") { dismiss() } }
                ToolbarItem(placement: .primaryAction) {
                    Button("Add", systemImage: "plus") { adding = true }.disabled(home.machines.isEmpty)
                }
            }
            .sheet(isPresented: $adding) { NewTodoView(draft: TodoDraft(home: home, repo: model.repo)) }
        }
    }

    private func rows(_ items: [TodoItem]) -> some View {
        ForEach(items) { item in
            NavigationLink { TodoDetailView(item: item, model: model) } label: {
                TodoRowView(item: item, place: model.place(item))
            }
            .swipeActions(edge: .leading) {
                Button(item.todo.done ? "Open again" : "Done", systemImage: item.todo.done ? "arrow.uturn.backward" : "checkmark") {
                    Task { await model.setDone(item, !item.todo.done) }
                }
                .tint(.green)
            }
        }
    }
}

/// One to-do: its title, notes, and where it is kept.
struct TodoRowView: View {
    let item: TodoItem
    /// Its repo, and whose it is when it is a teammate's.
    let place: String

    var body: some View {
        HStack(spacing: 12) {
            Image(systemName: item.todo.done ? "checkmark.circle.fill" : "circle")
                .foregroundStyle(item.todo.done ? Color.green : Color.secondary)
                .accessibilityLabel(item.todo.done ? "Done" : "To do")
            VStack(alignment: .leading, spacing: 2) {
                Text(item.todo.title).lineLimit(2)
                if !item.todo.notes.isEmpty {
                    Text(item.todo.notes).font(.footnote).foregroundStyle(.secondary).lineLimit(2)
                }
                Text(place).font(.caption).foregroundStyle(.secondary)
            }
        }
        .opacity(item.todo.done ? 0.55 : 1)
    }
}

/// A to-do's page: edit its title and notes, mark it done, and start work on it. It follows the
/// to-do as its Mac changes it.
struct TodoDetailView: View {
    let model: TodosModel
    private let opened: TodoItem
    @State private var title: String
    @State private var notes: String
    @State private var planning = false

    init(item: TodoItem, model: TodosModel) {
        opened = item
        self.model = model
        _title = State(initialValue: item.todo.title)
        _notes = State(initialValue: item.todo.notes)
    }

    var body: some View {
        let item = model.item(opened.id) ?? opened
        Form {
            Section {
                TextField("Title", text: $title, axis: .vertical).lineLimit(1...4)
                TextField("Notes", text: $notes, axis: .vertical).lineLimit(3...10)
                Button("Save") { Task { await model.edit(item, title: title, notes: notes) } }
                    .disabled(model.acting || (title == item.todo.title && notes == item.todo.notes))
            } footer: {
                Text(model.place(item))
            }
            Section {
                Button(item.todo.done ? "Open again" : "Mark done") { Task { await model.setDone(item, !item.todo.done) } }
                ForEach(model.actions(item), id: \.self) { action in
                    Button(action.title, systemImage: action.symbol) {
                        if action == .planAsJob { planning = true } else { Task { await model.run(item, action) } }
                    }
                }
            } footer: {
                Text(model.startNote(item))
            }
            .disabled(model.acting)
            if let command = model.latest(for: item) {
                Section { SentRow(command: command) }
            }
            if let error = model.error {
                Section { Text(error).foregroundStyle(.red) }
            }
        }
        .navigationTitle("To-do")
        .navigationBarTitleDisplayMode(.inline)
        .confirmationDialog("Plan as commission", isPresented: $planning, titleVisibility: .visible) {
            Button("Plan as commission") { Task { await model.run(item, .planAsJob) } }
        } message: {
            Text("A master plans it with you, then builders build it.")
        }
    }
}

/// Adding a to-do to one of the person's own Macs.
struct NewTodoView: View {
    @State var draft: TodoDraft
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Title", text: $draft.title, axis: .vertical).lineLimit(1...4)
                    TextField("Notes", text: $draft.notes, axis: .vertical).lineLimit(3...10)
                }
                Section {
                    MacChoicePickers(choice: draft.choice)
                } footer: {
                    Text("The to-do goes to one of your own Macs that syncs the repo.")
                }
                if let error = draft.error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle("New to-do")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Add") { Task { if await draft.add() { dismiss() } } }.disabled(!draft.canAdd)
                }
            }
        }
    }
}
