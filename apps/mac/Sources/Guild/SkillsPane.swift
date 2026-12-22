import AgentKit
import AppKit
import SwiftUI
import UniformTypeIdentifiers

/// What the Skills pane holds: the library, the facts a skill can be marked with, and every call to /v1/skills.
/// A credential value goes out once, in a PUT, and is never kept: not here, not in a log, not on screen again.
@MainActor
final class SkillsEditorModel: ObservableObject {
    @Published var skills: [SkillItem] = []
    @Published var facts: [(id: String, question: String, category: String)] = []
    @Published var error = ""
    @Published var loaded = false
    @Published var busy = false

    func load(_ model: AppModel) async {
        if SnapshotFixture.useFixtures {
            skills = SkillItem.list(SnapshotFixture.skills)
            facts = GradingFacts.list(SnapshotFixture.routing.obj("grading_rubric"))
            loaded = true
            return
        }
        do {
            skills = SkillItem.list(try await model.getJSON("/v1/skills"))
            error = ""
        } catch {
            self.error = "Could not load skills: \(errorText(error))"
        }
        if let routing = try? await model.getJSON("/v1/work/routing") { facts = GradingFacts.list(routing.obj("grading_rubric")) }
        await model.reloadProjects()
        loaded = true
    }

    /// Runs a call, keeps the screen in step with the daemon and returns the failure in words, or "".
    private func run(_ model: AppModel, _ work: () async throws -> Void) async -> String {
        if SnapshotFixture.useFixtures { return "" }
        busy = true
        defer { busy = false }
        do {
            try await work()
            skills = SkillItem.list(try await model.getJSON("/v1/skills"))
            error = ""
            return ""
        } catch {
            return errorText(error)
        }
    }

    func importSkill(_ model: AppModel, path: String, draft: SkillDraft) async -> String {
        let id = SkillText.slug(draft.name, taken: Set(skills.map(\.id)))
        return await run(model) {
            let body = draft.importBody(path: path, id: id)
            _ = try await model.postJSON("/v1/skills/import", body)
            if !draft.risk.isEmpty { _ = try await model.client.json("PATCH", SkillText.path(id), ["risk": draft.risk.sorted()]) }
            if !draft.servers.isEmpty { _ = try await model.client.json("PATCH", SkillText.path(id), ["mcp_servers": draft.serversJSON]) }
        }
    }

    func create(_ model: AppModel, draft: SkillDraft, docs: [SkillDocDraft] = []) async -> String {
        let id = SkillText.slug(draft.name, taken: Set(skills.map(\.id)))
        return await run(model) {
            let body = draft.createBody(id: id)
            _ = try await model.postJSON("/v1/skills", body)
            try await self.saveDocs(model, id: id, description: draft.description, docs: docs, original: [])
        }
    }

    func save(_ model: AppModel, draft: SkillDraft, saved: SkillItem, docs: [SkillDocDraft] = [], original: [SkillDoc] = []) async -> String {
        await run(model) {
            if let body = draft.patch(against: saved) { _ = try await model.client.json("PATCH", SkillText.path(saved.id), body) }
            try await self.saveDocs(model, id: saved.id, description: draft.description, docs: docs, original: original)
        }
    }

    /// The instructions a skill has now (SKILL.md files). Empty when it has none or they cannot be read.
    func loadDocs(_ model: AppModel, id: String) async -> [SkillDoc] {
        if SnapshotFixture.useFixtures { return [] }
        guard let reply = try? await model.getJSON(SkillText.docPath(id)) else { return [] }
        return SkillDoc.list(reply)
    }

    /// Writes the pieces that are new or changed and removes the ones that are gone from `docs`.
    private func saveDocs(_ model: AppModel, id: String, description: String, docs: [SkillDocDraft], original: [SkillDoc]) async throws {
        var taken = Set(original.map(\.name))
        let before = Dictionary(uniqueKeysWithValues: original.map { ($0.name, $0) })
        for d in docs {
            if let name = d.savedName, before[name]?.body == d.markdown { continue }
            let name = d.savedName ?? SkillText.docName(d.title, taken: taken)
            taken.insert(name)
            _ = try await model.client.json("PUT", SkillText.docPath(id, name: name), d.body(description: description))
        }
        let kept = Set(docs.compactMap(\.savedName))
        for gone in original where !kept.contains(gone.name) {
            _ = try await model.client.json("DELETE", SkillText.docPath(id, name: gone.name))
        }
    }

    func remove(_ model: AppModel, _ skill: SkillItem) async {
        let failure = await run(model) { _ = try await model.client.json("DELETE", SkillText.path(skill.id)) }
        if !failure.isEmpty { error = SkillText.removeFailure(failure) }
    }

    /// Sends a credential value to the daemon, which puts it in the Keychain. Nothing is returned or remembered.
    func setSecret(_ model: AppModel, skill: SkillItem, name: String, value: String) async -> String {
        await run(model) { _ = try await model.client.json("PUT", SkillText.path(skill.id, secret: name), ["value": value]) }
    }

    func removeSecret(_ model: AppModel, skill: SkillItem, name: String) async -> String {
        await run(model) { _ = try await model.client.json("DELETE", SkillText.path(skill.id, secret: name)) }
    }

    /// Adds `keychain:NAME` to the skill's env, then sets its value when one is given.
    func addCredential(_ model: AppModel, skill: SkillItem, name: String, value: String) async -> String {
        if let problem = SkillRefs.nameProblem(name) { return problem }
        let name = name.trimmingCharacters(in: .whitespaces)
        if skill.env[name] != nil { return "\(name) is already a credential of this skill." }
        var env = skill.env
        env[name] = SkillRefs.keychainRef(name)
        return await run(model) {
            _ = try await model.client.json("PATCH", SkillText.path(skill.id), ["env": env])
            if !value.isEmpty { _ = try await model.client.json("PUT", SkillText.path(skill.id, secret: name), ["value": value]) }
        }
    }
}

enum SkillSheetMode: Identifiable {
    case importFrom(String)
    case toolServer
    case write
    case edit(String)

    var id: String {
        switch self {
        case .importFrom(let p): return "import:" + p
        case .toolServer: return "server"
        case .write: return "write"
        case .edit(let id): return "edit:" + id
        }
    }
}

/// Settings > Skills: what sessions can use beyond the code, such as a database or a cloud account.
struct SkillsPane: View {
    @EnvironmentObject var model: AppModel
    @StateObject private var editor = SkillsEditorModel()
    /// For Share with repo.
    @StateObject private var cloud = CloudSyncModel(daemon: AppModel.shared.client)
    @State private var sheet: SkillSheetMode?

    var body: some View {
        Form {
            Section {
                if editor.loaded && editor.skills.isEmpty {
                    EmptyState(symbol: "puzzlepiece.extension", title: "No skills yet",
                               message: "A skill gives an errand something to use besides the code, such as how your team deploys or a way to look at your database. Write one, add one from a folder or a .zip file, or add a tool server.") {
                        Button("Write a skill") { sheet = .write }.buttonStyle(.borderedProminent)
                    }
                }
                ForEach(editor.skills) { skill in row(skill) }
                ErrorLine(text: editor.error)
                ShareErrorLine(cloud: cloud)
            } header: {
                HStack {
                    Text("Skills")
                    Spacer()
                    if editor.busy { ProgressView().controlSize(.small) }
                    Menu("Add a skill") {
                        Button("Write a skill…") { sheet = .write }
                        Button("Import from a folder or .zip…") { chooseImport() }
                        Button("Add a tool server…") { sheet = .toolServer }
                    }
                    .menuStyle(.button).fixedSize()
                }
            } footer: {
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    Text("Read-only skills can also be used by the master and reviewer. Mark a skill read-only only when it cannot change anything outside the errand, and give it a read-only credential.")
                    Text("Credentials are kept in your Mac's Keychain. Guild never shows them again.")
                }
            }
        }
        .formStyle(.grouped)
        .task { await editor.load(model) }
        .task { await cloud.loadForSharing() }
        .sheet(item: $sheet) { mode in
            SkillFormSheet(mode: mode, editor: editor) { sheet = nil }
                .environmentObject(model)
        }
    }

    private func row(_ skill: SkillItem) -> some View {
        HStack(alignment: .top, spacing: AppSpacing.xl) {
            IconTile(symbol: skill.plugin ? "puzzlepiece.extension" : "server.rack", size: 32)
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                HStack(spacing: AppSpacing.sm) {
                    Text(skill.name).font(AppFont.label).lineLimit(1)
                    if skill.readOnly { TonePill(text: "Read-only", tone: .good) }
                    if skill.needsCredential { TonePill(text: "Needs a credential", tone: .wait) }
                }
                if !skill.description.isEmpty {
                    Text(skill.description).font(AppFont.body).foregroundStyle(.secondary).lineLimit(2)
                }
                Text([skill.projectsText(titles: model.projectTitles), skill.bringsText].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                if skill.needsCredential {
                    Text("Errands that use it will not start until " + PieceText.list(skill.missing.map(\.name)) + (skill.missing.count == 1 ? " is set." : " are set."))
                        .font(AppFont.meta).foregroundStyle(.orange).fixedSize(horizontal: false, vertical: true)
                }
            }
            Spacer(minLength: AppSpacing.md)
            ShareWithRepoMenu(item: .skill(id: skill.id), cloud: cloud)
            Button { sheet = .edit(skill.id) } label: { Image(systemName: "pencil") }
                .buttonStyle(.borderless).help("Edit this skill").accessibilityLabel("Edit \(skill.name)")
            Button { remove(skill) } label: { Image(systemName: "trash") }
                .buttonStyle(.borderless).help("Remove this skill").accessibilityLabel("Remove \(skill.name)")
        }
    }

    private func chooseImport() {
        let panel = NSOpenPanel()
        panel.title = "Choose a skill folder or a .zip file"
        panel.message = "A folder with a SKILL.md, a folder of skills, a plugin folder, or a .zip of one."
        panel.prompt = "Choose"
        panel.canChooseFiles = true
        panel.canChooseDirectories = true
        panel.allowsMultipleSelection = false
        panel.allowedContentTypes = [.folder, .zip]
        guard panel.runModal() == .OK, let url = panel.url else { return }
        sheet = .importFrom(url.path)
    }

    private func remove(_ skill: SkillItem) {
        guard confirmAction("Remove \(skill.name)?", "Its files and its credentials in the Keychain are deleted. This cannot be undone.", "Remove") else { return }
        Task { await editor.remove(model, skill) }
    }
}

// MARK: The form

/// Adds a skill (from a folder, or a tool server) or edits one, in a sheet.
struct SkillFormSheet: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var editor: SkillsEditorModel
    let mode: SkillSheetMode
    let close: () -> Void
    @State private var draft = SkillDraft()
    @State private var problem = ""
    @State private var started = false
    @State private var working = false
    @State private var showFacts = SnapshotFixture.openAll
    @State private var docs: [SkillDocDraft] = []
    @State private var originalDocs: [SkillDoc] = []
    @State private var nextDoc = 1

    init(mode: SkillSheetMode, editor: SkillsEditorModel, close: @escaping () -> Void) {
        self.mode = mode
        self.editor = editor
        self.close = close
    }

    private var saved: SkillItem? {
        if case .edit(let id) = mode { return editor.skills.first { $0.id == id } }
        return nil
    }

    private var title: String {
        switch mode {
        case .importFrom: return "Add a skill from files"
        case .toolServer: return "Add a tool server"
        case .write: return "Write a skill"
        case .edit: return "Edit " + (saved?.name ?? "skill")
        }
    }

    private var actionTitle: String {
        if case .edit = mode { return "Save" }
        return "Add"
    }

    private var writes: Bool {
        switch mode {
        case .write, .edit: return true
        default: return false
        }
    }

    private var problems: [String] {
        var out = draft.problems(requireServer: { if case .toolServer = mode { return true } else { return false } }())
        if case .write = mode, docs.isEmpty { out.append("Write the instructions: what the skill tells the agent.") }
        out += docs.compactMap(\.problem)
        return out
    }

    var body: some View {
        VStack(spacing: 0) {
            Form {
                if case .importFrom(let path) = mode {
                    Section { Text(path).font(AppFont.code).foregroundStyle(.secondary).lineLimit(2).truncationMode(.middle) }
                        header: { Text("From") } footer: { Text("The files are copied into Guild, so the original can go.") }
                }
                Section {
                    TextField("Name", text: $draft.name, prompt: Text("Production database"))
                    TextField("What it is for", text: $draft.description, prompt: Text("Query the read replica"), axis: .vertical).lineLimit(1...3)
                }
                if writes { instructionsSection }
                projectsSection
                Section {
                    Toggle("Read-only", isOn: $draft.readOnly)
                } footer: {
                    Text("Read-only skills can also be used by the master and reviewer. Turn it on only if nothing it does can change anything outside the errand.")
                }
                riskSection
                serversSection
                if let skill = saved { SkillCredentials(editor: editor, skillID: skill.id) }
                else {
                    Section { Text("Credentials are kept in your Mac's Keychain. Guild never shows them again. Add them after the skill exists.")
                        .font(AppFont.meta).foregroundStyle(.secondary) }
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
                Button(actionTitle) { Task { await submit() } }
                    .keyboardShortcut(.defaultAction).buttonStyle(.borderedProminent)
                    .disabled(working || !problems.isEmpty)
            }
            .padding()
        }
        .frame(width: 560, height: SnapshotFixture.useFixtures ? 1400 : 640)
        .onAppear {
            guard !started else { return }
            started = true
            switch mode {
            case .importFrom(let path): draft.name = SkillText.suggestedName(fromPath: path)
            case .toolServer: draft.addServer()
            case .write: docs = [SkillDocDraft(uid: takeDocUID())]
            case .edit:
                if let s = saved { draft = SkillDraft(s) }
                Task { await loadDocs() }
            }
        }
    }

    private func takeDocUID() -> Int {
        defer { nextDoc += 1 }
        return nextDoc
    }

    private func loadDocs() async {
        guard let s = saved else { return }
        let found = await editor.loadDocs(model, id: s.id)
        originalDocs = found
        docs = found.map { SkillDocDraft(uid: takeDocUID(), $0) }
    }

    private var instructionsSection: some View {
        Section {
            if docs.isEmpty { Text("None yet. Add some to tell the agent how to do something.").foregroundStyle(.secondary) }
            ForEach($docs) { $doc in
                VStack(alignment: .leading, spacing: AppSpacing.sm) {
                    HStack {
                        if doc.savedName == nil {
                            TextField("Title", text: $doc.title, prompt: Text("How we deploy")).textFieldStyle(.roundedBorder)
                        } else {
                            Text(doc.title).font(AppFont.label)
                            Spacer()
                        }
                        Button { docs.removeAll { $0.uid == doc.uid } } label: { Image(systemName: "minus.circle") }
                            .buttonStyle(.borderless).help("Remove these instructions").accessibilityLabel("Remove instructions \(doc.title)")
                    }
                    TextEditor(text: $doc.markdown)
                        .font(AppFont.body).frame(minHeight: 130)
                        .overlay(RoundedRectangle(cornerRadius: 6).stroke(.quaternary))
                }
                .padding(.vertical, AppSpacing.xs)
            }
            Button("Add instructions") { docs.append(SkillDocDraft(uid: takeDocUID())) }
        } header: { Text("Instructions") } footer: {
            Text("What the agent should know or do, in plain text or markdown. A session that is given this skill can use it when it fits the errand.")
        }
    }

    private var projectsSection: some View {
        Section {
            Picker("Available in", selection: $draft.everyProject) {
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
        } header: { Text("Projects") } footer: {
            Text("An errand in another project is not given the skill.")
        }
    }

    private var riskSection: some View {
        Section {
            DisclosureGroup("What it can reach or change (\(draft.risk.count))", isExpanded: $showFacts) {
                if editor.facts.isEmpty { Text("The grading facts could not be loaded.").foregroundStyle(.secondary) }
                VStack(alignment: .leading, spacing: AppSpacing.sm) {
                    ForEach(editor.facts, id: \.id) { f in
                        Toggle(f.question, isOn: Binding(
                            get: { draft.risk.contains(f.id) },
                            set: { on in if on { draft.risk.insert(f.id) } else { draft.risk.remove(f.id) } }))
                            .font(AppFont.meta)
                    }
                }
                .padding(.top, AppSpacing.sm)
            }
        } footer: {
            Text("Tick the facts that are true when a piece uses this skill. The master takes them into account when it picks skills for a piece.")
        }
    }

    @ViewBuilder
    private var serversSection: some View {
        Section {
            if draft.servers.isEmpty { Text("None. This skill brings instructions only.").foregroundStyle(.secondary) }
            ForEach($draft.servers) { $server in
                ServerEditor(server: $server, credentials: saved?.secrets.filter(\.inKeychain).map(\.ref) ?? []) {
                    draft.servers.removeAll { $0.uid == server.uid }
                } nextUID: { draft.nextRowUID() }
            }
            Menu("Add a tool server") {
                Button("Runs a command") { draft.addServer(type: "stdio") }
                Button("Reaches a web address") { draft.addServer(type: "http") }
            }
            .menuStyle(.borderlessButton).fixedSize()
        } header: { Text("Tool servers") } footer: {
            Text("A tool server gives an errand new tools. Where a value is a secret, write keychain:NAME and set it under Credentials.")
        }
    }

    private func submit() async {
        problem = ""
        working = true
        defer { working = false }
        let failure: String
        switch mode {
        case .importFrom(let path): failure = await editor.importSkill(model, path: path, draft: draft)
        case .toolServer: failure = await editor.create(model, draft: draft)
        case .write: failure = await editor.create(model, draft: draft, docs: docs)
        case .edit:
            guard let saved else { close(); return }
            failure = await editor.save(model, draft: draft, saved: saved, docs: docs, original: originalDocs)
        }
        if failure.isEmpty { close() } else { problem = failure }
    }
}

/// One tool server: what it runs or reaches, and the values it is given.
private struct ServerEditor: View {
    @Binding var server: SkillServer
    let credentials: [String]
    let remove: () -> Void
    let nextUID: () -> Int
    @State private var argsText = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            HStack {
                TextField("Server name", text: $server.name).textFieldStyle(.roundedBorder)
                Picker("Type", selection: $server.type) {
                    Text("Runs a command").tag("stdio")
                    Text("Web address").tag("http")
                    Text("Web address (events)").tag("sse")
                }
                .labelsHidden().fixedSize()
                Button(action: remove) { Image(systemName: "minus.circle") }.buttonStyle(.borderless).help("Remove this tool server")
            }
            if server.remote {
                TextField("Address", text: $server.url, prompt: Text("https://example.com/mcp")).textFieldStyle(.roundedBorder)
                pairs("Headers", $server.headers, keyPrompt: "Header", add: "Add a header")
            } else {
                TextField("Command", text: $server.command, prompt: Text("pg-mcp")).textFieldStyle(.roundedBorder).font(AppFont.code)
                TextField("Arguments", text: $argsText, prompt: Text("--read-only --port 5432")).textFieldStyle(.roundedBorder).font(AppFont.code)
                    .onChange(of: argsText) { _, new in server.args = SkillText.splitArgs(new) }
                pairs("Environment", $server.env, keyPrompt: "Variable", add: "Add a variable")
            }
        }
        .padding(.vertical, AppSpacing.xs)
        .onAppear { argsText = SkillText.joinArgs(server.args) }
    }

    @ViewBuilder
    private func pairs(_ title: String, _ list: Binding<[SkillServer.KeyValue]>, keyPrompt: String, add: String) -> some View {
        ForEach(list) { $pair in
            HStack {
                TextField("", text: $pair.key, prompt: Text(keyPrompt)).labelsHidden().textFieldStyle(.roundedBorder).multilineTextAlignment(.leading).frame(maxWidth: 150)
                TextField("", text: $pair.value, prompt: Text("keychain:NAME or a value")).labelsHidden().textFieldStyle(.roundedBorder).multilineTextAlignment(.leading)
                if !credentials.isEmpty {
                    Menu {
                        ForEach(credentials, id: \.self) { ref in Button(ref) { pair.value = ref } }
                    } label: { Image(systemName: "key") }
                    .menuStyle(.borderlessButton).fixedSize().help("Use a credential of this skill")
                }
                Button { list.wrappedValue.removeAll { $0.uid == pair.uid } } label: { Image(systemName: "minus.circle") }
                    .buttonStyle(.borderless)
            }
        }
        Button(add) { list.wrappedValue.append(SkillServer.KeyValue(uid: nextUID(), key: "", value: "")) }
            .buttonStyle(.borderless).font(AppFont.meta)
    }
}

// MARK: Credentials

/// The credentials a skill refers to: whether each has a value, a place to enter or replace it, and a way to remove it.
/// The value typed here is sent once and cleared; the daemon never sends it back.
private struct SkillCredentials: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var editor: SkillsEditorModel
    let skillID: String
    @State private var typed: [String: String] = [:]
    @State private var newName = ""
    @State private var newValue = ""
    @State private var problem = ""

    private var skill: SkillItem? { editor.skills.first { $0.id == skillID } }

    var body: some View {
        Section {
            if let skill {
                if skill.secrets.isEmpty { Text("None yet.").foregroundStyle(.secondary) }
                ForEach(skill.secrets) { secret in row(skill, secret) }
                addRow(skill)
            }
            ErrorLine(text: problem)
        } header: { Text("Credentials") } footer: {
            Text("Credentials are kept in your Mac's Keychain. Guild never shows them again, so to change one, enter a new value.")
        }
    }

    private func row(_ skill: SkillItem, _ secret: SkillSecret) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            HStack {
                Text(secret.name).font(AppFont.code)
                TonePill(text: secret.isSet ? "Set" : "Not set", tone: secret.isSet ? .good : .wait)
                Spacer()
            }
            if secret.inKeychain {
                HStack {
                    SecureField(secret.isSet ? "New value" : "Value", text: Binding(get: { typed[secret.ref] ?? "" }, set: { typed[secret.ref] = $0 }))
                        .textFieldStyle(.roundedBorder)
                    Button(secret.isSet ? "Replace" : "Set") { send(skill, secret) }
                        .disabled((typed[secret.ref] ?? "").isEmpty || editor.busy)
                    if secret.isSet {
                        Button("Remove") { remove(skill, secret) }.disabled(editor.busy)
                    }
                }
            } else {
                Text("Read from the environment variable \(secret.name) when an errand starts. Start Guild with it set.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
        .padding(.vertical, AppSpacing.xs)
    }

    private func addRow(_ skill: SkillItem) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            Text("Add a credential").font(AppFont.label)
            HStack {
                TextField("Name", text: $newName, prompt: Text("DB_PASSWORD")).textFieldStyle(.roundedBorder).font(AppFont.code).frame(maxWidth: 190)
                SecureField("Value", text: $newValue).textFieldStyle(.roundedBorder)
                Button("Add") { add(skill) }.disabled(newName.isEmpty || editor.busy)
            }
            Text("The errand gets the value in an environment variable with this name.").font(AppFont.meta).foregroundStyle(.secondary)
        }
        .padding(.top, AppSpacing.sm)
    }

    private func send(_ skill: SkillItem, _ secret: SkillSecret) {
        let value = typed[secret.ref] ?? ""
        typed[secret.ref] = nil
        Task { problem = await editor.setSecret(model, skill: skill, name: secret.name, value: value) }
    }

    private func remove(_ skill: SkillItem, _ secret: SkillSecret) {
        guard confirmAction("Remove the value of \(secret.name)?", "Errands that use \(skill.name) will not start until it is set again.", "Remove") else { return }
        Task { problem = await editor.removeSecret(model, skill: skill, name: secret.name) }
    }

    private func add(_ skill: SkillItem) {
        let (name, value) = (newName, newValue)
        newValue = ""
        Task {
            problem = await editor.addCredential(model, skill: skill, name: name, value: value)
            if problem.isEmpty { newName = "" }
        }
    }
}
