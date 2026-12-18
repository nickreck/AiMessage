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
                VStack(spacing: AppSpacing.md) {
                    Text("What do you want built?").font(.largeTitle.bold())
                    Text(subtitle).font(AppFont.body).foregroundStyle(.secondary).multilineTextAlignment(.center)
                }
                if loaded && projects.isEmpty { addProject } else { startBox }
                ErrorLine(text: error)
                steps
                below.padding(.top, AppSpacing.section)
            }
            .padding(AppSpacing.wide)
            .frame(maxWidth: 560)
            .frame(maxWidth: .infinity, minHeight: 0)
            .padding(.top, 48)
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
            ? "Start by adding the project you want built or changed."
            : "Describe it in your own words. You approve the plan before any work starts."
    }

    // MARK: The box

    private var startBox: some View {
        let shape = RoundedRectangle(cornerRadius: 16, style: .continuous)
        return VStack(alignment: .leading, spacing: 0) {
            ZStack(alignment: .topLeading) {
                if draft.objective.isEmpty {
                    Text("For example: add a dark mode toggle to the settings page")
                        .font(AppFont.body).foregroundStyle(.tertiary)
                        .padding(.horizontal, 5).allowsHitTesting(false)
                }
                TextEditor(text: $draft.objective)
                    .font(AppFont.body)
                    .scrollContentBackground(.hidden)
                    .focused($focused)
                    .disabled(busy)
                    .frame(minHeight: 64, maxHeight: 200)
                    .accessibilityLabel("What do you want built?")
            }
            .padding(.horizontal, 14).padding(.top, 14)
            // The project on the left, the way to go on the right: one line, both inset like the text above.
            HStack(spacing: AppSpacing.sm) {
                PickerChip(text: draft.project, symbol: "folder", help: "Choose the project") {
                    ForEach(names, id: \.self) { name in Button(name) { draft.project = name } }
                    Divider()
                    Button("Add a project…") { addFolder() }
                }
                Spacer()
                startButton
            }
            .padding(.leading, 9).padding(.trailing, 10).padding(.vertical, 10)
        }
        .background(shape.fill(Color.primary.opacity(0.05)))
        .overlay(shape.strokeBorder(focused ? theme.accent.opacity(0.55) : Color.primary.opacity(0.12), lineWidth: 1))
        // A soft glow in place of a hard ring while you type.
        .shadow(color: focused ? theme.accent.opacity(0.22) : .clear, radius: 8)
        .appAnimation(AppMotion.hover, value: focused)
    }

    /// A round arrow, as in Messages: quiet until there is something to send, then the accent colour.
    private var startButton: some View {
        let ready = draft.canStart && !busy
        return Button { Task { await start(confirm: false) } } label: {
            ZStack {
                Circle().fill(ready ? theme.accent : Color.primary.opacity(0.14))
                if busy {
                    ProgressView().controlSize(.small)
                } else {
                    Image(systemName: "arrow.up").font(.system(size: 13, weight: .bold))
                        .foregroundStyle(ready ? theme.onAccent : Color.secondary)
                }
            }
            .frame(width: 28, height: 28)
            .contentShape(Circle())
        }
        .buttonStyle(.plain)
        .keyboardShortcut(.return, modifiers: .command)
        .disabled(!ready)
        .help("Start the request")
        .accessibilityLabel("Start")
        .appAnimation(AppMotion.hover, value: ready)
    }

    private var addProject: some View {
        VStack(spacing: AppSpacing.xl) {
            Image(systemName: "folder.badge.plus").font(.system(size: 34)).foregroundStyle(.secondary)
            Menu {
                Button("Choose a folder…") { addFolder() }
                Button("Copy from a web address…") { addFromURL() }
            } label: { Text("Add a project") }
                .menuStyle(.button).buttonStyle(KeyButtonStyle(key: "", prominent: true)).fixedSize()
        }
        .padding(AppSpacing.wide)
        .frame(maxWidth: .infinity)
        .background(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous).fill(Color.primary.opacity(0.05)))
    }

    // MARK: The three steps

    private var steps: some View {
        HStack(alignment: .top, spacing: AppSpacing.page) {
            ForEach(Array(HomeSteps.all.enumerated()), id: \.offset) { _, step in
                VStack(spacing: AppSpacing.sm) {
                    Image(systemName: step.symbol).font(.system(size: 20)).foregroundStyle(theme.accent).frame(height: 26)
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
