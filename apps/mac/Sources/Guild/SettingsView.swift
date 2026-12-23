import AgentKit
import AppKit
import SwiftUI

struct SettingsView: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        TabView {
            GeneralPane().tabItem { Label("General", systemImage: "gearshape") }
            ProjectsPane().tabItem { Label("Projects", systemImage: "folder") }
            BudgetPane().tabItem { Label("Budgets", systemImage: "dollarsign.circle") }
            RubricsPane().tabItem { Label("Rubrics", systemImage: "checklist") }
            SkillsPane().tabItem { Label("Skills", systemImage: "puzzlepiece.extension") }
            ToolsPane().tabItem { Label("Tools", systemImage: "wrench.and.screwdriver") }
            MemoryPane().tabItem { Label("Memory", systemImage: "brain") }
            CloudSyncPane().tabItem { Label("Cloud sync", systemImage: "icloud") }
            AppearancePane().tabItem { Label("Appearance", systemImage: "paintpalette") }
            // A domain expert sees no key hints, so no Keys tab either; every key still works.
            if model.isEngineer {
                KeysPane().tabItem { Label("Keys", systemImage: "keyboard") }
            }
        }
        .zoomedFrame(width: 680, height: 580)
        .themed(model.theme)
        .zoomed(model.zoom)
        .task { await model.reloadSettings() }
    }
}

/// Saves a batch of settings, stopping at the first error.
@MainActor
func saveSettings(_ model: AppModel, _ pairs: [(String, Any?)]) async -> String {
    for (key, value) in pairs {
        do { try await model.setSetting(key, value) } catch { return "\(key): \(errorText(error))" }
    }
    return ""
}

/// The picker the planner, builder and built-in reviewers share: the Claude models the installed agents offer,
/// and "Agent's own default" for an empty choice.
struct ClaudeModelPicker: View {
    let label: String
    @Binding var selection: String
    let models: [JSON]
    /// What an empty choice is called; the reviewer's default is a named model, so it passes its own text.
    var emptyLabel = "Agent's own default"

    var body: some View {
        let claude = ModelChoice.ordered(models, tool: "claude")
        Picker(label, selection: $selection) {
            Text(emptyLabel).tag("")
            if !selection.isEmpty && !claude.contains(where: { $0.str("id") == selection }) {
                Text(ModelNames.friendly(selection)).tag(selection)
            }
            ForEach(Array(claude.enumerated()), id: \.offset) { _, m in Text(ModelChoice.label(m)).tag(m.str("id")) }
        }
    }
}

/// How hard the agent thinks, for the same three settings.
struct ClaudeEffortPicker: View {
    let label: String
    @Binding var selection: String

    var body: some View {
        Picker(label, selection: $selection) {
            ForEach(ModelChoice.efforts(tool: "claude"), id: \.id) { e in
                Text(e.label).tag(e.id == ModelChoice.defaultEffort ? "" : e.id)
            }
        }
    }
}

/// The error line, a "Saved" confirmation that fades after about two seconds, and a trailing Save button (Command-S).
struct StatusRow: View {
    let error: String
    @Binding var saved: Bool
    var canSave = true
    let save: () -> Void

    var body: some View {
        HStack {
            ErrorLine(text: error)
            if saved && error.isEmpty {
                Label("Saved", systemImage: "checkmark").foregroundStyle(.green).font(AppFont.body)
                    .transition(.opacity)
            }
            Spacer()
            Button("Save", action: save)
                .keyboardShortcut("s", modifiers: .command)
                .disabled(!canSave)
        }
        .appAnimation(AppMotion.select, value: saved)
        .task(id: saved) {
            guard saved else { return }
            try? await Task.sleep(for: .seconds(2))
            if !Task.isCancelled { saved = false }
        }
    }
}

// MARK: General

private struct GeneralValues: Equatable {
    var reposDir = ""
    var model = ""
    var issueRepo = ""
    var idle = ""
    var managerModel = ""
    var managerEffort = ""
    var workerModel = ""
    var workerEffort = ""
    var loopRounds = ""
    var costCap = ""
}

private func isIssueRepo(_ t: String) -> Bool {
    t.range(of: #"^[\w.-]+/[\w.-]+$"#, options: .regularExpression) != nil
}

private struct GeneralPane: View {
    @EnvironmentObject var model: AppModel
    @State private var values = GeneralValues()
    @State private var initial = GeneralValues()
    @State private var editor = UserDefaults.standard.string(forKey: Editors.defaultsKey) ?? "auto"
    @State private var models: [JSON] = []
    @State private var error = ""
    @State private var saved = false
    /// The default autonomy for new work. It saves the moment it is changed, like the switches.
    @State private var autonomy = 5

    private var loopRoundsError: String? {
        let t = values.loopRounds.trimmingCharacters(in: .whitespaces)
        guard let n = Int(t), n >= 0, n <= 1000 else { return "Use a whole number from 0 (off) to 1000." }
        return nil
    }

    private var costCapError: String? {
        let r = parseAmount(values.costCap)
        return r.valid && (r.value ?? 0) <= 1_000_000 ? nil : "Use a number of dollars, 0 or more."
    }

    private var issueRepoError: String? {
        let t = values.issueRepo.trimmingCharacters(in: .whitespaces)
        return t.isEmpty || isIssueRepo(t) ? nil : "Use the form owner/name."
    }

    private var idleError: String? {
        guard let n = Int(values.idle.trimmingCharacters(in: .whitespaces)), n >= 0 else { return "Enter a whole number, 0 or more." }
        return nil
    }

    private var dirty: Bool { values != initial }
    private var valid: Bool { issueRepoError == nil && idleError == nil && loopRoundsError == nil && costCapError == nil }

    var body: some View {
        VStack(spacing: 0) {
            Form {
                Section {
                    Picker("I am", selection: Binding(
                        get: { model.audience },
                        set: { new in Task { error = await saveSettings(model, [("audience", new.setting)]) } }
                    )) {
                        ForEach(UserAudience.allCases, id: \.self) { Text($0.title).tag($0) }
                    }
                    .pickerStyle(.segmented)
                } header: { Text("How you work") } footer: {
                    Text(model.audience.detail + (model.isEngineer
                        ? " The master raises technical decisions with you, and key hints show everywhere."
                        : " The master asks you only about the business, and key hints are hidden; every key still works."))
                }

                Section {
                    PathField(label: "Repositories folder", text: $values.reposDir, kind: .folder,
                              panelMessage: "Choose the folder Guild keeps repositories in")
                    Picker("Default model", selection: $values.model) {
                        Text("Agent's own default").tag("")
                        if !values.model.isEmpty && !models.contains(where: { $0.str("id") == values.model }) {
                            Text(values.model).tag(values.model)
                        }
                        ForEach(Array(ModelChoice.ordered(models).enumerated()), id: \.offset) { _, m in
                            Text("\(ModelChoice.toolName(m.str("tool"))) · \(ModelChoice.label(m))").tag(m.str("id"))
                        }
                    }
                    Text("Errands you start by hand start on this model. The list comes from the installed agents, so it always shows what you can use.")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                    Picker("Editor", selection: $editor) {
                        Text("Automatic").tag("auto")
                        ForEach(Editors.gui, id: \.kind) { e in
                            Text(e.title + (Editors.appURL(e) == nil ? " (not found)" : "")).tag(e.kind)
                        }
                        ForEach(Editors.terminal, id: \.kind) { Text($0.title + " (terminal)").tag($0.kind) }
                    }
                    .onChange(of: editor) { _, new in UserDefaults.standard.set(new, forKey: Editors.defaultsKey) }
                } header: { Text("Workspace") }

                Section {
                    AutonomySlider(level: $autonomy, policy: model.policySet) { level in
                        Task { error = await saveSettings(model, [("work_autonomy", level)]) }
                    }
                    workModelPicker("Master", selection: $values.managerModel)
                    workEffortPicker("Master effort", selection: $values.managerEffort)
                    workModelPicker("Builder", selection: $values.workerModel)
                    workEffortPicker("Builder effort", selection: $values.workerEffort)
                    LabeledContent("Pause after this many rounds without progress") {
                        TextField("", text: $values.loopRounds).frame(width: 80).multilineTextAlignment(.trailing)
                    }
                    if let loopRoundsError { Text(loopRoundsError).font(AppFont.meta).foregroundStyle(.red) }
                    LabeledContent("Budget per commission (dollars)") {
                        TextField("", text: $values.costCap, prompt: Text("None")).frame(width: 80).multilineTextAlignment(.trailing)
                    }
                    if let costCapError { Text(costCapError).font(AppFont.meta).foregroundStyle(.red) }
                } header: { Text("Commissions") } footer: {
                    Text("A new commission starts with this level of involvement and these master and builder defaults; the New commission sheet can change them each time. Both run on Claude. The builder's choice applies when the plan is approved. When the master and the builder go back and forth for the rounds above without any new work, the commission pauses and asks you (0 turns this off). The budget pauses a commission and asks you at 100%, with a warning at 80%; a budget given when the commission is created or from its page wins. 0 or empty means no budget.")
                }

                // The routing editor (which builder does which kind of piece) is added here as its own section.

                Section {
                    Picker("Navigation", selection: Binding(get: { model.navStyle }, set: { model.setNavStyle($0) })) {
                        ForEach(NavStyle.allCases, id: \.self) { Text($0.title).tag($0) }
                    }
                } header: { Text("Navigation") } footer: {
                    Text("How you move between your commissions and errands. \(model.navStyle.detail)")
                }

                Section {
                    Toggle("Notify me when something needs me or finishes", isOn: flag("notify", default: true))
                } header: { Text("Window & notifications") }

                Section {
                    Toggle("Switch to the fallback model when an agent hits a usage limit", isOn: flag("auto_fallback", default: true))
                    Toggle("Carry a summary when switching agents", isOn: flag("switch_summary", default: true))
                } header: { Text("Agents") }

                Section {
                    Toggle("Summarize pull requests with AI", isOn: flag("pr_summary", default: true))
                    TextField("Issue repository (owner/name)", text: $values.issueRepo)
                    if let issueRepoError { Text(issueRepoError).font(AppFont.meta).foregroundStyle(.red) }
                } header: { Text("Pull requests & issues") }

                Section {
                    Toggle("Record activity for the timesheet", isOn: flag("activity_log", default: true))
                    LabeledContent("Idle minutes") {
                        TextField("", text: $values.idle).frame(width: 80).multilineTextAlignment(.trailing)
                    }
                    if let idleError { Text(idleError).font(AppFont.meta).foregroundStyle(.red) }
                } header: { Text("Timesheet") } footer: {
                    Text("Pauses of up to this many minutes between active minutes count as working time. 0 counts only minutes with activity.")
                }

                Section {} footer: { Text("Switches apply right away. Press Save for text fields.") }
            }
            .formStyle(.grouped)
            StatusRow(error: error, saved: $saved, canSave: dirty && valid) { Task { await save() } }
                .padding([.horizontal, .bottom])
        }
        .onAppear(perform: load)
        .task {
            models = (try? await model.getJSON("/v1/models").list("models")) ?? []
            await model.loadWorkPolicy()
            autonomy = model.policySet.resolve(Int(model.settings.int("work_autonomy") ?? 0))
        }
        .onChange(of: ["repos_dir", "model", "issue_repo", "timesheet_idle_min", "work_manager_model", "work_manager_effort",
                       "work_worker_model", "work_worker_effort", "work_loop_rounds", "work_cost_cap_usd"].map { model.settings.str($0) }) { _, _ in if !dirty { load() } }
    }

    private func workModelPicker(_ label: String, selection: Binding<String>) -> some View {
        ClaudeModelPicker(label: label, selection: selection, models: models)
    }

    private func workEffortPicker(_ label: String, selection: Binding<String>) -> some View {
        ClaudeEffortPicker(label: label, selection: selection)
    }

    private func flag(_ key: String, default def: Bool) -> Binding<Bool> {
        Binding(
            get: { model.settings[key] == nil ? def : model.settings.bool(key) },
            set: { v in Task { error = await saveSettings(model, [(key, v)]) } }
        )
    }

    private func load() {
        let v = GeneralValues(
            reposDir: model.settings.str("repos_dir"),
            model: model.settings.str("model"),
            issueRepo: model.settings.str("issue_repo"), idle: model.settings.str("timesheet_idle_min"),
            managerModel: model.settings.str("work_manager_model"), managerEffort: model.settings.str("work_manager_effort"),
            workerModel: model.settings.str("work_worker_model"), workerEffort: model.settings.str("work_worker_effort"),
            loopRounds: model.settings["work_loop_rounds"] == nil ? "6" : String(model.settings.int("work_loop_rounds") ?? 6),
            costCap: (model.settings.double("work_cost_cap_usd") ?? 0) > 0 ? WorkCostCap.raiseText(model.settings.double("work_cost_cap_usd") ?? 0) : "")
        values = v
        initial = v
        autonomy = model.policySet.resolve(Int(model.settings.int("work_autonomy") ?? 0))
    }

    private func save() async {
        saved = false
        guard valid, let minutes = Int(values.idle.trimmingCharacters(in: .whitespaces)),
              let rounds = Int(values.loopRounds.trimmingCharacters(in: .whitespaces)) else { return }
        let snapshot = values
        error = await saveSettings(model, [
            ("repos_dir", snapshot.reposDir), ("model", snapshot.model), ("timesheet_idle_min", minutes),
            ("issue_repo", snapshot.issueRepo.trimmingCharacters(in: .whitespaces)),
            ("work_manager_model", snapshot.managerModel), ("work_manager_effort", snapshot.managerEffort),
            ("work_worker_model", snapshot.workerModel), ("work_worker_effort", snapshot.workerEffort),
            ("work_loop_rounds", rounds), ("work_cost_cap_usd", parseAmount(snapshot.costCap).value ?? 0),
        ])
        if error.isEmpty { initial = snapshot }
        saved = error.isEmpty
    }
}

// MARK: Budgets

private struct BudgetPane: View {
    @EnvironmentObject var model: AppModel
    /// Dollar budgets are monthly and optional: no agent reports a dollar limit.
    private static let keys = ["claude", "grok", "all"]
    @State private var mode = "cost"
    @State private var spend: [String: String] = [:]
    @State private var error = ""
    @State private var saved = false

    private func spendError(_ k: String) -> String? {
        parseAmount(spend[k] ?? "").valid ? nil : "Spend must be a number, 0 or more."
    }

    private var valid: Bool { Self.keys.allSatisfy { spendError($0) == nil } }
    private var tokenMode: Bool { mode == "tokens" }
    private var tools: [JSON] { model.budget.list("tools") }

    var body: some View {
        VStack(spacing: 0) {
            Form {
                Section {
                    Picker("Track spend as", selection: $mode) {
                        Text("Money (dollars)").tag("cost")
                        Text("Tokens").tag("tokens")
                    }
                    .pickerStyle(.segmented)
                } header: { Text("Usage meter") } footer: {
                    Text(tokenMode
                         ? "Tokens used against the limit each agent reports for itself."
                         : "Money spent this month, estimated at list price from real token usage.")
                }
                if tokenMode { reportedSection } else { moneySection }
            }
            .formStyle(.grouped)
            if tokenMode {
                ErrorLine(text: error).padding([.horizontal, .bottom])
            } else {
                StatusRow(error: error, saved: $saved, canSave: valid) { Task { await save() } }
                    .padding([.horizontal, .bottom])
            }
        }
        .onAppear(perform: load)
        .onChange(of: mode) { _, new in
            guard new != model.settings.str("usage_mode") else { return }
            Task {
                error = await saveSettings(model, [("usage_mode", new)])
                await model.reloadBudget()
            }
        }
    }

    // MARK: Tokens: read, never entered

    private var reportedSection: some View {
        Section {
            ForEach(tools.indices, id: \.self) { i in
                let line = BudgetLine(tools[i])
                ForEach(line.windows.indices, id: \.self) { j in
                    let w = line.windows[j]
                    LabeledContent(line.name + ", " + w.label.lowercased()) {
                        Text(reported(w)).foregroundStyle(.secondary).monospacedDigit()
                    }
                }
            }
            if tools.isEmpty { Text("No usage yet.").foregroundStyle(.secondary) }
        } header: { Text("Reported by your agents") } footer: {
            Text("There is nothing to enter. Claude reports how much of its 5 hour and weekly limits you have used, and Grok how much of your plan. Until an agent has reported a percentage, only the tokens used are shown.")
        }
    }

    private func reported(_ w: BudgetWindow) -> String {
        guard let left = w.percentLeft else { return "\(Fmt.tokens(w.tokens)) tokens · waiting for the agent to report" }
        return "\(left)% left · \(Fmt.tokens(w.tokens)) tokens"
    }

    // MARK: Money: spend, with optional budgets

    private var moneySection: some View {
        Group {
            Section("This month") {
                ForEach(tools.indices, id: \.self) { i in
                    let t = tools[i]
                    let name = t.str("tool").prefix(1).uppercased() + t.str("tool").dropFirst()
                    LabeledContent(name) {
                        let label = spendText(t.str("spend")) + (t.bool("lower_bound") ? "+" : "")
                        Text(label).foregroundStyle(.secondary).monospacedDigit()
                            .help(t.bool("lower_bound") ? "Some models have no price, so this is a lower bound." : "")
                    }
                }
                if tools.isEmpty { Text("No usage yet.").foregroundStyle(.secondary) }
            }
            Section {
                ForEach(Self.keys, id: \.self) { k in
                    TextField(label(k), text: binding($spend, k), prompt: Text("no limit"))
                    if let e = spendError(k) { Text(e).font(AppFont.meta).foregroundStyle(.red) }
                }
                Button("Remove all limits") {
                    for k in Self.keys { spend[k] = "" }
                    saved = false
                }
            } header: { Text("Monthly budget (optional)") } footer: {
                Text("No agent reports a dollar limit, so set one only if you want a warning at 80 percent and a confirmation before starting an errand. Models with no price are left out of spend and never counted as $0.00.")
            }
        }
    }

    private func label(_ k: String) -> String {
        k == "all" ? "All agents" : k.capitalized
    }

    private func binding(_ dict: Binding<[String: String]>, _ key: String) -> Binding<String> {
        Binding(get: { dict.wrappedValue[key] ?? "" }, set: { dict.wrappedValue[key] = $0 })
    }

    private func load() {
        let s = model.settings.numbers("monthly_budget")
        mode = model.settings.str("usage_mode") == "tokens" ? "tokens" : "cost"
        for k in Self.keys { spend[k] = numberText(s[k]) }
    }

    /// Saves the dollar budgets. Token and window limits already in the
    /// config are left as they are: they are not edited here any more.
    private func save() async {
        saved = false
        guard valid else { return }
        var pairs: [(String, Any?)] = [("usage_mode", mode)]
        for k in Self.keys { pairs.append(("monthly_budget.\(k)", parseAmount(spend[k] ?? "").value)) }
        error = await saveSettings(model, pairs)
        saved = error.isEmpty
        await model.reloadBudget()
        load()
    }
}

// MARK: Tools

private struct ToolsPane: View {
    @EnvironmentObject var model: AppModel
    @State private var claudePath = ""
    @State private var grokPath = ""
    @State private var claudeArgs = ""
    @State private var grokArgs = ""
    @State private var copyGlobs = ""
    /// Extra commands read-only sessions may run (readonly_allow_commands), comma-separated.
    @State private var readonlyCommands = ""
    /// Extra environment settings read-only sessions may set (readonly_allow_env), comma-separated.
    @State private var readonlyEnv = ""
    /// Websites read-only sessions may reach (readonly_allowed_hosts), comma-separated.
    @State private var readonlyHosts = ""
    @State private var checks: [String: String] = [:]
    @State private var checking: Set<String> = []
    @State private var error = ""
    @State private var saved = false
    @StateObject private var detected = ToolsState()

    var body: some View {
        VStack(spacing: 0) {
            Form {
                Section("Installed tools") {
                    if detected.loading && detected.tools.isEmpty { ProgressView().controlSize(.small) }
                    ForEach(detected.tools.indices, id: \.self) { i in
                        ToolStatusRow(tool: detected.tools[i]) { Task { await detected.load(model) } }
                    }
                    ErrorLine(text: detected.error)
                    HStack {
                        Button("Check again") { Task { await detected.load(model) } }.disabled(detected.loading)
                        if detected.loading { ProgressView().controlSize(.small); Text("Checking…").font(AppFont.body).foregroundStyle(.secondary) }
                    }
                }
                toolSection("Claude Code", id: "claude", path: $claudePath, args: $claudeArgs)
                toolSection("Grok Build", id: "grok", path: $grokPath, args: $grokArgs)
                Section {
                    TextField("Files copied into new worktrees (comma separated)", text: $copyGlobs)
                } header: { Text("Worktrees") } footer: { Text("Glob patterns such as .env, .env.*") }
                ReadonlySection(commands: $readonlyCommands, envNames: $readonlyEnv, hosts: $readonlyHosts)
                Section {
                    Button("Set up again…") {
                        NSApp.windows.first(where: { $0.canBecomeMain })?.makeKeyAndOrderFront(nil)
                        model.present(.setup)
                    }
                } header: { Text("Setup") } footer: {
                    Text("Reopens the welcome wizard. What is already installed is left as it is; you can set up what was skipped, or turn pieces off to remove them.")
                }
            }
            .formStyle(.grouped)
            StatusRow(error: error, saved: $saved) { Task { await save() } }
                .padding([.horizontal, .bottom])
        }
        .task { await detected.load(model) }
        .onAppear {
            claudePath = model.settings.str("claude_path")
            grokPath = model.settings.str("grok_path")
            claudeArgs = model.settings.strings("claude_args").joined(separator: ", ")
            grokArgs = model.settings.strings("grok_args").joined(separator: ", ")
            copyGlobs = model.settings.strings("worktree_copy").joined(separator: ", ")
            readonlyCommands = model.settings.strings("readonly_allow_commands").joined(separator: ", ")
            readonlyEnv = model.settings.strings("readonly_allow_env").joined(separator: ", ")
            readonlyHosts = model.settings.strings("readonly_allowed_hosts").joined(separator: ", ")
        }
    }

    @ViewBuilder
    private func toolSection(_ title: String, id: String, path: Binding<String>, args: Binding<String>?) -> some View {
        Section {
            PathField(label: "Path", text: path, prompt: "found automatically", kind: .file,
                      panelMessage: "Choose the \(title) executable")
            if let args { TextField("Extra arguments (comma separated)", text: args) }
            HStack {
                Button("Check") { Task { await check(id) } }.disabled(checking.contains(id))
                if checking.contains(id) { ProgressView().controlSize(.small) }
                Text(checks[id] ?? "").font(AppFont.body)
            }
        } header: { Text(title) } footer: {
            Text(args == nil ? "Leave Path empty to find it automatically. Uses the Grok extra arguments above."
                             : "Leave Path empty to find it automatically.")
        }
    }

    private func save() async {
        saved = false
        error = await saveSettings(model, [
            ("claude_path", claudePath), ("grok_path", grokPath),
            ("claude_args", splitBindings(claudeArgs)), ("grok_args", splitBindings(grokArgs)),
            ("worktree_copy", splitBindings(copyGlobs)),
            ("readonly_allow_commands", splitBindings(readonlyCommands)),
            ("readonly_allow_env", splitBindings(readonlyEnv)),
            ("readonly_allowed_hosts", splitBindings(readonlyHosts)),
        ])
        saved = error.isEmpty
    }

    private func check(_ tool: String) async {
        checks[tool] = "Checking…"
        checking.insert(tool)
        defer { checking.remove(tool) }
        // Save the path first so the daemon checks what is typed here.
        let path = tool == "claude" ? claudePath : grokPath
        _ = await saveSettings(model, [("\(tool)_path", path)])
        do {
            let r = try await model.postJSON("/v1/tools/check", ["tool": tool])
            checks[tool] = (r.bool("authenticated") ? "Signed in · " : "Not signed in · ") + r.str("path")
        } catch { checks[tool] = errorText(error) }
    }
}

// MARK: Memory

private struct MemoryPane: View {
    @EnvironmentObject var model: AppModel
    @State private var embedder = "auto"
    @State private var error = ""
    @State private var detail: JSON = [:]

    var body: some View {
        Form {
            Section("Context") {
                Toggle("Give errands memory context", isOn: flag("memory_enabled", default: true))
                Toggle("Turn off Grok's built-in memory", isOn: flag("grok_no_builtin_memory", default: false))
            }
            Section {
                Picker("Embedder", selection: $embedder) {
                    Text("Auto").tag("auto")
                    Text("Hash").tag("hash")
                    Text("ONNX").tag("onnx")
                }
                .onChange(of: embedder) { _, new in
                    if new != model.settings.str("embedder") { Task { error = await saveSettings(model, [("embedder", new)]) } }
                }
                ErrorLine(text: error)
            } header: { Text("Embeddings") } footer: {
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    ForEach(embedderLines(detail), id: \.self) { Text($0) }
                    Text("Auto uses ONNX semantic embeddings when the runtime and model are available, otherwise hashing. Full-text search always carries exact terms.")
                }
            }
            MemoryRulesShareSection()
        }
        .formStyle(.grouped)
        .onAppear {
            let e = model.settings.str("embedder")
            embedder = e.isEmpty ? "auto" : e
        }
        .task {
            if let st = try? await model.getJSON("/v1/memory/status") { detail = st.obj("embedder_detail") }
        }
    }

    private func flag(_ key: String, default def: Bool) -> Binding<Bool> {
        Binding(
            get: { model.settings[key] == nil ? def : model.settings.bool(key) },
            set: { v in Task { error = await saveSettings(model, [(key, v)]) } }
        )
    }
}
