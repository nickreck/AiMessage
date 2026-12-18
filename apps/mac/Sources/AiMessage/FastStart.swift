import AgentKit
import SwiftUI

extension AppModel {
    /// Starts a fast-lane request: no planning, one cheap builder, in the background. On success it
    /// remembers the project and tells the owner where it shows. Conflicts, budget warnings and
    /// failures come back for the caller to show.
    func startFast(repo: String, text: String, model chosen: String = "", confirmBudget: Bool = false, attachments: [DraftAttachment] = []) async -> CreateOutcome {
        let models = (try? await getJSON("/v1/models").list("models")) ?? []
        let builder = chosen.isEmpty ? PlannerChoices.fastLaneModel(models) : chosen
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
    @State private var models: [JSON] = []
    @State private var modelID = ""
    /// True once you choose a model here; until then it follows the app's model as settings load.
    @State private var pickedModel = false
    @State private var busy = false
    @State private var error = ""
    @State private var budgetWarning = ""
    @State private var showBudget = false

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            // The same surface as every other place you type, sized for the sidebar.
            VStack(alignment: .leading, spacing: AppSpacing.xs) {
                HStack(spacing: AppSpacing.sm) {
                    TextField("Quick fix", text: $text)
                        .textFieldStyle(.plain)
                        .font(AppFont.body)
                        .focusEffectDisabled()
                        .focused($focused)
                        .disabled(busy)
                        .onSubmit { Task { await go(confirm: false) } }
                        .accessibilityLabel("Fast start")
                        .help("Starts a small fix right away, with no planning. Press Return to start.")
                    SendButton(enabled: !text.trimmingCharacters(in: .whitespaces).isEmpty && !project.isEmpty,
                               busy: busy, glyph: 20, help: "Start the quick fix") {
                        Task { await go(confirm: false) }
                    }
                }
                HStack(spacing: AppSpacing.xs) {
                    if !projects.isEmpty {
                        PickerChip(text: project, symbol: "folder", help: "Choose the project for the quick fix") {
                            ForEach(projects, id: \.self) { name in
                                Button(name) { project = name; FastStartMemory.remember(project: name) }
                            }
                        }
                    }
                    if !models.isEmpty {
                        PickerChip(text: ModelNames.friendly(modelID), symbol: "cpu", help: "Choose the model for the quick fix") {
                            ForEach(models.indices, id: \.self) { i in
                                let id = models[i].str("id")
                                Button(ModelNames.friendly(id)) { modelID = id; pickedModel = true }
                            }
                        }
                    }
                    Spacer(minLength: 0)
                }
                .padding(.leading, -AppSpacing.sm)
            }
            .padding(.leading, AppSpacing.lg).padding(.trailing, AppSpacing.xs).padding(.vertical, AppSpacing.sm)
            .inputSurface(focused: focused, radius: AppRadius.field)
            .onTapGesture { focused = true }
            if !error.isEmpty {
                Text(error).font(AppFont.note).foregroundStyle(theme.bad)
                    .lineLimit(3).fixedSize(horizontal: false, vertical: true).textSelection(.enabled)
            }
        }
        .padding(.horizontal, AppSpacing.lg)
        .padding(.bottom, AppSpacing.xl)
        .task { await loadProjects() }
        .onChange(of: model.settings.str("model")) { _, _ in followAppModel() }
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
        if let list = try? await model.getJSON("/v1/models").list("models") {
            models = list
            followAppModel()
        }
    }

    /// Settings can arrive after the model list, so this runs again when they do: an early guess
    /// (Claude's default) must not stick once the app's own model is known.
    private func followAppModel() {
        guard !pickedModel, !models.isEmpty else { return }
        modelID = PlannerChoices.appModel(models, settings: model.settings)
    }

    private func go(confirm: Bool) async {
        let request = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard !request.isEmpty, !busy else { return }
        guard !project.isEmpty else { error = "Add a project first."; return }
        busy = true
        error = ""
        defer { busy = false }
        switch await model.startFast(repo: project, text: request, model: modelID, confirmBudget: confirm) {
        case .started: text = ""
        case .conflicts(let list): error = list.joined(separator: "\n")
        case .budgetWarning(let msg): budgetWarning = msg; showBudget = true
        case .failed(let msg): error = msg
        }
    }
}

/// A menu that reads as a button: quiet text with a chevron at rest, an outlined, tinted pill when hovered.
struct PickerChip<Items: View>: View {
    @Environment(\.appTheme) private var theme
    @State private var hovered = false
    let text: String
    let symbol: String?
    let help: String
    @ViewBuilder var items: Items

    var body: some View {
        Menu { items } label: {
            HStack(spacing: AppSpacing.xs) {
                if let symbol { Image(systemName: symbol).imageScale(.small) }
                Text(text).lineLimit(1).truncationMode(.middle)
                Image(systemName: "chevron.up.chevron.down").font(.system(size: 8, weight: .semibold)).foregroundStyle(.tertiary)
            }
            .font(AppFont.note)
            .foregroundStyle(hovered ? Color.primary : Color.secondary)
            .padding(.horizontal, AppSpacing.sm).padding(.vertical, 3)
            .background(
                RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
                    .fill(hovered ? theme.accent.opacity(0.14) : Color.clear)
            )
            .overlay(
                RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
                    .strokeBorder(hovered ? theme.accent.opacity(0.7) : Color.clear, lineWidth: 1)
            )
            .contentShape(Rectangle())
        }
        .menuStyle(.button).buttonStyle(.plain).menuIndicator(.hidden).fixedSize()
        .onHover { hovered = $0 }
        .appAnimation(AppMotion.hover, value: hovered)
        .help(help)
        .accessibilityLabel(help)
    }
}
