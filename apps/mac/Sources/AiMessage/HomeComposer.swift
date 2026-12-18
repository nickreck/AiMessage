import AgentKit
import AppKit
import SwiftUI

/// The one place to start work: the request box with a project, a mode (plan first, or a quick fix) and Options.
/// Home shows it as the hero when nothing is active and at the top of the page otherwise.
struct HomeComposer: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    var minLines = 3
    /// Set while there is no project to start in, so the page can change its words.
    @Binding var needsProject: Bool

    @State private var attachments: [DraftAttachment] = []
    @State private var focusTrigger = 0
    @State private var draft = RequestDraft()
    @State private var mode = StartMode.plan
    @State private var projects: [JSON] = []
    @State private var loaded = false
    @State private var models: [JSON] = []
    @State private var pickedPlanner = false
    @State private var builderID = ""
    /// True once you choose a builder here; until then it follows the app's model as settings load.
    @State private var pickedBuilder = false
    @State private var showOptions = false
    @State private var busy = false
    @State private var error = ""
    @State private var budgetWarning = ""
    @State private var showBudget = false

    private var names: [String] { projects.map { $0.str("name") } }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            if loaded && projects.isEmpty { addProject } else { box }
            if mode == .plan, !draft.budgetText.trimmingCharacters(in: .whitespaces).isEmpty, draft.budgetUSD == nil {
                ErrorLine(text: "The budget should be a number of dollars, like 20.")
            }
            ErrorLine(text: error)
        }
        .task { await load() }
        .onChange(of: model.composeFocusPending) { _, _ in takeFocus() }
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
        RequestComposer(objective: $draft.objective, project: $draft.project, attachments: $attachments,
                        names: names, busy: busy, canStart: draft.canStart, minLines: minLines,
                        placeholder: mode.placeholder, sendHelp: mode.sendHelp,
                        chips: AnyView(HStack(spacing: AppSpacing.xs) { modeChip; optionsChip }), focusTrigger: focusTrigger,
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
        PickerChip(text: mode.title, symbol: mode.symbol, help: "Plan first, or start a quick fix") {
            ForEach(StartMode.allCases, id: \.self) { m in
                Button { mode = m } label: {
                    Label("\(m.title): \(m.detail)", systemImage: m == mode ? "checkmark" : m.symbol)
                }
            }
        }
    }

    private var optionsChip: some View {
        OptionsChip(help: mode == .plan ? "How involved, planner and budget" : "Choose the builder") { showOptions.toggle() }
            .popover(isPresented: $showOptions, arrowEdge: .top) { optionsPopover }
    }

    private var optionsPopover: some View {
        Group {
            if mode == .plan {
                RequestOptionsCard(draft: $draft, models: models, pickedPlanner: $pickedPlanner)
            } else {
                builderRow
            }
        }
        .environmentObject(model)
        .frame(width: 540)
        .padding(AppSpacing.lg)
    }

    private var builderRow: some View {
        HStack(alignment: .center, spacing: AppSpacing.xl) {
            HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
                Text("Builder").font(AppFont.label)
                Text("Makes the change right away.").font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            }
            Spacer(minLength: AppSpacing.lg)
            Picker("Builder", selection: Binding(get: { builderID }, set: { builderID = $0; pickedBuilder = true })) {
                if !builderID.isEmpty && !models.contains(where: { $0.str("id") == builderID }) {
                    Text(ModelNames.friendly(builderID)).tag(builderID)
                }
                ForEach(Array(models.enumerated()), id: \.offset) { _, m in
                    Text(ModelNames.friendly(m.str("id"))).tag(m.str("id"))
                }
            }
            .labelsHidden().fixedSize()
        }
        .padding(AppSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overviewCardBackground()
    }

    // MARK: Talking to the daemon

    private func load() async {
        await model.loadWorkPolicy()
        let d = UserDefaults.standard
        let list = (try? await model.getJSON("/v1/models").list("models")) ?? []
        if let repos = try? await RepoSteps.repos(model).repos { projects = repos }
        loaded = true
        models = list
        draft.level = model.policySet.resolve(d.object(forKey: RequestMemory.levelKey) as? Int ?? Int(model.settings.int("work_autonomy") ?? 0))
        d.removeObject(forKey: "newRequest.planner")  // an old saved planner no longer sticks
        applyDefaultPlanner()
        followAppModel()
        draft.plannerEffort = d.string(forKey: RequestMemory.effortKey) ?? PlannerChoices.defaultEffort(settings: model.settings)
        draft.budgetText = d.string(forKey: RequestMemory.budgetKey) ?? ""
        if draft.project.isEmpty || !names.contains(draft.project) { draft.project = FastStartMemory.project(names: names) }
        takeFocus()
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

    /// "New request" in the sidebar puts the cursor here.
    private func takeFocus() {
        guard model.composeFocusPending, loaded else { return }
        model.composeFocusPending = false
        focusTrigger += 1
    }

    private func addFolder() {
        guard let path = RepoSteps.chooseFolder(model) else { return }
        Task { await add(path: path) }
    }

    private func addFromURL() {
        guard let url = promptText("Copy a project from the web", "A git address. It is copied into your projects folder.", "Add", placeholder: "https://github.com/owner/repo.git") else { return }
        let trimmed = url.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty else { return }
        Task { await add(url: trimmed) }
    }

    private func add(path: String = "", url: String = "") async {
        busy = true
        error = ""
        defer { busy = false }
        do {
            let added = try await RepoSteps.add(model, path: path, url: url)
            projects = added.repos
            draft.project = added.name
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
                attachments: attachments, costCapUSD: draft.budgetUSD, confirmBudget: confirm)
            switch outcome {
            case .created(let id):
                finish()
                model.openWork(id)
            case .budgetWarning(let msg): budgetWarning = msg; showBudget = true
            case .failed(let msg): error = msg
            }
        case .quick:
            switch await model.startFast(repo: draft.project, text: text, model: builderID, confirmBudget: confirm, attachments: attachments) {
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
        attachments = []
        mode = .plan
    }
}

/// A quiet chip that opens a popover: the same look as `PickerChip`, without a menu.
private struct OptionsChip: View {
    @Environment(\.appTheme) private var theme
    @State private var hovered = false
    let help: String
    let action: () -> Void

    var body: some View {
        Button(action: action) {
            HStack(spacing: AppSpacing.xs) {
                Image(systemName: "slider.horizontal.3").imageScale(.small)
                Text("Options")
            }
            .font(AppFont.note)
            .foregroundStyle(hovered ? Color.primary : Color.secondary)
            .padding(.horizontal, AppSpacing.sm).padding(.vertical, 3)
            .background(RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
                .fill(hovered ? theme.accent.opacity(0.14) : Color.clear))
            .overlay(RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
                .strokeBorder(hovered ? theme.accent.opacity(0.7) : Color.clear, lineWidth: 1))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovered = $0 }
        .appAnimation(AppMotion.hover, value: hovered)
        .help(help)
        .accessibilityLabel("Options")
    }
}
