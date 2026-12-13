import AgentKit
import AppKit
import SwiftUI

struct SettingsView: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        TabView {
            GeneralPane().tabItem { Label("General", systemImage: "gearshape") }
            BudgetPane().tabItem { Label("Budgets", systemImage: "dollarsign.circle") }
            ToolsPane().tabItem { Label("Tools", systemImage: "wrench.and.screwdriver") }
            MemoryPane().tabItem { Label("Memory", systemImage: "brain") }
            AppearancePane().tabItem { Label("Appearance", systemImage: "paintpalette") }
            KeysPane().tabItem { Label("Keys", systemImage: "keyboard") }
        }
        .frame(width: 680, height: 580)
        .themed(model.theme)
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
                Label("Saved", systemImage: "checkmark").foregroundStyle(.green).font(.callout)
                    .transition(.opacity)
            }
            Spacer()
            Button("Save", action: save)
                .keyboardShortcut("s", modifiers: .command)
                .disabled(!canSave)
        }
        .animation(.easeOut(duration: 0.3), value: saved)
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
    var tool = "auto"
    var model = ""
    var issueRepo = ""
    var idle = ""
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
    @AppStorage("closeWindowQuits") private var closeQuits = true

    private var issueRepoError: String? {
        let t = values.issueRepo.trimmingCharacters(in: .whitespaces)
        return t.isEmpty || isIssueRepo(t) ? nil : "Use the form owner/name."
    }

    private var idleError: String? {
        guard let n = Int(values.idle.trimmingCharacters(in: .whitespaces)), n >= 0 else { return "Enter a whole number, 0 or more." }
        return nil
    }

    private var dirty: Bool { values != initial }
    private var valid: Bool { issueRepoError == nil && idleError == nil }

    var body: some View {
        VStack(spacing: 0) {
            Form {
                Section {
                    PathField(label: "Repositories folder", text: $values.reposDir, kind: .folder,
                              panelMessage: "Choose the folder agentctl keeps repositories in")
                    Picker("Default model", selection: $values.model) {
                        Text("Agent's own default").tag("")
                        if !values.model.isEmpty && !models.contains(where: { $0.str("id") == values.model }) {
                            Text(values.model).tag(values.model)
                        }
                        ForEach(Array(ModelChoice.ordered(models).enumerated()), id: \.offset) { _, m in
                            Text("\(ModelChoice.toolName(m.str("tool"))) · \(ModelChoice.label(m))").tag(m.str("id"))
                        }
                    }
                    Picker("Default agent", selection: $values.tool) {
                        Text("Auto").tag("auto")
                        Text("Claude").tag("claude")
                        Text("Grok").tag("grok")
                    }
                    Text("New sessions use the default model. The default agent only applies when that model doesn't belong to one (or none is set).")
                        .font(.caption).foregroundStyle(.secondary)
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
                    Toggle("Closing the window quits agentctl", isOn: $closeQuits)
                    Text("Off: the window closes and sessions keep running in the background.")
                        .font(.caption).foregroundStyle(.secondary)
                    Toggle("Notify when a session needs me", isOn: flag("notify", default: true))
                } header: { Text("Window & notifications") }

                Section {
                    Toggle("Switch to the fallback model when a session hits a usage limit", isOn: flag("auto_fallback", default: true))
                    Toggle("Carry a summary when switching agents", isOn: flag("switch_summary", default: true))
                } header: { Text("Sessions") }

                Section {
                    Toggle("Summarize pull requests with AI", isOn: flag("pr_summary", default: true))
                    TextField("Issue repository (owner/name)", text: $values.issueRepo)
                    if let issueRepoError { Text(issueRepoError).font(.caption).foregroundStyle(.red) }
                } header: { Text("Pull requests & issues") }

                Section {
                    Toggle("Record activity for the timesheet", isOn: flag("activity_log", default: true))
                    LabeledContent("Idle minutes") {
                        TextField("", text: $values.idle).frame(width: 80).multilineTextAlignment(.trailing)
                    }
                    if let idleError { Text(idleError).font(.caption).foregroundStyle(.red) }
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
        .task { models = (try? await model.getJSON("/v1/models").list("models")) ?? [] }
        .onChange(of: ["repos_dir", "tool", "model", "issue_repo", "timesheet_idle_min"].map { model.settings.str($0) }) { _, _ in if !dirty { load() } }
    }

    private func flag(_ key: String, default def: Bool) -> Binding<Bool> {
        Binding(
            get: { model.settings[key] == nil ? def : model.settings.bool(key) },
            set: { v in Task { error = await saveSettings(model, [(key, v)]) } }
        )
    }

    private func load() {
        let t = model.settings.str("tool")
        let v = GeneralValues(
            reposDir: model.settings.str("repos_dir"), tool: t.isEmpty ? "auto" : t,
            model: model.settings.str("model"),
            issueRepo: model.settings.str("issue_repo"), idle: model.settings.str("timesheet_idle_min"))
        values = v
        initial = v
    }

    private func save() async {
        saved = false
        guard valid, let minutes = Int(values.idle.trimmingCharacters(in: .whitespaces)) else { return }
        let snapshot = values
        error = await saveSettings(model, [
            ("repos_dir", snapshot.reposDir), ("tool", snapshot.tool), ("model", snapshot.model), ("timesheet_idle_min", minutes),
            ("issue_repo", snapshot.issueRepo.trimmingCharacters(in: .whitespaces)),
        ])
        if error.isEmpty { initial = snapshot }
        saved = error.isEmpty
    }
}

// MARK: Budgets

private struct BudgetPane: View {
    @EnvironmentObject var model: AppModel
    private static let keys = ["claude", "grok", "all"]
    /// Claude's limits are counted over a rolling 5 hours and week, so those get their own fields.
    private static let windowKeys = ["claude_5h", "claude_week"]
    private static var allKeys: [String] { keys + windowKeys }
    @State private var mode = "cost"
    @State private var spend: [String: String] = [:]
    @State private var tokens: [String: String] = [:]
    @State private var error = ""
    @State private var saved = false

    private func spendError(_ k: String) -> String? {
        parseAmount(spend[k] ?? "").valid ? nil : "Spend must be a number, 0 or more."
    }

    private func tokenError(_ k: String) -> String? {
        let t = parseAmount(tokens[k] ?? "")
        return t.valid && (t.value.map { $0 == $0.rounded() } ?? true) ? nil : "Tokens must be a whole number, 0 or more."
    }

    private var valid: Bool { Self.allKeys.allSatisfy { spendError($0) == nil && tokenError($0) == nil } }

    var body: some View {
        VStack(spacing: 0) {
            Form {
                Section {
                    Picker("Toolbar shows", selection: $mode) {
                        Text("Cost").tag("cost")
                        Text("Token spend").tag("tokens")
                    }
                    .pickerStyle(.segmented)
                } header: { Text("Usage meter") } footer: {
                    Text(mode == "cost" ? "Spent against your dollar budget." : "Tokens used against your token allotment.")
                }
                Section("Spend (dollars)") {
                    ForEach(Self.allKeys, id: \.self) { k in
                        TextField(label(k), text: binding($spend, k), prompt: Text("no limit"))
                        if let e = spendError(k) { Text(e).font(.caption).foregroundStyle(.red) }
                    }
                }
                Section {
                    ForEach(Self.allKeys, id: \.self) { k in
                        TextField(label(k), text: binding($tokens, k), prompt: Text("no limit"))
                        if let e = tokenError(k) { Text(e).font(.caption).foregroundStyle(.red) }
                    }
                } header: { Text("Tokens") } footer: {
                    Text("Claude has a 5 hour and a weekly limit; Grok and \"All agents\" are monthly, and \"All agents\" caps the combined total. Leave a field empty for no limit. Usage without a price stays unavailable; it is never counted as $0.00.")
                }
                Section {
                    Button("Remove all limits") {
                        for k in Self.allKeys { spend[k] = ""; tokens[k] = "" }
                        saved = false
                    }
                } footer: { Text("Clears the fields. Press Save to apply.") }
            }
            .formStyle(.grouped)
            StatusRow(error: error, saved: $saved, canSave: valid) { Task { await save() } }
                .padding([.horizontal, .bottom])
        }
        .onAppear(perform: load)
    }

    private func label(_ k: String) -> String {
        switch k {
        case "all": return "All agents (monthly)"
        case "claude_5h": return "Claude, 5 hour"
        case "claude_week": return "Claude, weekly"
        default: return k.capitalized + " (monthly)"
        }
    }

    private func isWindow(_ k: String) -> Bool { Self.windowKeys.contains(k) }

    private func binding(_ dict: Binding<[String: String]>, _ key: String) -> Binding<String> {
        Binding(get: { dict.wrappedValue[key] ?? "" }, set: { dict.wrappedValue[key] = $0 })
    }

    private func load() {
        let s = model.settings.numbers("monthly_budget")
        let t = model.settings.numbers("monthly_token_budget")
        let ws = model.settings.numbers("window_budget")
        let wt = model.settings.numbers("window_token_budget")
        mode = model.settings.str("usage_mode") == "tokens" ? "tokens" : "cost"
        for k in Self.allKeys {
            spend[k] = numberText(isWindow(k) ? ws[k] : s[k])
            tokens[k] = numberText(isWindow(k) ? wt[k] : t[k])
        }
    }

    private func save() async {
        saved = false
        guard valid else { return }
        var pairs: [(String, Any?)] = []
        pairs.append(("usage_mode", mode))
        for k in Self.allKeys {
            let prefix = isWindow(k) ? "window" : "monthly"
            pairs.append(("\(prefix)_budget.\(k)", parseAmount(spend[k] ?? "").value))
            pairs.append(("\(prefix)_token_budget.\(k)", parseAmount(tokens[k] ?? "").value.map { Int64($0) }))
        }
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
    @State private var cursorPath = ""
    @State private var claudeArgs = ""
    @State private var grokArgs = ""
    @State private var copyGlobs = ""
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
                        if detected.loading { ProgressView().controlSize(.small); Text("Checking…").font(.callout).foregroundStyle(.secondary) }
                    }
                }
                toolSection("Claude Code", id: "claude", path: $claudePath, args: $claudeArgs)
                toolSection("Grok", id: "grok", path: $grokPath, args: $grokArgs)
                toolSection("Cursor Agent (Grok models)", id: "cursor", path: $cursorPath, args: nil)
                Section {
                    TextField("Files copied into new worktrees (comma separated)", text: $copyGlobs)
                } header: { Text("Worktrees") } footer: { Text("Glob patterns such as .env, .env.*") }
            }
            .formStyle(.grouped)
            StatusRow(error: error, saved: $saved) { Task { await save() } }
                .padding([.horizontal, .bottom])
        }
        .task { await detected.load(model) }
        .onAppear {
            claudePath = model.settings.str("claude_path")
            grokPath = model.settings.str("grok_path")
            cursorPath = model.settings.str("cursor_path")
            claudeArgs = model.settings.strings("claude_args").joined(separator: ", ")
            grokArgs = model.settings.strings("grok_args").joined(separator: ", ")
            copyGlobs = model.settings.strings("worktree_copy").joined(separator: ", ")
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
                Text(checks[id] ?? "").font(.callout)
            }
        } header: { Text(title) } footer: {
            Text(args == nil ? "Leave Path empty to find it automatically. Uses the Grok extra arguments above."
                             : "Leave Path empty to find it automatically.")
        }
    }

    private func save() async {
        saved = false
        error = await saveSettings(model, [
            ("claude_path", claudePath), ("grok_path", grokPath), ("cursor_path", cursorPath),
            ("claude_args", splitBindings(claudeArgs)), ("grok_args", splitBindings(grokArgs)),
            ("worktree_copy", splitBindings(copyGlobs)),
        ])
        saved = error.isEmpty
    }

    private func check(_ tool: String) async {
        checks[tool] = "Checking…"
        checking.insert(tool)
        defer { checking.remove(tool) }
        // Save the path first so the daemon checks what is typed here.
        let path = tool == "claude" ? claudePath : (tool == "cursor" ? cursorPath : grokPath)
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
                Toggle("Give sessions memory context", isOn: flag("memory_enabled", default: true))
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
                VStack(alignment: .leading, spacing: 4) {
                    ForEach(embedderLines(detail), id: \.self) { Text($0) }
                    Text("Auto uses ONNX semantic embeddings when the runtime and model are available, otherwise hashing. Full-text search always carries exact terms.")
                }
            }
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

// MARK: Keys

private struct KeysPane: View {
    @EnvironmentObject var model: AppModel
    @State private var text: [String: String] = [:]
    @State private var error = ""
    @State private var saved = false

    private var actions: [String] { Keymap.defaults.keys.sorted { (Keymap.titles[$0] ?? $0) < (Keymap.titles[$1] ?? $1) } }

    var body: some View {
        VStack(spacing: 0) {
            Form {
                Section {
                    ForEach(actions, id: \.self) { action in
                        TextField(Keymap.titles[action] ?? action, text: Binding(get: { text[action] ?? "" }, set: { text[action] = $0 }))
                            .font(.body.monospaced())
                    }
                } header: {
                    Text("Comma separate alternatives, for example n, cmd+n. Modifiers are cmd, shift, ctrl, alt. Single keys work in the session list; shortcuts with a modifier work everywhere.")
                        .textCase(nil).fixedSize(horizontal: false, vertical: true)
                }
            }
            .formStyle(.grouped)
            HStack {
                Button("Reset to defaults") { Task { await reset() } }
                StatusRow(error: error, saved: $saved) { Task { await save() } }
            }
            .padding([.horizontal, .bottom])
        }
        .onAppear(perform: load)
    }

    private func load() {
        let keys = model.keymap
        for a in actions { text[a] = (keys[a] ?? []).joined(separator: ", ") }
    }

    private func save() async {
        saved = false
        var pairs: [(String, Any?)] = []
        for a in actions {
            let list = splitBindings(text[a] ?? "")
            if list == Keymap.defaults[a] && parseKeymap(model.settings["keymap"])[a] == nil { continue }
            guard !list.isEmpty else { error = "\(Keymap.titles[a] ?? a) needs at least one key. Use Reset to restore it."; return }
            pairs.append(("keymap.\(a)", list))
        }
        error = await saveSettings(model, pairs)
        saved = error.isEmpty
        load()
    }

    private func reset() async {
        error = await saveSettings(model, Keymap.defaults.keys.map { ("keymap.\($0)", Keymap.defaults[$0]) })
        saved = error.isEmpty
        load()
    }
}
