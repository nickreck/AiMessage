import AgentKit
import AppKit
import SwiftUI

/// Plan Work: hand the manager an objective. One question per step (objective, repo, start point,
/// autonomy, agents), a breadcrumb on top, Back and Next below, as in the new-session wizard, whose
/// repo and start questions it shares (WizardSteps.swift).
struct NewWorkSheet: View {
    enum Step: Hashable { case objective, repo, start, autonomy, agents }
    enum Stage: Hashable { case pick, clone }

    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.appTheme) private var theme

    /// Set by "Plan as work" on a to-do: the sheet starts with its text and repo, and tells the
    /// caller the new work item's id so it can link the to-do.
    var onCreated: ((String) async -> Void)?

    init(prefill: TodoStyle.WorkPrefill? = nil, onCreated: ((String) async -> Void)? = nil) {
        self.onCreated = onCreated
        _objective = State(initialValue: prefill?.objective ?? "")
        _title = State(initialValue: prefill?.title ?? "")
        _repo = State(initialValue: prefill?.repo ?? "")
    }

    @State private var step: Step = .objective
    @State private var stage: Stage = .pick
    @FocusState private var textFocused: Bool

    // Objective
    @State private var objective = ""
    @State private var title = ""
    @State private var shape = ""
    @State private var attachments: [DraftAttachment] = []
    @State private var dropTargeted = false
    @State private var extracting = false
    @State private var pasteMonitor = PasteMonitor()

    // Repo and start
    @State private var repos: [JSON] = []
    @State private var activeRepo = ""
    @State private var reposLoaded = false
    @State private var repo = ""
    @State private var prs: [JSON] = []
    @State private var prNumber = ""
    @State private var base = ""
    @State private var prBranch = ""
    @State private var sel: String?
    @State private var text = ""

    // Autonomy and agents
    @State private var level = 3
    @State private var models: [JSON] = []
    @State private var managerModel = ""
    @State private var managerEffort = ""
    @State private var workerModel = ""
    @State private var workerEffort = ""
    @State private var costCap = ""

    @State private var error = ""
    @State private var busy = false
    @State private var budgetWarning = ""
    @State private var showBudget = false

    private let steps: [Step] = [.objective, .repo, .start, .autonomy, .agents]
    private var index: Int { steps.firstIndex(of: step) ?? 0 }
    private var isLast: Bool { step == .agents }

    private static let shapes: [(id: String, title: String, detail: String)] = [
        ("", "Let the manager judge", "It reads the objective and records the kind of work it sees. You can correct it later."),
        ("solution", "I know the solution", "The manager plans it faithfully and only flags a real problem, with evidence."),
        ("outcome", "I know the outcome, the approach is open", "The manager looks for the best way to get there."),
        ("experiment", "An experiment", "The point is to learn. The branch is disposable."),
        ("exploratory", "Exploratory", "You do not yet know what you want. The manager first lays out the options."),
    ]

    // MARK: drawing

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            StepProgress(names: steps.map(stepName), index: index, chosen: steps.prefix(index).map { stepName($0) + " " + chosen($0) })
                .padding([.horizontal, .top], AppSpacing.section).padding(.bottom, AppSpacing.lg)
            Divider()
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                VStack(alignment: .leading, spacing: AppSpacing.lg) {
                    Text(heading).font(.title2.weight(.semibold))
                    Text(hint).font(AppFont.body).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                    content.frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                }
                .id("\(step)/\(stage)")
                .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                ErrorLine(text: error)
            }
            .padding(AppSpacing.section)
            Divider()
            footer.padding(.horizontal, AppSpacing.section).padding(.vertical, AppSpacing.xl)
        }
        .frame(width: 640, height: 600)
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

    private func stepName(_ s: Step) -> String {
        switch s {
        case .objective: return "Objective"
        case .repo: return "Repo"
        case .start: return "Start"
        case .autonomy: return "Autonomy"
        case .agents: return "Agents"
        }
    }

    private func chosen(_ s: Step) -> String {
        switch s {
        case .objective: return String(objective.trimmingCharacters(in: .whitespacesAndNewlines).prefix(24))
        case .repo: return repo
        case .start: return prNumber.isEmpty ? "from scratch" : "PR #\(prNumber)"
        case .autonomy: return model.policySet.name(level)
        case .agents: return ""
        }
    }

    private var heading: String {
        switch (step, stage) {
        case (.objective, _): return "What should it achieve?"
        case (.repo, .clone): return "Which URL should it clone?"
        case (.repo, _): return "Which repo is it for?"
        case (.start, _): return "Starting from scratch, or attaching a PR?"
        case (.autonomy, _): return "How much may the manager decide alone?"
        case (.agents, _): return "Which agents?"
        }
    }

    private var hint: String {
        switch (step, stage) {
        case (.objective, _): return "What you want, why, and what success looks like. Screenshots and logs help. The manager investigates read-only and plans before anything is built."
        case (.repo, .clone): return "A git URL. It is cloned into your repos folder and added to the list."
        case (.repo, _): return "The manager reads this repo in a scratch copy and cannot change it."
        case (.start, _): return "Attaching a PR makes the manager plan from that PR's branch."
        case (.autonomy, _): return "You can change this at any time while it works. Questions already waiting stay open."
        case (.agents, _): return "The manager plans; the worker will implement. Both run on Claude."
        }
    }

    @ViewBuilder private var content: some View {
        switch (step, stage) {
        case (.objective, _): objectiveContent
        case (.repo, .clone):
            TextField("https://github.com/owner/repo.git", text: $text)
                .textFieldStyle(.roundedBorder).focused($textFocused)
                .onSubmit { Task { await submit() } }
        case (.repo, _):
            if reposLoaded {
                RepoStep(repos: repos, allowNone: false, selection: $sel, activate: { _ in Task { await submit() } },
                         clone: { enter(.repo, .clone) }, addFolder: chooseFolder)
            } else {
                ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
            }
        case (.start, _):
            StartStep(prs: prs, selection: $sel, activate: { _ in Task { await submit() } })
        case (.autonomy, _):
            ScrollView {
                AutonomySlider(level: $level, policy: model.policySet)
                    .padding(.horizontal, AppSpacing.xs)
            }
        case (.agents, _): agentsContent
        }
    }

    private var objectiveContent: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            if !attachments.isEmpty {
                AttachmentStrip(items: attachments) { a in attachments.removeAll { $0.id == a.id } }
            }
            NoteEditor(text: $objective, minHeight: 150, autofocus: true)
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
                Text("Paste or drop screenshots, logs and recordings").font(AppFont.meta).foregroundStyle(.secondary)
                if extracting { ProgressView().controlSize(.small) }
            }
            LabeledContent("Kind of work") {
                Picker("Kind of work", selection: $shape) {
                    ForEach(Self.shapes, id: \.id) { s in Text(s.title).tag(s.id) }
                }
                .labelsHidden()
                .fixedSize()
            }
            Text(Self.shapes.first { $0.id == shape }?.detail ?? "").font(AppFont.meta).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
            TextField("Title (optional)", text: $title).textFieldStyle(.roundedBorder)
        }
    }

    private var agentsContent: some View {
        let claude = ModelChoice.ordered(models, tool: "claude")
        return Form {
            Section("Manager") {
                modelPicker("Model", selection: $managerModel, models: claude)
                effortPicker("Effort", selection: $managerEffort)
            }
            Section {
                modelPicker("Model", selection: $workerModel, models: claude)
                effortPicker("Effort", selection: $workerEffort)
            } header: { Text("Worker") } footer: {
                Text("The worker starts by itself once the plan is handed off, and runs on this model and effort.")
            }
            Section {
                LabeledContent("Cost cap (dollars)") {
                    TextField("", text: $costCap, prompt: Text(defaultCapPrompt)).frame(width: 90).multilineTextAlignment(.trailing)
                }
            } header: { Text("Cost") } footer: {
                Text("Optional. The work pauses at the cap and asks you before it spends more; you get a warning at 80%. Leave empty to use the Settings default.")
            }
        }
        .formStyle(.grouped)
        .scrollContentBackground(.hidden)
    }

    private var defaultCapPrompt: String {
        let d = model.settings.double("work_cost_cap_usd") ?? 0
        return d > 0 ? "Default \(WorkCostCap.raiseText(d))" : "None"
    }

    private func modelPicker(_ label: String, selection: Binding<String>, models: [JSON]) -> some View {
        Picker(label, selection: selection) {
            Text("Agent's own default").tag("")
            if !selection.wrappedValue.isEmpty && !models.contains(where: { $0.str("id") == selection.wrappedValue }) {
                Text(selection.wrappedValue).tag(selection.wrappedValue)
            }
            ForEach(Array(models.enumerated()), id: \.offset) { _, m in Text(ModelChoice.label(m)).tag(m.str("id")) }
        }
    }

    private func effortPicker(_ label: String, selection: Binding<String>) -> some View {
        Picker(label, selection: selection) {
            ForEach(ModelChoice.efforts(tool: "claude"), id: \.id) { e in
                Text(e.label).tag(e.id == ModelChoice.defaultEffort ? "" : e.id)
            }
        }
    }

    private var footer: some View {
        HStack {
            Button("Back") { back() }.keyboardShortcut(.cancelAction)
            Text(index == 0 && stage == .pick ? "esc cancels" : "esc goes back").font(AppFont.meta).foregroundStyle(.tertiary)
            Spacer()
            if busy { ProgressView().controlSize(.small) }
            Button(isLast ? "Start planning" : "Next") { Task { await submit() } }
                .buttonStyle(KeyButtonStyle(key: "⏎", prominent: true))
                .keyboardShortcut(.defaultAction)
                .disabled(!canSubmit || busy)
        }
    }

    private var canSubmit: Bool {
        switch (step, stage) {
        case (.objective, _): return !objective.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty && !extracting
        case (.repo, .clone): return !text.trimmingCharacters(in: .whitespaces).isEmpty
        case (.repo, _): return sel != nil && sel != StartChoice.none
        case (.start, _): return sel != nil
        default: return true
        }
    }

    // MARK: moving between questions

    private func enter(_ s: Step, _ g: Stage) {
        step = s
        stage = g
        error = ""
        text = ""
        sel = nil
        switch (s, g) {
        case (.repo, .pick):
            let last = UserDefaults.standard.string(forKey: QuickStartMemory.repoKey) ?? ""
            let preferred = repos.contains { $0.str("name") == last } ? last : activeRepo
            sel = !repo.isEmpty ? repo : (repos.contains { $0.str("name") == preferred } ? preferred : repos.first?.str("name"))
        case (.repo, .clone):
            DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { textFocused = true }
        case (.start, _):
            sel = prNumber.isEmpty || prs.first(where: { $0.str("number") == prNumber }) == nil ? StartChoice.none : prNumber
        default: break
        }
    }

    private func back() {
        switch (step, stage) {
        case (_, .clone): enter(.repo, .pick)
        default:
            if index == 0 { dismiss(); return }
            enter(steps[index - 1], .pick)
        }
    }

    private func submit() async {
        guard canSubmit, !busy else { return }
        error = ""
        switch (step, stage) {
        case (.objective, _):
            enter(.repo, .pick)
        case (.repo, .clone):
            await addRepo(url: text.trimmingCharacters(in: .whitespaces))
        case (.repo, _):
            let picked = sel ?? ""
            if picked != repo { base = ""; prBranch = ""; prNumber = ""; prs = [] }
            repo = picked
            busy = true
            do { prs = try await RepoSteps.prs(model, repo: repo) } catch { self.error = "Could not load pull requests: \(errorText(error))" }
            busy = false
            if !error.isEmpty { return }
            enter(.start, .pick)
        case (.start, _):
            if let id = sel, let pr = prs.first(where: { $0.str("number") == id }) {
                prNumber = id; prBranch = pr.str("head"); base = pr.str("base")
            } else {
                prNumber = ""; prBranch = ""; base = ""
            }
            enter(.autonomy, .pick)
        case (.autonomy, _):
            enter(.agents, .pick)
        case (.agents, _):
            await start(confirm: false)
        }
    }

    // MARK: talking to the daemon

    private func load() async {
        await model.loadWorkPolicy()
        level = model.policySet.resolve(Int(model.settings.int("work_autonomy") ?? 0))
        managerModel = model.settings.str("work_manager_model")
        managerEffort = model.settings.str("work_manager_effort")
        workerModel = model.settings.str("work_worker_model")
        workerEffort = model.settings.str("work_worker_effort")
        do {
            let r = try await RepoSteps.repos(model)
            repos = r.repos
            activeRepo = r.active
        } catch { self.error = "Could not load repositories: \(errorText(error))" }
        reposLoaded = true
        if let list = try? await model.getJSON("/v1/models").list("models") { models = list }
    }

    private func chooseFolder() {
        guard let path = RepoSteps.chooseFolder(model) else { return }
        Task { await addRepo(path: path) }
    }

    private func addRepo(path: String = "", url: String = "") async {
        busy = true
        error = ""
        defer { busy = false }
        do {
            let added = try await RepoSteps.add(model, path: path, url: url)
            repos = added.repos
            repo = added.name
            activeRepo = added.name
            enter(.repo, .pick)
            sel = added.name
        } catch { self.error = errorText(error) }
    }

    /// Adds files. A screen recording also brings still frames of itself.
    private func add(_ more: [DraftAttachment]) {
        guard !more.isEmpty, step == .objective else { return }
        extracting = true
        Task {
            attachments.append(contentsOf: await VideoStills.expanded(more))
            extracting = false
        }
    }

    private func start(confirm: Bool) async {
        let capText = costCap.trimmingCharacters(in: .whitespaces)
        let cap = WorkCostCap.parseCap(capText)
        if !capText.isEmpty && cap == nil {
            error = "The cost cap must be a number of dollars, 0 or more."
            return
        }
        busy = true
        error = ""
        defer { busy = false }
        let outcome = await model.createWork(
            repo: repo, objective: objective.trimmingCharacters(in: .whitespacesAndNewlines),
            title: title.trimmingCharacters(in: .whitespaces), base: base, branch: prBranch, shape: shape,
            autonomy: level, managerModel: managerModel, managerEffort: managerEffort,
            attachments: attachments, costCapUSD: cap, confirmBudget: confirm)
        switch outcome {
        case .created(let id):
            await onCreated?(id)
            UserDefaults.standard.set(repo, forKey: QuickStartMemory.repoKey)
            // The worker reads these when the plan is handed off, so they are saved as settings, not per work item.
            for (key, value) in [("work_worker_model", workerModel), ("work_worker_effort", workerEffort)]
            where model.settings.str(key) != value {
                try? await model.setSetting(key, value)
            }
            dismiss()
        case .budgetWarning(let text): budgetWarning = text; showBudget = true
        case .failed(let text): error = text
        }
    }
}
