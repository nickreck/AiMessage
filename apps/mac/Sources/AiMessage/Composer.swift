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

/// New request: what you want and which project, with the less-used choices (how involved, planner,
/// budget) folded under Options. Small fixes start from the sidebar's fast start instead.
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
    @State private var optionsOpen = Snapshot.expandOptions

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
                VStack(alignment: .leading, spacing: AppSpacing.xxl) {
                    objectiveSection
                    projectRow
                    optionsSection
                    ErrorLine(text: error)
                }
                .padding(AppSpacing.section)
            }
            Divider()
            footer.padding(.horizontal, AppSpacing.section).padding(.vertical, AppSpacing.xl)
        }
        .frame(width: 640, height: 540)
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

    private var objectiveSection: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("What do you want?").font(AppFont.section)
                .help("Say what you want and why, and what done looks like. Screenshots, logs and recordings help.")
            if !attachments.isEmpty {
                AttachmentStrip(items: attachments) { a in attachments.removeAll { $0.id == a.id } }
            }
            NoteEditor(text: $draft.objective, minHeight: 170, autofocus: true)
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
                Text("Paste or drop files").font(AppFont.note).foregroundStyle(.tertiary)
                if extracting { ProgressView().controlSize(.small) }
            }
        }
    }

    private var projectRow: some View {
        HStack(spacing: AppSpacing.lg) {
            Text("Project").font(AppFont.label)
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
                .frame(maxWidth: 260)
            }
            Menu("Add a project") {
                Button("Choose a folder…") { addFolder() }
                Button("Copy from a web address…") { addFromURL() }
            }
            .menuStyle(.button).fixedSize()
            if busy && !loaded { ProgressView().controlSize(.small) }
            Spacer(minLength: 0)
        }
    }

    /// How involved, who plans and the budget: the choices most requests leave alone, folded into one line when closed.
    private var optionsSection: some View {
        DisclosureGroup(isExpanded: $optionsOpen) {
            VStack(alignment: .leading, spacing: AppSpacing.xxl) {
                involvementOption
                plannerOption
                budgetOption
            }
            .padding(.top, AppSpacing.lg)
        } label: {
            HStack(spacing: AppSpacing.lg) {
                Text("Options").font(AppFont.label)
                if !optionsOpen {
                    Text(optionsSummary).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                }
            }
            .contentShape(Rectangle())
            .onTapGesture { optionsOpen.toggle() }
        }
    }

    private var optionsSummary: String {
        let planner = draft.plannerModel.isEmpty ? "default" : ModelNames.friendly(draft.plannerModel)
        let budget = draft.budgetText.trimmingCharacters(in: .whitespaces)
        return "\(model.policySet.name(draft.level)) · Planner: \(planner) · Budget \(budget.isEmpty ? "default" : "$" + budget)"
    }

    private func optionLabel(_ title: String, _ hint: String, help: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
            Text(title).font(AppFont.label)
            Text(hint).font(AppFont.meta).foregroundStyle(.secondary)
        }
        .help(help)
    }

    private var involvementOption: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            optionLabel("How involved", "Change it any time while it works.",
                        help: "You can change this at any time while it works. Questions already waiting stay open.")
            AutonomySlider(level: $draft.level, policy: model.policySet)
                .padding(.horizontal, AppSpacing.xs)
        }
    }

    private var plannerOption: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            optionLabel("Planner", "Reads your project and writes the plan.",
                        help: "The planner reads your project, writes the plan and splits the work. It cannot change anything until you approve.")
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
                .labelsHidden()
                .frame(maxWidth: 240)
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

    private var budgetOption: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            optionLabel("Budget", "Asks before spending more.",
                        help: "The request pauses and asks you before it spends more. You get a warning at 80%. Leave empty to use the default from Settings.")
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
            Button("Start") { Task { await start(confirm: false) } }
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
        if draft.project.isEmpty {
            draft.project = FastStartMemory.project(names: projects.map { $0.str("name") })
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
        let outcome = await model.createWork(
            repo: draft.project, objective: draft.objective.trimmingCharacters(in: .whitespacesAndNewlines),
            title: draft.title.trimmingCharacters(in: .whitespaces),
            autonomy: draft.level, managerModel: draft.plannerModel, managerEffort: draft.plannerEffort,
            attachments: attachments, costCapUSD: draft.budgetUSD, confirmBudget: confirm)
        switch outcome {
        case .created(let id):
            await onCreated?(id)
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
