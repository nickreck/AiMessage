import AgentKit
import AppKit
import SwiftUI

/// The project the New job forms remember between launches. The rest of the form is `JobFormMemory`.
enum RequestMemory {
    static let projectKey = "newRequest.project"
}

/// A vertical scroll view as tall as its content, up to `maxHeight`. Short content leaves no empty space; taller
/// content scrolls instead of running past the window.
struct FitScrollView<Content: View>: View {
    let maxHeight: CGFloat
    @ViewBuilder let content: () -> Content
    @State private var contentHeight: CGFloat = 0

    var body: some View {
        ScrollView(.vertical) {
            content()
                .frame(maxWidth: .infinity, alignment: .leading)
                .background(GeometryReader { geo in
                    Color.clear.preference(key: FitContentHeightKey.self, value: geo.size.height)
                })
        }
        .onPreferenceChange(FitContentHeightKey.self) { contentHeight = $0 }
        // Before the first measure the height is left to the layout, so the form never starts at zero.
        .frame(height: contentHeight > 0 ? min(contentHeight, maxHeight) : nil)
    }
}

private struct FitContentHeightKey: PreferenceKey {
    static let defaultValue: CGFloat = 0
    static func reduce(value: inout CGFloat, nextValue: () -> CGFloat) { value = nextValue() }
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
        d.projects = [prefill?.repo ?? ""].filter { !$0.isEmpty }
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
            // Only the form scrolls: the title stays put, and every row stays reachable when the dials are open.
            FitScrollView(maxHeight: Self.maxFormHeight) {
                VStack(alignment: .leading, spacing: AppSpacing.xxl) {
                    RequestComposer(objective: $draft.objective, projects: $draft.projects, attachments: $attachments,
                                    names: projects.map { $0.str("name") }, titles: model.projectTitles, busy: busy, canStart: draft.canStart,
                                    minLines: 5, maxLines: 14, autofocus: true,
                                    onStart: { Task { await start(confirm: false) } },
                                    onAddFolder: addFolder, onAddURL: addFromURL)
                    JobOptionsCard(draft: $draft, planner: PlannerRowConfig(models: models, picked: $pickedPlanner))
                    if !draft.budgetText.trimmingCharacters(in: .whitespaces).isEmpty && draft.budgetUSD == nil {
                        ErrorLine(text: "The budget should be a number of dollars, like 20.")
                    }
                    ErrorLine(text: error)
                }
            }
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

    /// The tallest the form may grow before it scrolls: the screen's visible height less the title row and the sheet's own padding.
    static var maxFormHeight: CGFloat { max(240, (NSScreen.main?.visibleFrame.height ?? 800) - 200) }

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
        JobFormMemory.restore(into: &draft, from: d, policySet: model.policySet, settings: model.settings)
        d.removeObject(forKey: "newRequest.planner")  // an old saved planner no longer sticks
        applyDefaultPlanner()
        if draft.projects.isEmpty {
            draft.projects = [FastStartMemory.project(names: projects.map { $0.str("name") })].filter { !$0.isEmpty }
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
            draft.projects = ProjectPicks.toggled(draft.projects, added.name, several: true)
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
            attachments: attachments, costCapUSD: draft.budgetUSD, confirmBudget: confirm,
            dials: draft.dials, extraRepos: draft.extraProjects)
        switch outcome {
        case .created(let id):
            await onCreated?(id)
            remember.set(draft.project, forKey: RequestMemory.projectKey)
            remember.set(draft.project, forKey: QuickStartMemory.repoKey)
            JobFormMemory.remember(draft, policySet: model.policySet, to: remember)
            dismiss()
        case .budgetWarning(let text): budgetWarning = text; showBudget = true
        case .failed(let text): error = text
        }
    }
}
