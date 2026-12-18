import AgentKit
import AppKit
import SwiftUI

/// The empty Home: a box to start the first request from the page itself, three steps of how it goes,
/// and, when there is no project yet, the one thing to do first: add one.
struct StartHere<Below: View>: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @FocusState private var focused: Bool
    @State private var draft = RequestDraft()
    @State private var projects: [JSON] = []
    @State private var loaded = false
    @State private var busy = false
    @State private var error = ""
    @State private var budgetWarning = ""
    @State private var showBudget = false
    private let below: Below

    init(@ViewBuilder below: () -> Below) { self.below = below() }

    private var names: [String] { projects.map { $0.str("name") } }

    var body: some View {
        ScrollView {
            VStack(spacing: AppSpacing.wide) {
                VStack(spacing: AppSpacing.sm) {
                    Text("What do you want built?").font(.largeTitle.weight(.bold))
                    Text(subtitle).font(AppFont.body).foregroundStyle(.secondary).multilineTextAlignment(.center)
                }
                if loaded && projects.isEmpty { addProject } else { startBox }
                ErrorLine(text: error)
                steps
                below.padding(.top, AppSpacing.section)
            }
            .padding(AppSpacing.wide)
            .frame(maxWidth: ChatMetrics.maxWidth + 2 * AppSpacing.wide)
            .frame(maxWidth: .infinity, minHeight: 0)
            .padding(.top, 72)
        }
        .task { await load() }
        .sheet(isPresented: $showBudget) {
            BudgetConfirm(message: budgetWarning,
                          onConfirm: { showBudget = false; Task { await start(confirm: true) } },
                          onCancel: { showBudget = false; budgetWarning = "" })
                .environmentObject(model)
                .themedSheet(theme)
        }
    }

    private var subtitle: String {
        loaded && projects.isEmpty
            ? "First, add the project you want built or changed."
            : "Say it in your own words. You approve the plan before any work starts."
    }

    // MARK: The box

    private var startBox: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            TextField("Describe what you want built", text: $draft.objective, axis: .vertical)
                .textFieldStyle(.plain)
                .font(.body)
                .lineLimit(3...10)
                .focused($focused)
                .focusEffectDisabled()
                .disabled(busy)
                .accessibilityLabel("What do you want built?")
                // Return starts, as in the chat and the quick fix; Shift-Return adds a line.
                .onKeyPress(.return, phases: .down) { press in
                    if press.modifiers.contains(.shift) {
                        if let editor = NSApp.keyWindow?.firstResponder as? NSTextView {
                            editor.insertNewlineIgnoringFieldEditor(nil)
                        } else {
                            draft.objective += "\n"
                        }
                        return .handled
                    }
                    Task { await start(confirm: false) }
                    return .handled
                }
            HStack(spacing: AppSpacing.sm) {
                PickerChip(text: draft.project, symbol: "folder", help: "Choose the project") {
                    ForEach(names, id: \.self) { name in Button(name) { draft.project = name } }
                    Divider()
                    Button("Add a project…") { addFolder() }
                }
                .padding(.leading, -AppSpacing.sm)
                Spacer()
                SendButton(enabled: draft.canStart, busy: busy, help: "Start the request") {
                    Task { await start(confirm: false) }
                }
                .keyboardShortcut(.return, modifiers: .command)
            }
        }
        .padding(.leading, AppSpacing.page).padding(.trailing, AppSpacing.md)
        .padding(.top, AppSpacing.xxl).padding(.bottom, AppSpacing.md)
        .inputSurface(focused: focused)
        .onTapGesture { focused = true }
    }

    private var addProject: some View {
        Menu {
            Button("Choose a folder…") { addFolder() }
            Button("Copy from a web address…") { addFromURL() }
        } label: { Label("Add a project", systemImage: "folder.badge.plus") }
            .menuStyle(.button).buttonStyle(KeyButtonStyle(key: "", prominent: true)).fixedSize()
    }

    // MARK: The three steps

    private var steps: some View {
        HStack(alignment: .top, spacing: AppSpacing.page) {
            ForEach(Array(HomeSteps.all.enumerated()), id: \.offset) { _, step in
                VStack(spacing: AppSpacing.sm) {
                    IconTile(symbol: step.symbol, size: 36).padding(.bottom, AppSpacing.xs)
                    Text(step.title).font(AppFont.label)
                    Text(step.detail).font(AppFont.meta).foregroundStyle(.secondary).multilineTextAlignment(.center)
                        .fixedSize(horizontal: false, vertical: true)
                }
                .frame(maxWidth: .infinity, alignment: .top)
            }
        }
        .padding(.top, AppSpacing.section)
    }

    // MARK: Talking to the daemon

    private func load() async {
        await model.loadWorkPolicy()
        let d = UserDefaults.standard
        let models = (try? await model.getJSON("/v1/models").list("models")) ?? []
        if let list = try? await RepoSteps.repos(model).repos { projects = list }
        loaded = true
        draft.level = model.policySet.resolve(d.object(forKey: RequestMemory.levelKey) as? Int ?? Int(model.settings.int("work_autonomy") ?? 0))
        draft.plannerModel = d.string(forKey: RequestMemory.plannerKey) ?? PlannerChoices.defaultPlanner(models, settings: model.settings)
        if draft.plannerModel.isEmpty { draft.plannerModel = PlannerChoices.defaultPlanner(models, settings: model.settings) }
        draft.plannerEffort = d.string(forKey: RequestMemory.effortKey) ?? PlannerChoices.defaultEffort(settings: model.settings)
        draft.budgetText = d.string(forKey: RequestMemory.budgetKey) ?? ""
        if draft.project.isEmpty || !names.contains(draft.project) { draft.project = FastStartMemory.project(names: names) }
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
            focused = true
        } catch { self.error = errorText(error) }
    }

    private func start(confirm: Bool) async {
        guard draft.canStart, !busy else { return }
        busy = true
        error = ""
        defer { busy = false }
        let outcome = await model.createWork(
            repo: draft.project, objective: draft.objective.trimmingCharacters(in: .whitespacesAndNewlines),
            autonomy: draft.level, managerModel: draft.plannerModel, managerEffort: draft.plannerEffort,
            costCapUSD: draft.budgetUSD, confirmBudget: confirm)
        switch outcome {
        case .created(let id):
            FastStartMemory.remember(project: draft.project)
            draft.objective = ""
            model.openWork(id)
        case .budgetWarning(let text): budgetWarning = text; showBudget = true
        case .failed(let text): error = text
        }
    }
}
