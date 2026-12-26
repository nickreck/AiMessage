import AgentKit
import AppKit
import SwiftUI

/// The one place to start work: the request box with a project, a mode (job, or a task) and the model for
/// that mode. In Job mode, How involved and Budget sit under the box, always visible.
struct HomeComposer: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    var minLines = 3
    /// Set while there is no project to start in, so the page can change its words.
    @Binding var needsProject: Bool

    @State private var attachments: [DraftAttachment] = []
    @State private var focusTrigger = 0
    @State private var draft = RequestDraft()
    /// Preview snapshots can start in Quick fix (GUILD_SNAPSHOT_MODE=quick); otherwise Job.
    @State private var mode = SnapshotFixture.startsQuick ? StartMode.quick : StartMode.plan
    @State private var projects: [JSON] = []
    @State private var loaded = false
    @State private var models: [JSON] = []
    @State private var pickedPlanner = false
    @State private var builderID = ""
    /// True once you choose a builder here; until then it follows the app's model as settings load.
    @State private var pickedBuilder = false
    @State private var busy = false
    @State private var error = ""
    @State private var budgetWarning = ""
    @State private var showBudget = false

    private var names: [String] { projects.map { $0.str("name") } }

    /// A quick errand in several projects needs Claude; the chip says so when the builder is another tool.
    private var extraUnavailable: String? {
        guard mode == .quick else { return nil }
        let tool = choices.first { $0.str("id") == builderID }?.str("tool") ?? ""
        return ErrandBody.extraProjectsUnavailable(tool: tool)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            if loaded && projects.isEmpty { addProject } else { box }
            if loaded && !projects.isEmpty && mode == .plan { JobOptionsCard(draft: $draft) }
            if mode == .plan, !draft.budgetText.trimmingCharacters(in: .whitespaces).isEmpty, draft.budgetUSD == nil {
                ErrorLine(text: "The budget should be a number of dollars, like 20.")
            }
            ErrorLine(text: error)
        }
        .task { await load() }
        .onChange(of: model.composeFocusPending) { _, _ in takeFocus() }
        .onChange(of: model.projectFilter) { _, _ in if loaded { presetProject() } }
        // A project added or removed in Settings shows up here at once.
        .onChange(of: model.projectNames) { _, _ in Task { await reloadProjects() } }
        .onChange(of: model.settings.str("model")) { _, _ in if loaded { followAppModel() } }
        .onChange(of: model.settings.str("work_planner_model")) { _, _ in if loaded { applyDefaultPlanner() } }
        .onChange(of: loaded && projects.isEmpty) { _, none in needsProject = none }
        .sheet(isPresented: $showBudget) {
            BudgetConfirm(message: budgetWarning,
                          onConfirm: { showBudget = false; Task { await start(confirm: true) } },
                          onCancel: { showBudget = false; budgetWarning = "" })
                .environmentObject(model)
                .themedSheet(theme)
        }
    }

    // MARK: The box

    private var box: some View {
        RequestComposer(objective: $draft.objective, projects: $draft.projects,
                        extraUnavailable: extraUnavailable, attachments: $attachments,
                        names: names, titles: model.projectTitles, busy: busy, canStart: draft.canStart, minLines: minLines,
                        placeholder: mode.placeholder, sendHelp: mode.sendHelp,
                        chips: AnyView(HStack(spacing: AppSpacing.xs) { modeChip; modelChip }), focusTrigger: focusTrigger,
                        onStart: { Task { await start(confirm: false) } },
                        onAddFolder: addFolder, onAddURL: addFromURL)
    }

    private var addProject: some View {
        Menu {
            Button("Choose a folder…") { addFolder() }
            Button("Copy from a web address…") { addFromURL() }
        } label: { Label("Add a project", systemImage: "folder.badge.plus") }
            .menuStyle(.button).buttonStyle(KeyButtonStyle(key: "", prominent: true)).fixedSize()
    }

    private var modeChip: some View {
        PickerChip(text: mode.title, symbol: mode.symbol, help: "A commission, or a quick errand") {
            ForEach(StartMode.allCases, id: \.self) { m in
                Button { mode = m } label: {
                    Label("\(m.title): \(m.detail)", systemImage: m == mode ? "checkmark" : m.symbol)
                }
            }
        }
    }

    // MARK: The model for the mode

    /// The models this mode picks from: Claude models for the planner (it is read-only, which only Claude can enforce), every model for the builder.
    private var choices: [JSON] { mode == .plan ? PlannerChoices.models(models) : ModelChoice.ordered(models) }
    private var chosenModel: String { mode == .plan ? draft.plannerModel : builderID }
    private var modelName: String { chosenModel.isEmpty ? "Default model" : ModelNames.friendly(chosenModel) }

    private func pickModel(_ id: String) {
        if mode == .plan {
            draft.plannerModel = id
            pickedPlanner = true
        } else {
            builderID = id
            pickedBuilder = true
        }
    }

    /// One control: the planner in Job mode, the builder in Task mode. Its label is the chosen model's friendly name.
    private var modelChip: some View {
        PickerChip(text: modelName, symbol: "cpu",
                   help: mode == .plan ? "Which model plans the work" : "Which model makes the change") {
            Section(mode == .plan ? "Master: reads your project and writes the plan" : "Builder: makes the change right away") {
                if !chosenModel.isEmpty && !choices.contains(where: { $0.str("id") == chosenModel }) {
                    modelButton(chosenModel)
                }
                ForEach(Array(choices.enumerated()), id: \.offset) { _, m in modelButton(m.str("id")) }
            }
            if mode == .plan {
                Divider()
                Menu("How much care") {
                    ForEach(ModelChoice.efforts(tool: "claude"), id: \.id) { e in
                        let value = e.id == ModelChoice.defaultEffort ? "" : e.id
                        Button { draft.plannerEffort = value } label: {
                            if draft.plannerEffort == value { Label(e.label, systemImage: "checkmark") } else { Text(e.label) }
                        }
                    }
                }
            }
        }
    }

    private func modelButton(_ id: String) -> some View {
        Button { pickModel(id) } label: {
            if id == chosenModel { Label(ModelNames.friendly(id), systemImage: "checkmark") } else { Text(ModelNames.friendly(id)) }
        }
    }

    // MARK: Talking to the daemon

    private func load() async {
        await model.loadWorkPolicy()
        let d = UserDefaults.standard
        let list = (try? await model.getJSON("/v1/models").list("models")) ?? []
        if let repos = try? await RepoSteps.repos(model).repos { projects = repos }
        loaded = true
        models = list
        JobFormMemory.restore(into: &draft, from: d, policySet: model.policySet, settings: model.settings)
        d.removeObject(forKey: "newRequest.planner")  // an old saved planner no longer sticks
        applyDefaultPlanner()
        followAppModel()
        presetProject()
        takeFocus()
    }

    /// The project box starts on the list's project filter when one is set; otherwise on the last project used.
    private func presetProject() {
        if !model.projectFilter.isEmpty, names.contains(model.projectFilter) {
            draft.projects = [model.projectFilter]
        } else {
            draft.projects.removeAll { !names.contains($0) }
            if draft.projects.isEmpty { draft.projects = [FastStartMemory.project(names: names)].filter { !$0.isEmpty } }
        }
    }

    private func reloadProjects() async {
        guard loaded, let repos = try? await RepoSteps.repos(model).repos else { return }
        projects = repos
        presetProject()
    }

    private func applyDefaultPlanner() {
        guard !pickedPlanner else { return }
        draft.plannerModel = PlannerChoices.defaultPlanner(models, settings: model.settings)
    }

    /// Settings can arrive after the model list: an early guess must not stick once the app's own model is known.
    private func followAppModel() {
        guard !pickedBuilder, !models.isEmpty else { return }
        builderID = PlannerChoices.appModel(models, settings: model.settings)
        applyDefaultPlanner()
    }

    /// New job and New task put the cursor here, in the mode they asked for.
    private func takeFocus() {
        guard model.composeFocusPending, loaded else { return }
        model.composeFocusPending = false
        if let asked = model.composeMode {
            mode = asked
            model.composeMode = nil
        }
        focusTrigger += 1
    }

    private func addFolder() {
        guard let path = RepoSteps.chooseFolder(model),
              let title = RepoSteps.askName(suggested: ProjectNames.suggested(from: path)) else { return }
        Task { await add(path: path, title: title) }
    }

    private func addFromURL() {
        guard let url = promptText("Copy a project from the web", "A git address. It is copied into your projects folder.", "Add", placeholder: "https://github.com/owner/repo.git") else { return }
        let trimmed = url.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty, let title = RepoSteps.askName(suggested: ProjectNames.suggested(from: trimmed)) else { return }
        Task { await add(url: trimmed, title: title) }
    }

    private func add(path: String = "", url: String = "", title: String = "") async {
        busy = true
        error = ""
        defer { busy = false }
        do {
            let added = try await RepoSteps.add(model, path: path, url: url, title: title)
            projects = added.repos
            await model.reloadProjects()
            draft.projects = ProjectPicks.toggled(draft.projects, added.name, several: extraUnavailable == nil)
            FastStartMemory.remember(project: added.name)
            focusTrigger += 1
        } catch { self.error = errorText(error) }
    }

    private func start(confirm: Bool) async {
        guard draft.canStart, !busy else { return }
        busy = true
        error = ""
        defer { busy = false }
        let text = draft.objective.trimmingCharacters(in: .whitespacesAndNewlines)
        switch mode {
        case .plan:
            let outcome = await model.createWork(
                repo: draft.project, objective: text,
                autonomy: draft.level, managerModel: draft.plannerModel, managerEffort: draft.plannerEffort,
                attachments: attachments, costCapUSD: draft.budgetUSD, confirmBudget: confirm,
                dials: draft.dials, extraRepos: draft.extraProjects)
            switch outcome {
            case .created(let id):
                JobFormMemory.remember(draft, policySet: model.policySet, to: .standard)
                finish()
                model.openWork(id)
            case .budgetWarning(let msg): budgetWarning = msg; showBudget = true
            case .failed(let msg): error = msg
            }
        case .quick:
            switch await model.startFast(repo: draft.project, text: text, model: builderID, confirmBudget: confirm, attachments: attachments,
                                           extraRepos: extraUnavailable == nil ? draft.extraProjects : []) {
            case .started: finish()
            case .conflicts(let list): error = list.joined(separator: "\n")
            case .budgetWarning(let msg): budgetWarning = msg; showBudget = true
            case .failed(let msg): error = msg
            }
        }
    }

    /// After a start: remember the project, clear the box and go back to planning first.
    private func finish() {
        FastStartMemory.remember(project: draft.project)
        draft.objective = ""
        draft.projects = Array(draft.projects.prefix(1))
        attachments = []
        mode = .plan
    }
}
