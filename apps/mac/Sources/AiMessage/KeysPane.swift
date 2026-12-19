import AgentKit
import AppKit
import SwiftUI

/// Settings, Keys: every binding in the app, grouped, searchable, and recorded by pressing the keys.
struct KeysPane: View {
    @EnvironmentObject var model: AppModel
    @State private var filter = ""
    @State private var error = ""
    @State private var recording: String?
    @AppStorage(VimText.enabledKey) private var vimOn = true
    @AppStorage(VimText.remapKey) private var remap = ""

    private var keymap: [String: [String]] { model.keymap }
    /// The preset of the chosen key style, which the overrides are laid over.
    private var preset: [String: [String]] { KeyPresets.preset(model.keyStyle) }
    /// The user's own bindings: the actions whose keys differ from the preset.
    private var overrides: [String: [String]] { parseKeymap(model.settings["keymap"]) }

    var body: some View {
        VStack(spacing: 0) {
            styleBar
            Divider()
            HStack(spacing: AppSpacing.md) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                TextField("Filter keys", text: $filter).textFieldStyle(.plain)
                if !filter.isEmpty {
                    Button { filter = "" } label: { Image(systemName: "xmark.circle.fill") }
                        .buttonStyle(.plain).foregroundStyle(.secondary)
                }
                Divider().frame(height: 16)
                Button("Reset all", role: .destructive) { Task { await resetAll() } }
                    .disabled(customized.isEmpty)
            }
            .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.md)
            Divider()
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 18, pinnedViews: []) {
                    ForEach(Keymap.groups, id: \.title) { group in
                        let actions = group.actions.filter(matches)
                        if !actions.isEmpty {
                            section(group.title, icon: group.icon, actions: actions)
                        }
                    }
                    if filter.isEmpty || "vim typing text remap".contains(filter.lowercased()) { vimSection }
                    footnote
                }
                .padding(AppSpacing.page)
            }
            if !error.isEmpty { ErrorLine(text: error).padding(AppSpacing.lg) }
        }
        .onDisappear { stopRecording() }
    }

    private func matches(_ action: String) -> Bool {
        let q = filter.trimmingCharacters(in: .whitespaces).lowercased()
        guard !q.isEmpty else { return true }
        let hay = [Keymap.titles[action] ?? "", Keymap.details[action] ?? "", action] + (keymap[action] ?? []) + (keymap[action] ?? []).map(Keymap.label)
        return hay.contains { $0.lowercased().contains(q) }
    }

    private var customized: [String] { overrides.keys.sorted() }

    // MARK: Key style

    private var styleBar: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            HStack(spacing: AppSpacing.md) {
                Text("Key style")
                Picker("Key style", selection: Binding(
                    get: { model.keyStyle },
                    set: { new in Task { error = await saveSettings(model, [("key_style", new)]) } }
                )) {
                    Text("Vim").tag(KeyPresets.vimStyle)
                    Text("Classic").tag(KeyPresets.classicStyle)
                }
                .pickerStyle(.segmented).labelsHidden().fixedSize()
                Spacer()
            }
            Text(model.keyStyle == KeyPresets.classicStyle
                 ? "Classic: one letter per command, like n for a new errand, t for analytics and q to quit."
                 : "Vim: j and k move, gg and G jump, o starts an errand, O a commission, dd closes, cw renames, ga opens analytics, : the palette and :q quits.")
                .font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            if !customized.isEmpty {
                Text("Keys you changed stay as you set them in either style.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
        }
        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.md)
    }

    // MARK: Sections

    private func section(_ title: String, icon: String, actions: [String]) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Label(title, systemImage: icon).font(AppFont.section).padding(.bottom, AppSpacing.sm)
            VStack(spacing: 0) {
                ForEach(Array(actions.enumerated()), id: \.element) { i, action in
                    if i > 0 { Divider() }
                    row(action)
                }
            }
            .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: AppRadius.field))
            .overlay(RoundedRectangle(cornerRadius: AppRadius.field).strokeBorder(Color.secondary.opacity(0.2)))
        }
    }

    private func row(_ action: String) -> some View {
        let bindings = keymap[action] ?? []
        let isDefault = overrides[action] == nil
        return HStack(alignment: .center, spacing: AppSpacing.lg) {
            VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                Text(Keymap.titles[action] ?? action)
                if let d = Keymap.details[action] {
                    Text(d).font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                }
                ForEach(conflicts(action, bindings), id: \.self) { c in
                    Label(c, systemImage: "exclamationmark.triangle.fill").font(AppFont.meta).foregroundStyle(.orange)
                }
            }
            Spacer(minLength: 8)
            HStack(spacing: AppSpacing.sm) {
                ForEach(bindings, id: \.self) { b in chip(action, b) }
                if recording == action {
                    Text("Press keys… ⌫ cancels")
                        .font(AppFont.codeMeta)
                        .padding(.horizontal, AppSpacing.md).padding(.vertical, 3)
                        .background(Color.accentColor.opacity(0.25), in: Capsule())
                } else {
                    Button { startRecording(action) } label: { Image(systemName: "plus") }
                        .buttonStyle(.borderless).help("Add a key for \(Keymap.titles[action] ?? action)")
                }
                Button { Task { await reset(action) } } label: {
                    Image(systemName: "arrow.uturn.backward")
                }
                .buttonStyle(.borderless).help("Back to the \(model.keyStyle == KeyPresets.classicStyle ? "Classic" : "Vim") key")
                .opacity(isDefault ? 0 : 1).disabled(isDefault)
            }
        }
        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.md)
    }

    private func chip(_ action: String, _ binding: String) -> some View {
        HStack(spacing: AppSpacing.xs) {
            Text(Keymap.label(binding)).font(AppFont.code)
            Button {
                var list = keymap[action] ?? []
                list.removeAll { $0 == binding }
                guard !list.isEmpty else { error = "\(Keymap.titles[action] ?? action) needs at least one key."; return }
                Task { await set(action, list) }
            } label: { Image(systemName: "xmark").font(AppFont.style(.caption2).weight(.bold)) }
                .buttonStyle(.plain).foregroundStyle(.secondary).help("Remove this key")
        }
        .padding(.horizontal, 7).padding(.vertical, 3)
        .background(Color.primary.opacity(0.09), in: RoundedRectangle(cornerRadius: AppRadius.control))
    }

    /// Other actions that use the same key. Plain keys clash only with plain keys; combos only with combos.
    private func conflicts(_ action: String, _ bindings: [String]) -> [String] {
        var out: [String] = []
        for b in bindings {
            for (other, list) in keymap where other != action && list.contains(b) {
                out.append("\(Keymap.label(b)) is also \(Keymap.titles[other] ?? other)")
            }
        }
        return out.sorted()
    }

    // MARK: Typing

    private var vimSection: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Label("Vim in text boxes", systemImage: "character.cursor.ibeam").font(AppFont.section)
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                Toggle("Use Vim keys in every text box", isOn: $vimOn)
                Text("A box opens ready to type. Esc (or the key above) goes to normal mode: h j k l w b e 0 ^ $ gg G f t % { } move, x dd D cc cw C s r J ~ . edit, d c y with a motion or iw aw i\" i( work, v and V select, y p yank and paste, u and ⌃R undo and redo. In a one-line box Return still submits.")
                    .font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                HStack {
                    Text("Remap normal-mode keys")
                    TextField("H=^, L=$", text: $remap).textFieldStyle(.roundedBorder).font(AppFont.style(.body).monospaced())
                }
                .disabled(!vimOn)
                Text("Pairs like H=^ make H act as ^ in normal mode. Separate pairs with commas.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
            .padding(AppSpacing.xl)
            .background(Color.primary.opacity(0.04), in: RoundedRectangle(cornerRadius: AppRadius.field))
            .overlay(RoundedRectangle(cornerRadius: AppRadius.field).strokeBorder(Color.secondary.opacity(0.2)))
        }
    }

    private var footnote: some View {
        Text("Return, Tab, Esc to cancel and the usual ⌘C ⌘V ⌘X ⌘Z ⌘A stay as macOS has them. Single keys work where no text box has the keyboard; shortcuts with ⌘ or ⌃ work everywhere. Two plain keys in a row, like gg, make a sequence: its first key waits a moment for the second and does nothing on its own.")
            .font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
    }

    // MARK: Saving

    /// Saves an override. Keys equal to the preset are not stored (the daemon drops them), so they read as not changed.
    private func set(_ action: String, _ list: [String]) async {
        if list == preset[action] { await reset(action); return }
        error = await saveSettings(model, [("keymap.\(action)", list)])
    }

    /// Removes an action's override: it takes the preset's keys again.
    private func reset(_ action: String) async {
        error = await saveSettings(model, [("keymap.\(action)", nil)])
    }

    /// Removes every override.
    private func resetAll() async {
        error = await saveSettings(model, [("keymap", [String: [String]]())])
    }

    // MARK: Recording

    @State private var monitor: Any?
    @State private var chord = ""
    @State private var commit: DispatchWorkItem?

    private func startRecording(_ action: String) {
        stopRecording()
        recording = action
        chord = ""
        KeyGate.suspended = true
        monitor = NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            guard let b = Keymap.binding(from: event) else { return nil }
            MainActor.assumeIsolated { captured(b, action: action) }
            return nil
        }
    }

    private func stopRecording() {
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = nil
        commit?.cancel()
        recording = nil
        KeyGate.suspended = false
    }

    private func captured(_ b: String, action: String) {
        if b == "backspace" { stopRecording(); return }
        commit?.cancel()
        let plain = b.count == 1
        if !plain && !chord.isEmpty { finish(chord, action); return }
        if !plain { finish(b, action); return }
        // A plain key may start a sequence like gg: wait a moment for the next one.
        chord += b
        let work = DispatchWorkItem { [chord] in finish(chord, action) }
        commit = work
        DispatchQueue.main.asyncAfter(deadline: .now() + 0.7, execute: work)
    }

    private func finish(_ binding: String, _ action: String) {
        stopRecording()
        var list = keymap[action] ?? []
        guard !list.contains(binding) else { return }
        list.append(binding)
        Task { await set(action, list) }
    }
}
