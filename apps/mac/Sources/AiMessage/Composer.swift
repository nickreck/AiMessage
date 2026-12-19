import AgentKit
import AppKit
import SwiftUI

/// What the New request composer remembers between launches.
enum RequestMemory {
    static let projectKey = "newRequest.project"
    static let fastLaneKey = "newRequest.fastLane"
    static let levelKey = "newRequest.level"
    /// How many slider positions `levelKey` was saved under; a level saved before this key (five positions) is converted once.
    static let levelScaleKey = "newRequest.levelScale"
    /// The level chosen last time on the current nine position scale, or nil when none was saved.
    static func savedLevel(_ d: UserDefaults = .standard) -> Int? {
        guard let stored = d.object(forKey: levelKey) as? Int else { return nil }
        let scale = d.object(forKey: levelScaleKey) as? Int
        return WorkPolicySet.migrated(stored, scale: scale)
    }
    static func saveLevel(_ level: Int, _ d: UserDefaults = .standard) {
        d.set(level, forKey: levelKey)
        d.set(WorkPolicySet.maxLevel, forKey: levelScaleKey)
    }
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

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xxl) {
            HStack {
                Text("New commission").font(AppFont.style(.title3).weight(.semibold))
                Spacer()
                Button { dismiss() } label: { Image(systemName: "xmark").font(AppFont.system(size: 11, weight: .bold)) }
                    .buttonStyle(IconButtonStyle(tint: theme.muted))
                    .keyboardShortcut(.cancelAction)
                    .help("Close")
                    .accessibilityLabel("Close")
            }
            RequestComposer(objective: $draft.objective, project: $draft.project, attachments: $attachments,
                            names: projects.map { $0.str("name") }, titles: model.projectTitles, busy: busy, canStart: draft.canStart,
                            minLines: 5, maxLines: 14, autofocus: true,
                            onStart: { Task { await start(confirm: false) } },
                            onAddFolder: addFolder, onAddURL: addFromURL)
            RequestOptionsCard(draft: $draft, models: models, pickedPlanner: $pickedPlanner)
            if !draft.budgetText.trimmingCharacters(in: .whitespaces).isEmpty && draft.budgetUSD == nil {
                ErrorLine(text: "The budget should be a number of dollars, like 20.")
            }
            ErrorLine(text: error)
        }
        .padding(AppSpacing.section)
        .zoomedFrame(width: 600)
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

    private func applyDefaultPlanner() {
        guard !pickedPlanner else { return }
        draft.plannerModel = PlannerChoices.defaultPlanner(models, settings: model.settings)
    }

    // MARK: Talking to the daemon

    private func load() async {
        await model.loadWorkPolicy()
        let d = UserDefaults.standard
        if let list = try? await model.getJSON("/v1/models").list("models") { models = list }
        await reloadProjects()
        loaded = true
        // Settings first, then what was chosen last time. A to-do's project wins.
        draft.level = model.policySet.resolve(RequestMemory.savedLevel(d) ?? Int(model.settings.int("work_autonomy") ?? 0))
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
        guard let path = RepoSteps.chooseFolder(model),
              let title = RepoSteps.askName(suggested: ProjectNames.suggested(from: path)) else { return }
        Task { await addProject(path: path, title: title) }
    }

    private func addFromURL() {
        guard let url = promptText("Copy a project from the web", "A git address. It is copied into your projects folder.", "Add", placeholder: "https://github.com/owner/repo.git") else { return }
        let trimmed = url.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty, let title = RepoSteps.askName(suggested: ProjectNames.suggested(from: trimmed)) else { return }
        Task { await addProject(url: trimmed, title: title) }
    }

    private func addProject(path: String = "", url: String = "", title: String = "") async {
        busy = true
        error = ""
        defer { busy = false }
        do {
            let added = try await RepoSteps.add(model, path: path, url: url, title: title)
            projects = added.repos
            await model.reloadProjects()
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
            shape: draft.shape, autonomy: draft.level, managerModel: draft.plannerModel, managerEffort: draft.plannerEffort,
            attachments: attachments, costCapUSD: draft.budgetUSD, confirmBudget: confirm,
            reviewRounds: draft.reviewRounds, consultLimit: draft.consultLimit, dials: draft.dials)
        switch outcome {
        case .created(let id):
            await onCreated?(id)
            remember.set(draft.project, forKey: RequestMemory.projectKey)
            remember.set(draft.project, forKey: QuickStartMemory.repoKey)
            RequestMemory.saveLevel(draft.level, remember)
            remember.set(draft.plannerEffort, forKey: RequestMemory.effortKey)
            remember.set(draft.budgetText, forKey: RequestMemory.budgetKey)
            dismiss()
        case .budgetWarning(let text): budgetWarning = text; showBudget = true
        case .failed(let text): error = text
        }
    }
}
