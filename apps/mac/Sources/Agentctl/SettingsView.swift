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
            LookPane().tabItem { Label("Look", systemImage: "paintpalette") }
            KeysPane().tabItem { Label("Keys", systemImage: "keyboard") }
        }
        .frame(width: 620, height: 520)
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

private struct StatusRow: View {
    let error: String
    let saved: Bool
    var body: some View {
        HStack {
            ErrorLine(text: error)
            if saved && error.isEmpty { Label("Saved", systemImage: "checkmark").foregroundStyle(.green).font(.callout) }
        }
    }
}

// MARK: General

private struct GeneralPane: View {
    @EnvironmentObject var model: AppModel
    @State private var reposDir = ""
    @State private var idle = ""
    @State private var issueRepo = ""
    @State private var tool = "auto"
    @State private var editor = UserDefaults.standard.string(forKey: Editors.defaultsKey) ?? "auto"
    @State private var error = ""
    @State private var saved = false

    var body: some View {
        Form {
            TextField("Repositories folder", text: $reposDir)
            Picker("Default agent", selection: $tool) {
                Text("Auto").tag("auto")
                Text("Claude").tag("claude")
                Text("Grok").tag("grok")
            }
            Picker("Editor", selection: $editor) {
                Text("Automatic").tag("auto")
                ForEach(Editors.gui, id: \.kind) { e in
                    Text(e.title + (Editors.appURL(e) == nil ? " (not found)" : "")).tag(e.kind)
                }
                ForEach(Editors.terminal, id: \.kind) { Text($0.title + " (terminal)").tag($0.kind) }
            }
            .onChange(of: editor) { _, new in UserDefaults.standard.set(new, forKey: Editors.defaultsKey) }
            Toggle("Notify when a session needs me", isOn: flag("notify", default: true))
            Toggle("Record activity for the timesheet", isOn: flag("activity_log", default: true))
            Toggle("Summarize pull requests with AI", isOn: flag("pr_summary", default: true))
            Toggle("Switch to the fallback model when a session hits a usage limit", isOn: flag("auto_fallback", default: true))
            Toggle("Carry a summary when switching agents", isOn: flag("switch_summary", default: true))
            TextField("Idle minutes before typing stops counting", text: $idle)
            TextField("Issue repository (owner/name)", text: $issueRepo)
            StatusRow(error: error, saved: saved)
            Button("Save") { Task { await save() } }
        }
        .formStyle(.grouped)
        .onAppear(perform: load)
    }

    private func flag(_ key: String, default def: Bool) -> Binding<Bool> {
        Binding(
            get: { model.settings[key] == nil ? def : model.settings.bool(key) },
            set: { v in Task { error = await saveSettings(model, [(key, v)]) } }
        )
    }

    private func load() {
        reposDir = model.settings.str("repos_dir")
        idle = model.settings.str("timesheet_idle_min")
        issueRepo = model.settings.str("issue_repo")
        let t = model.settings.str("tool")
        tool = t.isEmpty ? "auto" : t
    }

    private func save() async {
        saved = false
        guard let minutes = Int(idle.trimmingCharacters(in: .whitespaces)), minutes >= 0 else {
            error = "Idle minutes must be a whole number, 0 or more."
            return
        }
        error = await saveSettings(model, [
            ("repos_dir", reposDir), ("tool", tool), ("timesheet_idle_min", minutes), ("issue_repo", issueRepo),
        ])
        saved = error.isEmpty
    }
}

// MARK: Budgets

private struct BudgetPane: View {
    @EnvironmentObject var model: AppModel
    private static let keys = ["claude", "grok", "all"]
    @State private var spend: [String: String] = [:]
    @State private var tokens: [String: String] = [:]
    @State private var error = ""
    @State private var saved = false

    var body: some View {
        Form {
            Section("Monthly spend (dollars)") {
                ForEach(Self.keys, id: \.self) { k in
                    TextField(label(k), text: binding($spend, k), prompt: Text("no limit"))
                }
            }
            Section("Monthly tokens") {
                ForEach(Self.keys, id: \.self) { k in
                    TextField(label(k), text: binding($tokens, k), prompt: Text("no limit"))
                }
            }
            Text("\"All\" caps the combined total. Leave a field empty for no limit. Usage without a price stays unavailable; it is never counted as $0.00.")
                .font(.caption).foregroundStyle(.secondary)
            StatusRow(error: error, saved: saved)
            Button("Save") { Task { await save() } }
        }
        .formStyle(.grouped)
        .onAppear(perform: load)
    }

    private func label(_ k: String) -> String { k == "all" ? "All agents" : k.capitalized }

    private func binding(_ dict: Binding<[String: String]>, _ key: String) -> Binding<String> {
        Binding(get: { dict.wrappedValue[key] ?? "" }, set: { dict.wrappedValue[key] = $0 })
    }

    private func load() {
        let s = model.settings.numbers("monthly_budget")
        let t = model.settings.numbers("monthly_token_budget")
        for k in Self.keys {
            spend[k] = numberText(s[k])
            tokens[k] = numberText(t[k])
        }
    }

    private func save() async {
        saved = false
        var pairs: [(String, Any?)] = []
        for k in Self.keys {
            let s = parseAmount(spend[k] ?? "")
            guard s.valid else { error = "\(label(k)) spend must be a number, 0 or more."; return }
            pairs.append(("monthly_budget.\(k)", s.value))
            let t = parseAmount(tokens[k] ?? "")
            guard t.valid, t.value.map({ $0 == $0.rounded() }) ?? true else {
                error = "\(label(k)) tokens must be a whole number, 0 or more."
                return
            }
            pairs.append(("monthly_token_budget.\(k)", t.value.map { Int64($0) }))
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
    @State private var claudeArgs = ""
    @State private var grokArgs = ""
    @State private var copyGlobs = ""
    @State private var checks: [String: String] = [:]
    @State private var error = ""
    @State private var saved = false
    @StateObject private var detected = ToolsState()

    var body: some View {
        Form {
            Section("Installed tools") {
                if detected.loading && detected.tools.isEmpty { ProgressView().controlSize(.small) }
                ForEach(detected.tools.indices, id: \.self) { i in
                    ToolStatusRow(tool: detected.tools[i]) { Task { await detected.load(model) } }
                }
                ErrorLine(text: detected.error)
                HStack {
                    Button("Check again") { Task { await detected.load(model) } }.disabled(detected.loading)
                    if detected.loading { ProgressView().controlSize(.small) }
                }
            }
            Section("Claude Code") {
                TextField("Path", text: $claudePath, prompt: Text("found automatically"))
                TextField("Extra arguments (comma separated)", text: $claudeArgs)
                HStack { Button("Check") { Task { await check("claude") } }; Text(checks["claude"] ?? "").font(.callout) }
            }
            Section("Grok") {
                TextField("Path", text: $grokPath, prompt: Text("found automatically"))
                TextField("Extra arguments (comma separated)", text: $grokArgs)
                HStack { Button("Check") { Task { await check("grok") } }; Text(checks["grok"] ?? "").font(.callout) }
            }
            Section("Worktrees") {
                TextField("Files copied into new worktrees (comma separated)", text: $copyGlobs)
            }
            StatusRow(error: error, saved: saved)
            Button("Save") { Task { await save() } }
        }
        .formStyle(.grouped)
        .task { await detected.load(model) }
        .onAppear {
            claudePath = model.settings.str("claude_path")
            grokPath = model.settings.str("grok_path")
            claudeArgs = model.settings.strings("claude_args").joined(separator: ", ")
            grokArgs = model.settings.strings("grok_args").joined(separator: ", ")
            copyGlobs = model.settings.strings("worktree_copy").joined(separator: ", ")
        }
    }

    private func save() async {
        saved = false
        error = await saveSettings(model, [
            ("claude_path", claudePath), ("grok_path", grokPath),
            ("claude_args", splitBindings(claudeArgs)), ("grok_args", splitBindings(grokArgs)),
            ("worktree_copy", splitBindings(copyGlobs)),
        ])
        saved = error.isEmpty
    }

    private func check(_ tool: String) async {
        checks[tool] = "Checking…"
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
            Toggle("Give sessions memory context", isOn: flag("memory_enabled", default: true))
            Toggle("Turn off Grok's built-in memory", isOn: flag("grok_no_builtin_memory", default: false))
            Picker("Embedder", selection: $embedder) {
                Text("Auto").tag("auto")
                Text("Hash").tag("hash")
                Text("ONNX").tag("onnx")
            }
            .onChange(of: embedder) { _, new in
                if new != model.settings.str("embedder") { Task { error = await saveSettings(model, [("embedder", new)]) } }
            }
            ForEach(embedderLines(detail), id: \.self) { line in
                Text(line).font(.caption).foregroundStyle(.secondary)
            }
            Text("Auto uses ONNX semantic embeddings when the runtime and model are available, otherwise hashing. Full-text search always carries exact terms.")
                .font(.caption).foregroundStyle(.secondary)
            ErrorLine(text: error)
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

// MARK: Look

private struct SchemeDraft: Equatable {
    var name = ""
    var background = "#000000"
    var foreground = "#FFFFFF"
    var accent = "#5B8DEF"
    var warning = "#E6A817"
    var danger = "#E05252"
    var muted = "#8A8F98"
    var builtin = false

    init() {}
    init(_ j: JSON) {
        name = j.str("name"); background = j.str("background"); foreground = j.str("foreground")
        accent = j.str("accent"); warning = j.str("warning"); danger = j.str("danger"); muted = j.str("muted")
        builtin = j.bool("builtin")
    }

    var json: JSON {
        ["name": name, "background": background, "foreground": foreground, "accent": accent,
         "warning": warning, "danger": danger, "muted": muted, "builtin": builtin]
    }
}

private func hexString(_ color: Color) -> String {
    let c = NSColor(color).usingColorSpace(.sRGB) ?? .black
    return String(format: "#%02X%02X%02X", Int(round(c.redComponent * 255)), Int(round(c.greenComponent * 255)), Int(round(c.blueComponent * 255)))
}

private struct LookPane: View {
    @EnvironmentObject var model: AppModel
    @State private var draft = SchemeDraft()
    @State private var selected = ""
    @State private var contrast = ""
    @State private var describe = ""
    @State private var busy = false
    @State private var error = ""

    private var schemes: [JSON] { model.settings.list("schemes") }
    private var active: String { model.settings.str("active_scheme") }

    var body: some View {
        Form {
            Picker("Active scheme", selection: Binding(get: { active }, set: { use($0) })) {
                ForEach(schemes.indices, id: \.self) { Text(schemes[$0].str("name")).tag(schemes[$0].str("name")) }
            }
            Text("The scheme colors the terminal. \"system\" follows the macOS appearance.").font(.caption).foregroundStyle(.secondary)
            Section("Edit") {
                Picker("Scheme", selection: $selected) {
                    ForEach(schemes.indices, id: \.self) { Text(schemes[$0].str("name")).tag(schemes[$0].str("name")) }
                }
                .onChange(of: selected) { _, name in
                    if let j = schemes.first(where: { $0.str("name") == name }) { draft = SchemeDraft(j); contrast = "" }
                }
                TextField("Name", text: $draft.name)
                ForEach(fields, id: \.0) { label, path in
                    ColorPicker(label, selection: colorBinding(path), supportsOpacity: false)
                }
                if draft.builtin {
                    Text("Built-in schemes keep their colors. Change the name to save a copy.").font(.caption).foregroundStyle(.secondary)
                }
                HStack {
                    Button("Check contrast") { Task { await check() } }
                    Text(contrast).font(.callout)
                }
                HStack {
                    Button("Save") { Task { await save() } }
                        .disabled(draft.name.isEmpty || (draft.builtin && draft.name == selected))
                    Button("Delete", role: .destructive) { Task { await delete() } }
                        .disabled(draft.builtin)
                }
                HStack {
                    TextField("Describe a look, e.g. warm dusk", text: $describe)
                    Button("Generate") { Task { await generate() } }.disabled(describe.isEmpty || busy)
                }
            }
            ErrorLine(text: error)
        }
        .formStyle(.grouped)
        .onAppear {
            selected = active
            if let j = schemes.first(where: { $0.str("name") == active }) { draft = SchemeDraft(j) }
        }
    }

    private var fields: [(String, WritableKeyPath<SchemeDraft, String>)] {
        [("Background", \.background), ("Text", \.foreground), ("Accent", \.accent),
         ("Warning", \.warning), ("Danger", \.danger), ("Muted", \.muted)]
    }

    private func colorBinding(_ path: WritableKeyPath<SchemeDraft, String>) -> Binding<Color> {
        Binding(
            get: { NSColor(hex: draft[keyPath: path]).map { Color(nsColor: $0) } ?? Color(nsColor: .gray) },
            set: { draft[keyPath: path] = hexString($0); draft.builtin = false }
        )
    }

    private func use(_ name: String) {
        Task { error = await saveSettings(model, [("active_scheme", name)]) }
    }

    private func check() async {
        error = ""
        do {
            let r = try await model.postJSON("/v1/schemes/check", draft.json)
            let ratio = String(format: "%.1f:1", r.double("ratio") ?? 0)
            contrast = r.bool("pass") ? "\(ratio) passes (AA)" : "\(ratio) is too low (needs 4.5:1)"
        } catch { self.error = errorText(error) }
    }

    private func save() async {
        error = ""
        do {
            var body = draft.json
            body["builtin"] = false
            _ = try await model.postJSON("/v1/schemes", body)
            await model.reloadSettings()
            selected = draft.name
        } catch { self.error = errorText(error) }
    }

    private func delete() async {
        error = ""
        do {
            _ = try await model.client.delete("/v1/schemes/" + (draft.name.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? draft.name))
            await model.reloadSettings()
            selected = active
        } catch { self.error = errorText(error) }
    }

    private func generate() async {
        busy = true; error = ""
        defer { busy = false }
        do {
            let r = try await model.postJSON("/v1/schemes/describe", ["prompt": describe])
            draft = SchemeDraft(r)
            draft.builtin = false
            contrast = ""
        } catch { self.error = errorText(error) }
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
        VStack(alignment: .leading) {
            Text("Comma separate alternatives, for example n, cmd+n. Modifiers are cmd, shift, ctrl, alt. Single keys work in the session list; shortcuts with a modifier work everywhere.")
                .font(.caption).foregroundStyle(.secondary).padding([.horizontal, .top])
            Form {
                ForEach(actions, id: \.self) { action in
                    TextField(Keymap.titles[action] ?? action, text: Binding(get: { text[action] ?? "" }, set: { text[action] = $0 }))
                        .font(.body.monospaced())
                }
            }
            .formStyle(.grouped)
            HStack {
                StatusRow(error: error, saved: saved)
                Spacer()
                Button("Reset to defaults") { Task { await reset() } }
                Button("Save") { Task { await save() } }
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
