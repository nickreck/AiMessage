import AgentKit
import AppKit
import SwiftUI

/// What the New request composer remembers between launches.
enum RequestMemory {
    static let projectKey = "newRequest.project"
    static let fastLaneKey = "newRequest.fastLane"
    static let levelKey = "newRequest.level"
    static let effortKey = "newRequest.effort"
    static let budgetKey = "newRequest.budget"
}

/// New request: the shared request box, with how involved, planner and budget as rows under it.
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
    @State private var pickedPlanner = false
    @State private var projects: [JSON] = []
    @State private var models: [JSON] = []
    @State private var loaded = false
    @State private var error = ""
    @State private var busy = false
    @State private var budgetWarning = ""
    @State private var showBudget = false

    private var planners: [JSON] { PlannerChoices.models(models) }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xxl) {
            HStack {
                Text("New request").font(.title3.weight(.semibold))
                Spacer()
                Button { dismiss() } label: { Image(systemName: "xmark").font(.system(size: 11, weight: .bold)) }
                    .buttonStyle(IconButtonStyle(tint: theme.muted))
                    .keyboardShortcut(.cancelAction)
                    .help("Close")
                    .accessibilityLabel("Close")
            }
            RequestComposer(objective: $draft.objective, project: $draft.project, attachments: $attachments,
                            names: projects.map { $0.str("name") }, busy: busy, canStart: draft.canStart,
                            minLines: 5, maxLines: 14, autofocus: true,
                            onStart: { Task { await start(confirm: false) } },
                            onAddFolder: addFolder, onAddURL: addFromURL)
            optionsCard
            if !draft.budgetText.trimmingCharacters(in: .whitespaces).isEmpty && draft.budgetUSD == nil {
                ErrorLine(text: "The budget should be a number of dollars, like 20.")
            }
            ErrorLine(text: error)
        }
        .padding(AppSpacing.section)
        .frame(width: 600)
        .task { await load() }
        .onChange(of: model.settings.str("model")) { _, _ in if loaded { applyDefaultPlanner() } }
        .onChange(of: model.settings.str("work_planner_model")) { _, _ in if loaded { applyDefaultPlanner() } }
        .sheet(isPresented: $showBudget) {
            BudgetConfirm(message: budgetWarning,
                          onConfirm: { showBudget = false; Task { await start(confirm: true) } },
                          onCancel: { showBudget = false; budgetWarning = "" })
                .environmentObject(model)
                .themedSheet(theme)
        }
    }

    // MARK: Options

    /// How involved, who plans and the budget, as rows of one card, in the style of System Settings.
    private var optionsCard: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                optionLabel("How involved", "Change it any time while it works.",
                            help: "You can change this at any time while it works. Questions already waiting stay open.")
                AutonomySlider(level: $draft.level, policy: model.policySet, showSummary: false, showKeyHint: false)
                    .padding(.horizontal, AppSpacing.xs)
            }
            .padding(AppSpacing.xl)
            Divider()
            HStack(alignment: .center, spacing: AppSpacing.xl) {
                VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                    optionLabel("Planner", "Reads your project and writes the plan.",
                                help: "The planner reads your project, writes the plan and splits the work. It cannot change anything until you approve.")
                    let hint = ModelNames.costHint(draft.plannerModel)
                    if !hint.isEmpty { Text(hint).font(AppFont.meta).foregroundStyle(.secondary) }
                }
                Spacer(minLength: AppSpacing.lg)
                Picker("Planner", selection: pickedPlannerBinding) {
                    if draft.plannerModel.isEmpty { Text("Default").tag("") }
                    if !draft.plannerModel.isEmpty && !planners.contains(where: { $0.str("id") == draft.plannerModel }) {
                        Text(ModelNames.friendly(draft.plannerModel)).tag(draft.plannerModel)
                    }
                    ForEach(Array(planners.enumerated()), id: \.offset) { _, m in
                        Text(ModelNames.friendly(m.str("id"))).tag(m.str("id"))
                    }
                }
                .labelsHidden().fixedSize()
                Picker("Care", selection: $draft.plannerEffort) {
                    ForEach(ModelChoice.efforts(tool: "claude"), id: \.id) { e in
                        Text(e.label).tag(e.id == ModelChoice.defaultEffort ? "" : e.id)
                    }
                }
                .labelsHidden().fixedSize()
                .help("How much care the planner takes")
            }
            .padding(AppSpacing.xl)
            Divider()
            HStack(alignment: .center, spacing: AppSpacing.xl) {
                optionLabel("Budget", "Asks before spending more.",
                            help: "The request pauses and asks you before it spends more. You get a warning at 80%. Leave empty to use the default from Settings.")
                Spacer(minLength: AppSpacing.lg)
                Text("$").foregroundStyle(.secondary)
                TextField("", text: $draft.budgetText, prompt: Text(defaultBudgetPrompt))
                    .textFieldStyle(.roundedBorder).frame(width: 110).multilineTextAlignment(.trailing)
                    .accessibilityLabel("Budget in dollars")
            }
            .padding(AppSpacing.xl)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .overviewCardBackground()
    }

    private func optionLabel(_ title: String, _ hint: String, help: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
            Text(title).font(AppFont.label)
            Text(hint).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
        }
        .help(help)
    }

    /// Choosing a planner here stops the app's default from replacing it when settings load later.
    private var pickedPlannerBinding: Binding<String> {
        Binding(get: { draft.plannerModel }, set: { draft.plannerModel = $0; pickedPlanner = true })
    }

    private func applyDefaultPlanner() {
        guard !pickedPlanner else { return }
        draft.plannerModel = PlannerChoices.defaultPlanner(models, settings: model.settings)
    }

    private var defaultBudgetPrompt: String {
        let d = model.settings.double("work_cost_cap_usd") ?? 0
        return d > 0 ? WorkCostCap.raiseText(d) : "No limit"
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
        d.removeObject(forKey: "newRequest.planner")  // an old saved planner no longer sticks
        applyDefaultPlanner()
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
            remember.set(draft.plannerEffort, forKey: RequestMemory.effortKey)
            remember.set(draft.budgetText, forKey: RequestMemory.budgetKey)
            dismiss()
        case .budgetWarning(let text): budgetWarning = text; showBudget = true
        case .failed(let text): error = text
        }
    }
}
