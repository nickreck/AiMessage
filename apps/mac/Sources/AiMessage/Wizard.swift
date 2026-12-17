import AgentKit
import AppKit
import SwiftUI

/// The new-session wizard: one question per step (repo, model with its effort, how it runs, prompt when it runs in the background, name),
/// a breadcrumb on top, Back and Next below. Compare mode asks for a Claude model and then a Grok
/// model. Enter goes on, Esc goes back (and closes on the first question).
struct NewSessionSheet: View {
    enum Step: Hashable { case repo, start, model, second, run, prompt, name }
    enum Stage: Hashable { case pick, other, effort, clone }

    /// What was chosen for one model question.
    struct Lane {
        var model = ""
        var tool = ""
        var effort = ""
        var typed = false
    }

    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @Environment(\.appTheme) private var theme
    let compare: Bool

    init(background: Bool, compare: Bool) {
        self.compare = compare
        let d = UserDefaults.standard
        _runInBackground = State(initialValue: background || (!compare && d.bool(forKey: QuickStartMemory.backgroundKey)))
    }

    @State private var repos: [JSON] = []
    @State private var models: [JSON] = []
    @State private var activeRepo = ""
    @State private var loaded = false
    /// The model list is slow to get, so the wizard opens on the repos without it.
    @State private var modelsLoaded = false

    @State private var step: Step = .repo
    @State private var stage: Stage = .pick
    @State private var sel: String?
    @State private var text = ""

    @State private var repo = ""
    @State private var repoChosen = false
    @State private var prs: [JSON] = []
    /// The open PR the session attaches to; empty to start from scratch.
    @State private var prNumber = ""
    @State private var base = ""
    @State private var prBranch = ""
    @State private var first = Lane()
    @State private var second = Lane()
    @State private var runInBackground: Bool
    @State private var prompt = ""
    @State private var name = ""

    @State private var conflicts: [String] = []
    @State private var budgetWarning = ""
    @State private var showBudget = false
    @State private var error = ""
    @State private var busy = false
    @FocusState private var textFocused: Bool

    private static let none = "@none"

    private var steps: [Step] {
        let branch: [Step] = (repoChosen && repo.isEmpty) ? [] : [.start]
        return compare ? [.repo] + branch + [.model, .second, .prompt, .name]
            : [.repo] + branch + [.model, .run] + (runInBackground ? [.prompt] : []) + [.name]
    }
    private var index: Int { steps.firstIndex(of: step) ?? 0 }
    private var isLast: Bool { step == .name }
    private var isFirstQuestion: Bool { index == 0 && stage == .pick }

    /// The tool a model question is limited to: Claude then Grok in compare mode.
    private var laneTool: String? {
        guard compare else { return nil }
        return step == .second ? "grok" : "claude"
    }

    private var lane: Lane { step == .second ? second : first }

    private func setLane(_ l: Lane) {
        if step == .second { second = l } else { first = l }
    }

    private var startLabel: String {
        runInBackground && !compare ? "Start in background" : (compare ? "Start both" : "Start the session")
    }

    // MARK: drawing

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            breadcrumb.padding([.horizontal, .top], AppSpacing.section).padding(.bottom, AppSpacing.lg)
            Divider()
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                if loaded {
                    VStack(alignment: .leading, spacing: AppSpacing.lg) {
                        Text(title).font(.title2.weight(.semibold))
                        let h = hint
                        if !h.isEmpty { Text(h).font(AppFont.body).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true) }
                        content
                            .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                    }
                    .id("\(step)/\(stage)")  // each question starts with an empty search box
                    .transition(.opacity)
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
                } else {
                    ProgressView().frame(maxWidth: .infinity, maxHeight: .infinity)
                }
                if !conflicts.isEmpty {
                    VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                        Label("This can't start yet", systemImage: "exclamationmark.triangle.fill").foregroundStyle(.red)
                        ForEach(conflicts, id: \.self) { Text("• " + $0).font(AppFont.body) }
                    }
                }
                ErrorLine(text: error)
            }
            .padding(AppSpacing.section)
            Divider()
            footer.padding(.horizontal, AppSpacing.section).padding(.vertical, AppSpacing.xl)
        }
        .frame(width: 620, height: 520)
        .task { await load() }
        .sheet(isPresented: $showBudget) {
            BudgetConfirm(message: budgetWarning,
                          onConfirm: { showBudget = false; Task { await start(confirm: true) } },
                          onCancel: { showBudget = false; budgetWarning = "" })
                .environmentObject(model)
                .themedSheet(theme)
        }
    }

    private var breadcrumb: some View {
        StepProgress(names: steps.map(stepName), index: index,
                     chosen: steps.prefix(index).map { stepName($0) + " " + chosen($0) })
    }

    private func stepName(_ s: Step) -> String {
        switch s {
        case .repo: return "Repo"
        case .start: return "Start"
        case .model: return compare ? "Claude" : "Model"
        case .second: return "Grok"
        case .run: return "Run"
        case .prompt: return "Prompt"
        case .name: return "Name"
        }
    }

    private func chosen(_ s: Step) -> String {
        switch s {
        case .repo: return repoChosen ? (repo.isEmpty ? "No repo" : repo) : ""
        case .start: return prNumber.isEmpty ? "from scratch" : "PR #\(prNumber)"
        case .model: return describe(first)
        case .second: return describe(second)
        case .run: return runInBackground ? "Background" : "Open"
        case .prompt: return prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ? "none" : String(prompt.trimmingCharacters(in: .whitespacesAndNewlines).prefix(24))
        case .name: return name
        }
    }

    private func describe(_ l: Lane) -> String {
        var s = l.model.isEmpty ? "default" : l.model
        if !l.effort.isEmpty { s += " · " + ModelChoice.effortLabel(l.effort) }
        return s
    }

    private var title: String {
        switch (step, stage) {
        case (.repo, .clone): return "Which URL should it clone?"
        case (.repo, _): return "Which repo should it work in?"
        case (.start, _): return "Starting from scratch, or attaching a PR?"
        case (.model, .effort), (.second, .effort): return "\(modelName(lane)): how much effort?"
        case (.model, _): return compare ? "Which Claude model?" : "Which model should it use?"
        case (.second, _): return "Which Grok model?"
        case (.run, _): return "How should it run?"
        case (.prompt, _): return "What should it work on?"
        case (.name, _): return "What should the session be called?"
        }
    }

    private func modelName(_ l: Lane) -> String {
        if let m = models.first(where: { $0.str("id") == l.model }) { return ModelChoice.label(m) }
        return l.model.isEmpty ? "The default model" : l.model
    }

    private var hint: String {
        switch (step, stage) {
        case (.repo, .clone): return "A git URL. It is cloned into your repos folder and added to the list."
        case (.repo, _): return "Pick a repo, or none to start in an empty scratch folder."
        case (.start, _): return "Attaching a PR opens the session on that PR's branch."
        case (.model, .other), (.second, .other): return "Type a model id. Leave it empty to use the default."
        case (.model, .effort), (.second, .effort):
            return "More effort means more thinking: better on hard work, slower, and it costs more."
        case (.model, _), (.second, _): return "Press / to search."
        case (.run, _): return "In the background it works on a prompt without opening a terminal. Open it to work with it yourself."
        case (.prompt, _): return compare ? "Both agents get the same prompt." : "Required: what it should work on in the background."
        case (.name, _): return "Optional. Leave it empty and the daemon names it from the prompt."
        }
    }

    @ViewBuilder private var content: some View {
        switch (step, stage) {
        case (.repo, .clone):
            TextField("https://github.com/owner/repo.git", text: $text)
                .textFieldStyle(.roundedBorder).focused($textFocused)
                .onSubmit { Task { await submit() } }
        case (.repo, _):
            VStack(alignment: .leading, spacing: AppSpacing.sm) {
                PickList(ids: repoIDs, selection: $sel, activate: { _ in Task { await submit() } },
                         search: { id in
                             guard let r = repos.first(where: { $0.str("name") == id }) else { return "no repo" }
                             return r.str("name") + " " + r.str("path")
                         }) { id in
                    if let r = repos.first(where: { $0.str("name") == id }) {
                        VStack(alignment: .leading) {
                            Text(r.str("name"))
                            if !r.str("path").isEmpty { Text(r.str("path")).font(AppFont.meta).foregroundStyle(.secondary) }
                        }
                    } else {
                        VStack(alignment: .leading) {
                            Text("No repo")
                            Text("A scratch folder, no worktree").font(AppFont.meta).foregroundStyle(.secondary)
                        }
                    }
                }
                HStack(spacing: AppSpacing.xxl) {
                    Button { enter(.repo, .clone) } label: { Label("Clone a repo from a URL…", systemImage: "arrow.down.circle") }
                        .buttonStyle(.bordered)
                    Button(action: chooseRepoFolder) { Label("Add a repo from this Mac…", systemImage: "folder.badge.plus") }
                        .buttonStyle(.bordered)
                }
            }
        case (.start, _):
            PickList(ids: startIDs, selection: $sel, activate: { _ in Task { await submit() } },
                     search: { id in id == Self.none ? "scratch new" : (prFor(id).map { "#\($0.str("number")) \($0.str("title")) \($0.str("head"))" } ?? id) }) { id in
                if id == Self.none {
                    VStack(alignment: .leading) {
                        Text("Start from scratch")
                        Text("A new branch off the repo's default branch").font(AppFont.meta).foregroundStyle(.secondary)
                    }
                } else if let pr = prFor(id) {
                    VStack(alignment: .leading) {
                        Text("#\(pr.str("number")) \(pr.str("title"))")
                        Text(pr.str("head")).font(AppFont.meta).foregroundStyle(.secondary)
                    }
                }
            }
        case (.model, .effort), (.second, .effort):
            EffortPickList(tool: lane.tool, selection: $sel) { _ in Task { await submit() } }
        case (.model, .other), (.second, .other):
            ModelOtherField(text: $text) { Task { await submit() } }
        case (.model, _), (.second, _):
            if !modelsLoaded {
                VStack(spacing: AppSpacing.md) {
                    ProgressView()
                    Text("Loading models…").font(AppFont.body).foregroundStyle(.secondary)
                }.frame(maxWidth: .infinity, maxHeight: .infinity)
            } else {
            ModelPickList(models: ModelChoice.ordered(models, tool: laneTool), current: lane.model,
                          configured: model.settings.str("model"), selection: $sel) { _ in Task { await submit() } }
            }
        case (.run, _):
            PickList(ids: runIDs, selection: $sel, activate: { _ in Task { await submit() } },
                     search: { Self.runTitle($0).lowercased() }) { id in
                VStack(alignment: .leading) {
                    Text(Self.runTitle(id))
                    Text(Self.runDetail(id)).font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
        case (.prompt, _):
            NoteEditor(text: $text, minHeight: 130, autofocus: true)
        case (.name, _):
            TextField("optional", text: $text)
                .textFieldStyle(.roundedBorder).focused($textFocused)
                .onSubmit { Task { await submit() } }
        }
    }

    private var runIDs: [String] { ["open", "background"] }

    private static func runTitle(_ id: String) -> String {
        switch id {
        case "background": return "Run in the background"
        default: return "Open it now"
        }
    }

    private static func runDetail(_ id: String) -> String {
        switch id {
        case "background": return "Starts on a prompt you give next"
        default: return "Opens the session"
        }
    }

    private var startIDs: [String] { [Self.none] + prs.map { $0.str("number") } }

    private func prFor(_ id: String) -> JSON? { prs.first { $0.str("number") == id } }

    private var repoIDs: [String] { repos.map { $0.str("name") } + [Self.none] }

    private var footer: some View {
        HStack {
            Button("Back") { back() }.keyboardShortcut(.cancelAction)
            Text(isFirstQuestion ? "esc cancels" : "esc goes back").font(AppFont.meta).foregroundStyle(.tertiary)
            Spacer()
            if busy { ProgressView().controlSize(.small) }
            Button(isLast ? startLabel : "Next") { Task { await submit() } }
                .buttonStyle(KeyButtonStyle(key: "⏎", prominent: true))
                .keyboardShortcut(.defaultAction)
                .disabled(!canSubmit || busy)
        }
    }

    private var canSubmit: Bool {
        guard loaded else { return false }
        if !modelsLoaded, step == .model || step == .second, stage == .pick { return false }
        switch (step, stage) {
        case (.repo, .clone): return !text.trimmingCharacters(in: .whitespaces).isEmpty
        case (.repo, _), (.start, _), (.model, .pick), (.second, .pick), (.model, .effort), (.second, .effort): return sel != nil
        case (.run, _): return sel != nil
        case (.prompt, _): return !(compare || runInBackground) || !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
        default: return true
        }
    }

    // MARK: moving between questions

    /// Shows a question and puts its starting value in place.
    private func enter(_ s: Step, _ g: Stage) {
        step = s
        stage = g
        error = ""
        conflicts = []
        text = ""
        sel = nil
        switch (s, g) {
        case (.repo, .pick):
            let last = UserDefaults.standard.string(forKey: QuickStartMemory.repoKey) ?? ""
            let preferred = repos.contains { $0.str("name") == last } ? last : activeRepo
            sel = repoChosen ? (repo.isEmpty ? Self.none : repo) : (repos.contains { $0.str("name") == preferred } ? preferred : repos.first?.str("name") ?? Self.none)
        case (.repo, .clone):
            focusText()
        case (.start, _):
            sel = prNumber.isEmpty || prFor(prNumber) == nil ? Self.none : prNumber
        case (.model, .pick), (.second, .pick):
            let l = lane
            sel = l.typed ? ModelChoice.other
                : ModelChoice.start(ModelChoice.ordered(models, tool: laneTool), prefer: l.model, configured: model.settings.str("model"))
        case (.model, .other), (.second, .other):
            text = lane.model
            focusText()
        case (.model, .effort), (.second, .effort):
            sel = lane.effort.isEmpty ? ModelChoice.defaultEffort : lane.effort
        case (.run, _):
            sel = runInBackground ? "background" : "open"
        case (.prompt, _):
            text = prompt
            focusText()
        case (.name, _):
            text = name
            focusText()
        default: break
        }
    }

    private func focusText() {
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { textFocused = true }
    }

    private func advance() {
        guard index + 1 < steps.count else { return }
        enter(steps[index + 1], .pick)
    }

    private func back() {
        switch (step, stage) {
        case (_, .clone): enter(.repo, .pick)
        case (.model, .effort), (.second, .effort): enter(step, lane.typed ? .other : .pick)
        case (.model, .other), (.second, .other): enter(step, .pick)
        default:
            if index == 0 { dismiss(); return }
            let previous = steps[index - 1]
            let wasModel = previous == .model || previous == .second
            enter(previous, wasModel ? .effort : .pick)
        }
    }

    private func submit() async {
        guard canSubmit, !busy else { return }
        error = ""
        conflicts = []
        switch (step, stage) {
        case (.repo, .clone):
            await addRepo(url: text.trimmingCharacters(in: .whitespaces))
        case (.repo, _):
            let picked = (sel == Self.none || sel == nil) ? "" : sel!
            if picked != repo || !repoChosen { base = ""; prBranch = ""; prNumber = ""; prs = [] }
            repo = picked
            repoChosen = true
            if !repo.isEmpty { await loadPRs() }
            if !error.isEmpty { return }
            advance()
        case (.start, _):
            if let id = sel, let pr = prFor(id) {
                prNumber = id; prBranch = pr.str("head"); base = pr.str("base")
            } else {
                prNumber = ""; prBranch = ""; base = ""
            }
            advance()
        case (.model, .pick), (.second, .pick):
            guard let id = sel else { return }
            if id == ModelChoice.other {
                var l = lane
                l.typed = true
                setLane(l)
                enter(step, .other)
                return
            }
            let tool = models.first { $0.str("id") == id }?.str("tool") ?? Compare.modelTool(id)
            var l = lane
            if l.model != id { l.effort = "" }
            l.model = id
            l.tool = tool
            l.typed = false
            setLane(l)
            enter(step, .effort)
        case (.model, .other), (.second, .other):
            let id = text.trimmingCharacters(in: .whitespaces)
            let owner = Compare.modelTool(id)
            if let want = laneTool, !owner.isEmpty, owner != want {
                error = "\(id) runs in \(ModelChoice.toolName(owner)); this question is for \(ModelChoice.toolName(want))."
                return
            }
            var l = lane
            if l.model != id { l.effort = "" }
            l.model = id
            l.tool = laneTool ?? owner
            l.typed = true
            setLane(l)
            enter(step, .effort)
        case (.model, .effort), (.second, .effort):
            var l = lane
            l.effort = (sel == nil || sel == ModelChoice.defaultEffort) ? "" : sel!
            setLane(l)
            advance()
        case (.run, _):
            runInBackground = (sel == "background")
            if !runInBackground { prompt = "" }
            enter(runInBackground ? .prompt : .name, .pick)
        case (.prompt, _):
            prompt = text
            advance()
        case (.name, _):
            name = text
            await start(confirm: false)
        default:
            break
        }
    }

    // MARK: talking to the daemon

    private func load() async {
        guard !loaded else { return }
        do {
            let r = try await model.getJSON("/v1/repos")
            repos = r.list("repos")
            activeRepo = r.str("active")
        } catch { self.error = "Could not load repositories: \(errorText(error))" }
        loaded = true
        let keep = error
        enter(.repo, .pick)
        error = keep
        await loadModels()
    }

    /// Runs after the repos are showing; a model question waits for it only if reached first.
    private func loadModels() async {
        do {
            models = try await model.getJSON("/v1/models").list("models")
        } catch { self.error = "Could not load models: \(errorText(error))" }
        let configured = model.settings.str("model")
        if !configured.isEmpty {
            if !compare || Compare.modelTool(configured) != "grok" { first.model = configured }
            if compare, Compare.modelTool(configured) == "grok" { second.model = configured }
        }
        let d = UserDefaults.standard
        let last = d.string(forKey: QuickStartMemory.modelKey) ?? ""
        if !compare, !last.isEmpty, models.contains(where: { $0.str("id") == last }) {
            first.model = last
            first.tool = models.first { $0.str("id") == last }?.str("tool") ?? ""
            first.effort = d.string(forKey: QuickStartMemory.effortKey) ?? ""
        }
        modelsLoaded = true
        // A model question that was already open now has its list: pick its starting value.
        if (step == .model || step == .second), stage == .pick { enter(step, .pick) }
    }

    private func loadPRs() async {
        // Always reload: the daemon fetches origin first, so the list is current.
        busy = true
        defer { busy = false }
        do {
            let r = try await model.getJSON("/v1/repos/\(repo)/prs")
            prs = r.list("prs")
        } catch { self.error = "Could not load pull requests: \(errorText(error))" }
    }

    private func chooseRepoFolder() {
        let p = NSOpenPanel()
        p.canChooseDirectories = true
        p.canChooseFiles = false
        p.message = "Choose a git repo"
        let reposDir = (model.settings.str("repos_dir") as NSString).expandingTildeInPath
        if !reposDir.isEmpty, FileManager.default.fileExists(atPath: reposDir) { p.directoryURL = URL(fileURLWithPath: reposDir) }
        guard p.runModal() == .OK, let url = p.url else { return }
        Task { await addRepo(path: url.path) }
    }

    private func addRepo(path: String = "", url: String = "") async {
        busy = true
        error = ""
        defer { busy = false }
        do {
            let body: JSON = url.isEmpty ? ["path": path] : ["url": url]
            let r = try await model.postJSON("/v1/repos", body)
            let list = try await model.getJSON("/v1/repos")
            repos = list.list("repos")
            repo = r.str("name")
            repoChosen = false
            activeRepo = r.str("name")
            enter(.repo, .pick)
            sel = r.str("name")
        } catch { self.error = errorText(error) }
    }

    private func start(confirm: Bool) async {
        busy = true
        error = ""
        conflicts = []
        defer { busy = false }
        let outcome = await model.create(
            repo: repo, model: first.model, tool: first.tool.isEmpty ? "auto" : first.tool,
            name: name, prompt: prompt, base: base, branch: prBranch, background: runInBackground && !compare, compare: compare,
            compareModels: compare ? ["claude": first.model, "grok": second.model] : nil,
            effort: first.effort,
            compareEfforts: compare ? ["claude": first.effort, "grok": second.effort] : nil,
            confirmBudget: confirm)
        switch outcome {
        case .started:
            QuickStartMemory.remember(repo: repo, model: first.model, effort: first.effort,
                                      background: runInBackground, compare: compare)
            dismiss()
        case .conflicts(let list): conflicts = list
        case .budgetWarning(let text): budgetWarning = text; showBudget = true
        case .failed(let text): error = text
        }
    }
}

/// "Budget" confirmation: the warning, then Start it or Cancel.
struct BudgetConfirm: View {
    let message: String
    var onConfirm: () -> Void
    var onCancel: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xl) {
            Text("Budget").font(AppFont.title)
            WarningLine(text: message)
            HStack {
                Spacer()
                Button("Cancel", action: onCancel).keyboardShortcut(.cancelAction)
                Button("Start it", action: onConfirm)
                    .buttonStyle(KeyButtonStyle(key: "⏎", prominent: true))
                    .keyboardShortcut(.defaultAction)
            }
        }
        .padding(AppSpacing.section)
        .frame(width: 440)
    }
}
