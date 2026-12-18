import AgentKit
import AppKit
import SwiftUI

/// What the New request composer remembers between launches.
enum RequestMemory {
    static let projectKey = "newRequest.project"
    static let fastLaneKey = "newRequest.fastLane"
    static let levelKey = "newRequest.level"
    static let plannerKey = "newRequest.planner"
    static let effortKey = "newRequest.effort"
    static let budgetKey = "newRequest.budget"
}

/// New request: the one way to start work. A roomy sheet with what you want, which project, how involved
/// you want to be, who plans it, and what you will spend. The Fast lane switch skips planning for a small fix.
struct NewRequestSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.appTheme) private var theme

    /// Set by "Plan as work" on a to-do: the sheet starts with its text and project, and tells the
    /// caller the new request's id so it can link the to-do.
    var onCreated: ((String) async -> Void)?

    init(prefill: TodoStyle.WorkPrefill? = nil, onCreated: ((String) async -> Void)? = nil) {
        self.onCreated = onCreated
        var d = RequestDraft()
        d.objective = prefill?.objective ?? ""
        d.title = prefill?.title ?? ""
        d.project = prefill?.repo ?? ""
        _draft = State(initialValue: d)
    }

    @State private var draft = RequestDraft()
    @State private var attachments: [DraftAttachment] = []
    @State private var dropTargeted = false
    @State private var extracting = false
    @State private var pasteMonitor = PasteMonitor()
    @State private var projects: [JSON] = []
    @State private var models: [JSON] = []
    @State private var loaded = false
    @State private var error = ""
    @State private var busy = false
    @State private var budgetWarning = ""
    @State private var showBudget = false

    private var planners: [JSON] { PlannerChoices.models(models) }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                Text("New request").font(AppFont.title)
                Spacer()
                Text("esc cancels").font(AppFont.meta).foregroundStyle(.tertiary)
            }
            .padding([.horizontal, .top], AppSpacing.section).padding(.bottom, AppSpacing.lg)
            Divider()
            ScrollView {
                VStack(alignment: .leading, spacing: AppSpacing.wide) {
                    objectiveSection
                    projectSection
                    fastLaneSection
                    if !draft.fastLane {
                        involvementSection
                        plannerSection
                        budgetSection
                    }
                    ErrorLine(text: error)
                }
                .padding(AppSpacing.section)
            }
            Divider()
            footer.padding(.horizontal, AppSpacing.section).padding(.vertical, AppSpacing.xl)
        }
        .frame(width: 700, height: 720)
        .task { await load() }
        .onAppear { pasteMonitor.start { add($0) } }
        .onDisappear { pasteMonitor.stop() }
        .sheet(isPresented: $showBudget) {
            BudgetConfirm(message: budgetWarning,
                          onConfirm: { showBudget = false; Task { await start(confirm: true) } },
                          onCancel: { showBudget = false; budgetWarning = "" })
                .environmentObject(model)
                .themedSheet(theme)
        }
    }

    // MARK: Sections

    private func heading(_ title: String, _ hint: String = "") -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            Text(title).font(AppFont.section)
            if !hint.isEmpty {
                Text(hint).font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            }
        }
    }

    private var objectiveSection: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            heading("What do you want?", "Say what you want and why, and what done looks like. Screenshots, logs and recordings help.")
            if !attachments.isEmpty {
                AttachmentStrip(items: attachments) { a in attachments.removeAll { $0.id == a.id } }
            }
            NoteEditor(text: $draft.objective, minHeight: 190, autofocus: true)
                .overlay {
                    if dropTargeted {
                        RoundedRectangle(cornerRadius: AppRadius.control)
                            .strokeBorder(theme.accent, style: StrokeStyle(lineWidth: 2, dash: [6]))
                    }
                }
                .onDrop(of: [.fileURL, .image], isTargeted: $dropTargeted) { providers in
                    DraftAttachment.load(providers) { add($0) }
                    return true
                }
            HStack(spacing: AppSpacing.md) {
                Button { add(DraftAttachment.choose()) } label: { Image(systemName: "paperclip") }
                    .buttonStyle(IconButtonStyle(tint: .secondary))
                    .help("Attach screenshots, logs or a screen recording")
                    .accessibilityLabel("Attach files")
                Text("Paste or drop screenshots, logs and recordings").font(AppFont.meta).foregroundStyle(.secondary)
                if extracting { ProgressView().controlSize(.small) }
            }
        }
    }

    private var projectSection: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            heading("Which project is it for?")
            HStack(spacing: AppSpacing.lg) {
                if loaded && projects.isEmpty {
                    Text("No projects yet. Add one to start.").font(AppFont.body).foregroundStyle(.secondary)
                } else {
                    Picker("Project", selection: $draft.project) {
                        if draft.project.isEmpty { Text("Choose a project").tag("") }
                        if !draft.project.isEmpty && !projects.contains(where: { $0.str("name") == draft.project }) {
                            Text(draft.project).tag(draft.project)
                        }
                        ForEach(Array(projects.enumerated()), id: \.offset) { _, p in Text(p.str("name")).tag(p.str("name")) }
                    }
                    .labelsHidden()
                    .frame(maxWidth: 280)
                }
                Menu("Add a project") {
                    Button("Choose a folder…") { addFolder() }
                    Button("Copy from a web address…") { addFromURL() }
                }
                .menuStyle(.button).fixedSize()
                if busy && !loaded { ProgressView().controlSize(.small) }
            }
        }
    }

    private var fastLaneSection: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            Toggle(isOn: $draft.fastLane) {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Fast lane").font(AppFont.label)
                    Text("No planning. One quick builder starts right away. Best for small fixes.")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
            .toggleStyle(.switch)
        }
        .padding(AppSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overviewCardBackground()
    }

    private var involvementSection: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            heading("How involved do you want to be?", "You can change this at any time while it works. Questions already waiting stay open.")
            AutonomySlider(level: $draft.level, policy: model.policySet)
                .padding(.horizontal, AppSpacing.xs)
        }
    }

    private var plannerSection: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            heading("Who plans it?", "The planner reads your project, writes the plan and splits the work. It cannot change anything until you approve.")
            HStack(spacing: AppSpacing.xl) {
                Picker("Planner", selection: $draft.plannerModel) {
                    if draft.plannerModel.isEmpty { Text("Default").tag("") }
                    if !draft.plannerModel.isEmpty && !planners.contains(where: { $0.str("id") == draft.plannerModel }) {
                        Text(ModelNames.friendly(draft.plannerModel)).tag(draft.plannerModel)
                    }
                    ForEach(Array(planners.enumerated()), id: \.offset) { _, m in
                        Text(ModelNames.friendly(m.str("id"))).tag(m.str("id"))
                    }
                }
                .frame(maxWidth: 280)
                Picker("Care", selection: $draft.plannerEffort) {
                    ForEach(ModelChoice.efforts(tool: "claude"), id: \.id) { e in
                        Text(e.label).tag(e.id == ModelChoice.defaultEffort ? "" : e.id)
                    }
                }
                .frame(maxWidth: 200)
            }
            let hint = ModelNames.costHint(draft.plannerModel)
            if !hint.isEmpty { Text(hint).font(AppFont.meta).foregroundStyle(.secondary) }
        }
    }

    private var budgetSection: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            heading("Budget", "The request pauses and asks you before it spends more. You get a warning at 80%. Leave empty to use the default from Settings.")
            HStack {
                Text("$")
                TextField("", text: $draft.budgetText, prompt: Text(defaultBudgetPrompt))
                    .textFieldStyle(.roundedBorder).frame(width: 110).multilineTextAlignment(.trailing)
                    .accessibilityLabel("Budget in dollars")
            }
        }
    }

    private var defaultBudgetPrompt: String {
        let d = model.settings.double("work_cost_cap_usd") ?? 0
        return d > 0 ? WorkCostCap.raiseText(d) : "No limit"
    }

    private var footer: some View {
        HStack {
            Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
            Spacer()
            if busy { ProgressView().controlSize(.small) }
            if let first = draft.issues.first, !draft.objective.isEmpty || !draft.project.isEmpty {
                Text(first).font(AppFont.meta).foregroundStyle(.secondary)
            }
            Button(draft.fastLane ? "Start in the fast lane" : "Start") { Task { await start(confirm: false) } }
                .buttonStyle(KeyButtonStyle(key: "⌘⏎", prominent: true))
                .keyboardShortcut(.return, modifiers: .command)
                .disabled(!draft.canStart || busy || extracting)
        }
    }

    // MARK: Talking to the daemon

    private func load() async {
        await model.loadWorkPolicy()
        let d = UserDefaults.standard
        if let list = try? await model.getJSON("/v1/models").list("models") { models = list }
        await reloadProjects()
        loaded = true
        // Settings first, then what was chosen last time. A to-do's project wins.
        draft.level = model.policySet.resolve(d.object(forKey: RequestMemory.levelKey) as? Int ?? Int(model.settings.int("work_autonomy") ?? 0))
        draft.plannerModel = d.string(forKey: RequestMemory.plannerKey) ?? PlannerChoices.defaultPlanner(models, settings: model.settings)
        if draft.plannerModel.isEmpty { draft.plannerModel = PlannerChoices.defaultPlanner(models, settings: model.settings) }
        draft.plannerEffort = d.string(forKey: RequestMemory.effortKey) ?? PlannerChoices.defaultEffort(settings: model.settings)
        draft.budgetText = d.string(forKey: RequestMemory.budgetKey) ?? ""
        draft.fastLane = d.bool(forKey: RequestMemory.fastLaneKey)
        if draft.project.isEmpty {
            let last = d.string(forKey: RequestMemory.projectKey) ?? d.string(forKey: QuickStartMemory.repoKey) ?? ""
            let names = projects.map { $0.str("name") }
            draft.project = names.contains(last) ? last : (names.first ?? "")
        }
    }

    private func reloadProjects() async {
        do {
            projects = try await RepoSteps.repos(model).repos
        } catch { self.error = "Could not load projects: \(errorText(error))" }
    }

    private func addFolder() {
        guard let path = RepoSteps.chooseFolder(model) else { return }
        Task { await addProject(path: path) }
    }

    private func addFromURL() {
        guard let url = promptText("Copy a project from the web", "A git address. It is copied into your projects folder.", "Add", placeholder: "https://github.com/owner/repo.git") else { return }
        let trimmed = url.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else { return }
        Task { await addProject(url: trimmed) }
    }

    private func addProject(path: String = "", url: String = "") async {
        busy = true
        error = ""
        defer { busy = false }
        do {
            let added = try await RepoSteps.add(model, path: path, url: url)
            projects = added.repos
            draft.project = added.name
        } catch { self.error = errorText(error) }
    }

    /// Adds files. A screen recording also brings still frames of itself.
    private func add(_ more: [DraftAttachment]) {
        guard !more.isEmpty else { return }
        extracting = true
        Task {
            attachments.append(contentsOf: await VideoStills.expanded(more))
            extracting = false
        }
    }

    private func start(confirm: Bool) async {
        guard draft.canStart, !busy else { return }
        busy = true
        error = ""
        defer { busy = false }
        let remember = UserDefaults.standard
        if draft.fastLane {
            let builder = PlannerChoices.fastLaneModel(models)
            let tool = builder.isEmpty ? "claude" : (models.first { $0.str("id") == builder }?.str("tool") ?? "claude")
            let outcome = await model.create(
                repo: draft.project, model: builder, tool: tool, name: draft.effectiveTitle,
                prompt: draft.objective, background: true, compare: false, confirmBudget: confirm, role: "quick", attachments: attachments)
            switch outcome {
            case .started:
                remember.set(true, forKey: RequestMemory.fastLaneKey)
                remember.set(draft.project, forKey: RequestMemory.projectKey)
                remember.set(draft.project, forKey: QuickStartMemory.repoKey)
                model.openPage(.home)
                model.toast = "Started in the fast lane. It shows under In progress."
                dismiss()
            case .conflicts(let list): error = list.joined(separator: "\n")
            case .budgetWarning(let text): budgetWarning = text; showBudget = true
            case .failed(let text): error = text
            }
            return
        }
        let outcome = await model.createWork(
            repo: draft.project, objective: draft.objective.trimmingCharacters(in: .whitespacesAndNewlines),
            title: draft.title.trimmingCharacters(in: .whitespaces),
            autonomy: draft.level, managerModel: draft.plannerModel, managerEffort: draft.plannerEffort,
            attachments: attachments, costCapUSD: draft.budgetUSD, confirmBudget: confirm)
        switch outcome {
        case .created(let id):
            await onCreated?(id)
            remember.set(false, forKey: RequestMemory.fastLaneKey)
            remember.set(draft.project, forKey: RequestMemory.projectKey)
            remember.set(draft.project, forKey: QuickStartMemory.repoKey)
            remember.set(draft.level, forKey: RequestMemory.levelKey)
            remember.set(draft.plannerModel, forKey: RequestMemory.plannerKey)
            remember.set(draft.plannerEffort, forKey: RequestMemory.effortKey)
            remember.set(draft.budgetText, forKey: RequestMemory.budgetKey)
            dismiss()
        case .budgetWarning(let text): budgetWarning = text; showBudget = true
        case .failed(let text): error = text
        }
    }
}
