import AgentKit
import SwiftUI
import UniformTypeIdentifiers

/// What "Your rubrics" holds: the written rubrics as the daemon has them, and every call to /v1/rubrics.
@MainActor
final class RubricLibraryModel: ObservableObject {
    @Published var items: [RubricDocItem] = []
    @Published var loaded = false
    @Published var busy = false
    @Published var error = ""

    func load(_ model: AppModel) async {
        if SnapshotFixture.useFixtures { loaded = true; return }
        do {
            items = RubricDocItem.list(try await model.getJSON(RubricLibraryText.path()))
            error = ""
        } catch {
            self.error = "Could not load your rubrics: \(errorText(error))"
        }
        await model.reloadProjects()
        loaded = true
    }

    /// Runs a call, keeps the list in step with the daemon and returns the failure in words, or "".
    private func run(_ model: AppModel, _ work: () async throws -> Void) async -> String {
        if SnapshotFixture.useFixtures { return "" }
        busy = true
        defer { busy = false }
        do {
            try await work()
            items = RubricDocItem.list(try await model.getJSON(RubricLibraryText.path()))
            error = ""
            return ""
        } catch {
            return errorText(error)
        }
    }

    func create(_ model: AppModel, draft: RubricDocDraft) async -> String {
        await run(model) { _ = try await model.postJSON(RubricLibraryText.path(), draft.body) }
    }

    func replace(_ model: AppModel, id: String, draft: RubricDocDraft) async -> String {
        await run(model) { _ = try await model.client.json("PUT", RubricLibraryText.path(id), draft.body) }
    }

    func remove(_ model: AppModel, _ item: RubricDocItem) async {
        let failure = await run(model) { _ = try await model.client.json("DELETE", RubricLibraryText.path(item.id)) }
        if !failure.isEmpty { error = failure }
    }
}

enum RubricSheetMode: Identifiable {
    case new
    case edit(String)

    var id: String {
        switch self {
        case .new: return "new"
        case .edit(let id): return "edit:" + id
        }
    }
}

/// Your written rubrics: zero or more, each with rules a reviewer judges and Python checks the daemon runs. Used in
/// Settings > Rubrics and in the setup steps, so both look and behave the same.
struct RubricLibraryView: View {
    @EnvironmentObject var model: AppModel
    @StateObject private var library = RubricLibraryModel()
    @State private var sheet: RubricSheetMode?
    @State private var guideError = ""

    /// The routing guide as saved: plain text the planner reads when it picks a builder for each piece.
    private var guide: String { (model.settings["work_routing_guide"] as? String) ?? "" }

    var body: some View {
        Form {
            Section {
                if library.loaded && library.items.isEmpty {
                    EmptyState(symbol: "checklist", title: "No rubrics yet",
                               message: "A rubric is a set of rules every piece of work is held to. Write the rules in plain text, and add a small Python check for anything a script can test. You can have as many as you like, or none.") {
                        Button("Write a rubric") { sheet = .new }.buttonStyle(.borderedProminent)
                    }
                }
                ForEach(library.items) { item in row(item) }
                ErrorLine(text: library.error)
            } header: {
                HStack {
                    Text("Your rubrics")
                    Spacer()
                    if library.busy { ProgressView().controlSize(.small) }
                    Button("New rubric") { sheet = .new }
                }
            } footer: {
                Text("An inspector judges the written rules. A check passes when its script exits with 0, and a failed check always asks for changes. Changes apply to new commissions; commissions already running keep the rubrics they started with.")
            }
            routingGuideSection
        }
        .formStyle(.grouped)
        .task { await library.load(model) }
        .sheet(item: $sheet) { mode in
            RubricFormSheet(library: library, mode: mode) { sheet = nil }
                .environmentObject(model)
        }
    }

    private var routingGuideSection: some View {
        Section {
            if guide.isEmpty {
                Text("No guide. The master picks journeymen from the grade alone.").foregroundStyle(.secondary)
            } else {
                Text(guide).font(AppFont.body).lineLimit(6).textSelection(.enabled)
                Text("\(guide.count) characters").font(AppFont.meta).foregroundStyle(.secondary)
            }
            ErrorLine(text: guideError)
        } header: {
            HStack {
                Text("How the master picks journeymen")
                Spacer()
                Button(guide.isEmpty ? "Upload a guide…" : "Replace…") { chooseGuide() }
                if !guide.isEmpty { Button("Remove") { saveGuide("") } }
            }
        } footer: {
            Text("Upload a plain text or Markdown file, for example “docs and renames go to the smallest model; anything touching billing goes to the strongest”. The master follows it when it chooses a model for each piece. It never lets a model that is unavailable or over budget through. Changes apply to new commissions.")
        }
    }

    private func chooseGuide() {
        let panel = NSOpenPanel()
        panel.title = "Choose a routing guide"
        panel.message = "A plain text or Markdown file, up to 64 KB."
        panel.prompt = "Upload"
        panel.canChooseFiles = true
        panel.canChooseDirectories = false
        panel.allowsMultipleSelection = false
        panel.allowedContentTypes = [.plainText, .text, UTType(filenameExtension: "md") ?? .plainText]
        guard panel.runModal() == .OK, let url = panel.url else { return }
        guard let text = try? String(contentsOf: url, encoding: .utf8) else {
            guideError = "That file could not be read as text."
            return
        }
        guard text.utf8.count <= 64 << 10 else {
            guideError = "That file is larger than 64 KB."
            return
        }
        saveGuide(text)
    }

    private func saveGuide(_ text: String) {
        guideError = ""
        Task {
            guideError = await saveSettings(model, [("work_routing_guide", text)])
        }
    }

    private func row(_ item: RubricDocItem) -> some View {
        HStack(alignment: .top, spacing: AppSpacing.xl) {
            IconTile(symbol: "checklist", size: 32)
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                Text(item.name).font(AppFont.label).lineLimit(1)
                if !item.description.isEmpty {
                    Text(item.description).font(AppFont.body).foregroundStyle(.secondary).lineLimit(2)
                }
                Text([item.projectsText(titles: model.projectTitles), item.holdsText].joined(separator: " · "))
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer(minLength: AppSpacing.md)
            Button { sheet = .edit(item.id) } label: { Image(systemName: "pencil") }
                .buttonStyle(.borderless).help("Edit this rubric").accessibilityLabel("Edit \(item.name)")
            Button { remove(item) } label: { Image(systemName: "trash") }
                .buttonStyle(.borderless).help("Remove this rubric").accessibilityLabel("Remove \(item.name)")
        }
    }

    private func remove(_ item: RubricDocItem) {
        guard confirmAction("Remove \(item.name)?", "Its rules and checks are deleted. Commissions already running keep their copy. This cannot be undone.", "Remove") else { return }
        Task { await library.remove(model, item) }
    }
}

/// Writes a new rubric or edits one, in a sheet.
struct RubricFormSheet: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var library: RubricLibraryModel
    let mode: RubricSheetMode
    let close: () -> Void
    @State private var draft = RubricDocDraft()
    @State private var started = false
    @State private var working = false
    @State private var problem = ""

    private var saved: RubricDocItem? {
        if case .edit(let id) = mode { return library.items.first { $0.id == id } }
        return nil
    }

    private var title: String { saved.map { "Edit " + $0.name } ?? "New rubric" }
    private var problems: [String] { draft.problems }

    var body: some View {
        VStack(spacing: 0) {
            Form {
                Section {
                    TextField("Name", text: $draft.name, prompt: Text("House style"))
                    TextField("What it is for", text: $draft.description, prompt: Text("How we write and structure code"), axis: .vertical).lineLimit(1...3)
                }
                Section {
                    Picker("Applies to", selection: $draft.everyProject) {
                        Text("Every project").tag(true)
                        Text("Only some projects").tag(false)
                    }
                    .pickerStyle(.radioGroup)
                    if !draft.everyProject {
                        if model.projectNames.isEmpty { Text("There are no projects yet.").foregroundStyle(.secondary) }
                        ForEach(model.projectNames, id: \.self) { name in
                            Toggle(model.projectTitle(name), isOn: Binding(
                                get: { draft.projects.contains(name) },
                                set: { on in if on { draft.projects.insert(name) } else { draft.projects.remove(name) } }))
                        }
                    }
                } header: { Text("Projects") }
                Section {
                    TextEditor(text: $draft.markdown)
                        .font(AppFont.body).frame(minHeight: 140)
                } header: { Text("Rules an inspector judges") } footer: {
                    Text("Plain text or markdown. The inspector reads these and says whether each piece of work meets them. Journeymen and the master see them too.")
                }
                Section {
                    if draft.checks.isEmpty { Text("None. Add a check for anything a script can test.").foregroundStyle(.secondary) }
                    ForEach($draft.checks) { $check in
                        VStack(alignment: .leading, spacing: AppSpacing.sm) {
                            HStack {
                                TextField("Name", text: $check.name, prompt: Text("no-todo-comments")).textFieldStyle(.roundedBorder)
                                Button { draft.checks.removeAll { $0.uid == check.uid } } label: { Image(systemName: "minus.circle") }
                                    .buttonStyle(.borderless).help("Remove this check").accessibilityLabel("Remove check \(check.name)")
                            }
                            TextEditor(text: $check.script)
                                .font(AppFont.code).frame(minHeight: 110)
                                .overlay(RoundedRectangle(cornerRadius: 6).stroke(.quaternary))
                        }
                        .padding(.vertical, AppSpacing.xs)
                    }
                    Button("Add a check") { draft.addCheck(script: RubricLibraryText.checkTemplate) }
                } header: { Text("Python checks") } footer: {
                    Text("Each check is a Python 3 script. It runs from the top folder of the finished work, and passes when it exits with 0. Anything it prints is shown if it fails.")
                }
            }
            .formStyle(.grouped)
            Divider()
            HStack {
                if working { ProgressView().controlSize(.small) }
                VStack(alignment: .leading, spacing: 2) {
                    ErrorLine(text: problem)
                    if problem.isEmpty, let first = problems.first, started { Text(first).font(AppFont.meta).foregroundStyle(.secondary) }
                }
                Spacer()
                Button("Cancel", role: .cancel) { close() }.keyboardShortcut(.cancelAction)
                Button(saved == nil ? "Add" : "Save") { Task { await submit() } }
                    .keyboardShortcut(.defaultAction).buttonStyle(.borderedProminent)
                    .disabled(working || !problems.isEmpty)
            }
            .padding()
        }
        .frame(width: 620, height: SnapshotFixture.useFixtures ? 1200 : 680)
        .navigationTitle(title)
        .onAppear {
            guard !started else { return }
            started = true
            if let s = saved { draft = RubricDocDraft(s) }
        }
    }

    private func submit() async {
        problem = ""
        working = true
        defer { working = false }
        let failure: String
        if let saved {
            failure = draft.differs(from: saved) ? await library.replace(model, id: saved.id, draft: draft) : ""
        } else {
            failure = await library.create(model, draft: draft)
        }
        if failure.isEmpty { close() } else { problem = failure }
    }
}
