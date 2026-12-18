import AgentKit
import SwiftUI

extension AppModel {
    /// Starts a fast-lane request: no planning, one cheap builder, in the background. On success it
    /// remembers the project and tells the owner where it shows. Conflicts, budget warnings and
    /// failures come back for the caller to show.
    func startFast(repo: String, text: String, confirmBudget: Bool = false, attachments: [DraftAttachment] = []) async -> CreateOutcome {
        let models = (try? await getJSON("/v1/models").list("models")) ?? []
        let builder = PlannerChoices.fastLaneModel(models)
        let tool = builder.isEmpty ? "claude" : (models.first { $0.str("id") == builder }?.str("tool") ?? "claude")
        let outcome = await create(
            repo: repo, model: builder, tool: tool, name: FastStart.title(text),
            prompt: text, background: true, compare: false, confirmBudget: confirmBudget, role: "quick", attachments: attachments)
        if case .started = outcome {
            FastStartMemory.remember(project: repo)
            openPage(.home)
            toast = "Started in the fast lane. It shows under In progress."
        }
        return outcome
    }
}

enum FastStartMemory {
    static func remember(project: String, defaults: UserDefaults = .standard) {
        defaults.set(project, forKey: RequestMemory.projectKey)
        defaults.set(project, forKey: QuickStartMemory.repoKey)
    }

    static func project(names: [String], defaults: UserDefaults = .standard) -> String {
        FastStart.project(remembered: defaults.string(forKey: RequestMemory.projectKey),
                          fallback: defaults.string(forKey: QuickStartMemory.repoKey), names: names)
    }
}

/// A single-line fast start under the New request button: type a small fix, press Return.
struct FastStartField: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @FocusState private var focused: Bool
    @State private var text = ""
    @State private var project = ""
    @State private var projects: [String] = []
    @State private var busy = false
    @State private var error = ""
    @State private var budgetWarning = ""
    @State private var showBudget = false

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            HStack(spacing: AppSpacing.sm) {
                TextField("Quick fix, then Return", text: $text)
                    .textFieldStyle(.roundedBorder)
                    .font(AppFont.meta)
                    .focused($focused)
                    .disabled(busy)
                    .onSubmit { Task { await go(confirm: false) } }
                    .accessibilityLabel("Fast start")
                    .help("Starts a small fix right away with one quick builder and no planning.")
                if busy { ProgressView().controlSize(.small) }
            }
            if projects.count > 1 {
                Menu {
                    ForEach(projects, id: \.self) { name in
                        Button(name) { project = name; FastStartMemory.remember(project: name) }
                    }
                } label: {
                    Label(project, systemImage: "folder").font(AppFont.note).foregroundStyle(.secondary)
                }
                .menuStyle(.borderlessButton).menuIndicator(.hidden).fixedSize()
                .help("The project the quick fix is made in")
            }
            if !error.isEmpty {
                Text(error).font(AppFont.note).foregroundStyle(theme.bad)
                    .lineLimit(3).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            }
        }
        .padding(.horizontal, AppSpacing.md)
        .padding(.bottom, AppSpacing.lg)
        .task { await loadProjects() }
        .onChange(of: focused) { _, on in
            model.fastActive = on
            if on { Task { await loadProjects() } }
        }
        .onDisappear { if focused { model.fastActive = false } }
        .sheet(isPresented: $showBudget) {
            BudgetConfirm(message: budgetWarning,
                          onConfirm: { showBudget = false; Task { await go(confirm: true) } },
                          onCancel: { showBudget = false; budgetWarning = "" })
                .environmentObject(model)
                .themedSheet(theme)
        }
    }

    private func loadProjects() async {
        guard let list = try? await RepoSteps.repos(model).repos else { return }
        projects = list.map { $0.str("name") }
        if project.isEmpty || !projects.contains(project) { project = FastStartMemory.project(names: projects) }
    }

    private func go(confirm: Bool) async {
        let request = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !request.isEmpty, !busy else { return }
        guard !project.isEmpty else { error = "Add a project first."; return }
        busy = true
        error = ""
        defer { busy = false }
        switch await model.startFast(repo: project, text: request, confirmBudget: confirm) {
        case .started: text = ""
        case .conflicts(let list): error = list.joined(separator: "\n")
        case .budgetWarning(let msg): budgetWarning = msg; showBudget = true
        case .failed(let msg): error = msg
        }
    }
}
