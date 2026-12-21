import AgentKit
import AppKit
import SwiftUI

struct SchemeDraft: Equatable {
    var name = ""
    var background = "#16181D"
    var foreground = "#E7E4DF"
    var accent = "#5B8DEF"
    var warning = "#E6A817"
    var danger = "#E05252"
    var muted = "#8A8F98"
    var builtin = false

    init() {}
    init(_ j: JSON) {
        name = j.str("name")
        background = Palette.normalizedHex(j.str("background")) ?? background
        foreground = Palette.normalizedHex(j.str("foreground")) ?? foreground
        accent = Palette.normalizedHex(j.str("accent")) ?? accent
        warning = Palette.normalizedHex(j.str("warning")) ?? warning
        danger = Palette.normalizedHex(j.str("danger")) ?? danger
        muted = Palette.normalizedHex(j.str("muted")) ?? muted
        builtin = j.bool("builtin")
    }

    var json: JSON {
        ["name": name, "background": background, "foreground": foreground, "accent": accent,
         "warning": warning, "danger": danger, "muted": muted, "builtin": false]
    }

    var labelHex: String { Palette.labelHex(onAccent: accent, background: background) }
}

private func hexString(_ color: Color) -> String {
    let c = NSColor(color).usingColorSpace(.sRGB) ?? .black
    return String(format: "#%02X%02X%02X", Int(round(c.redComponent * 255)), Int(round(c.greenComponent * 255)), Int(round(c.blueComponent * 255)))
}

private func color(_ hex: String) -> Color {
    NSColor(hex: hex).map { Color(nsColor: $0) } ?? .gray
}

// MARK: Card

/// One swatch card in the scheme grid.
private struct SchemeCard: View {
    let scheme: JSON
    let isActive: Bool
    let action: () -> Void

    private var name: String { scheme.str("name") }
    private var isSystem: Bool { name == "system" }

    var body: some View {
        Button(action: action) {
            VStack(spacing: AppSpacing.sm) {
                swatch
                    .frame(width: 140, height: 88)
                    .clipShape(RoundedRectangle(cornerRadius: AppRadius.field))
                    .overlay {
                        RoundedRectangle(cornerRadius: AppRadius.field)
                            .strokeBorder(isActive ? Color.accentColor : Color(nsColor: .separatorColor), lineWidth: isActive ? 2 : 1)
                    }
                    .overlay(alignment: .topTrailing) {
                        if isActive {
                            Image(systemName: "checkmark.circle.fill")
                                .foregroundStyle(Color.accentColor, .white)
                                .padding(5)
                        }
                    }
                    .overlay(alignment: .topLeading) {
                        if scheme.bool("builtin") && !isSystem {
                            Image(systemName: "lock.fill").font(AppFont.note)
                                .foregroundStyle(color(scheme.str("muted"))).padding(AppSpacing.sm)
                        }
                    }
                HStack(spacing: AppSpacing.xs) {
                    Text(Palette.title(forScheme: name)).font(AppFont.body)
                }
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel(Palette.title(forScheme: name) + (scheme.bool("builtin") ? ", built in" : ""))
        .accessibilityAddTraits(isActive ? .isSelected : [])
    }

    @ViewBuilder private var swatch: some View {
        if isSystem {
            ZStack {
                HStack(spacing: 0) {
                    Color.white
                    Color(white: 0.12)
                }
                HStack(spacing: 0) {
                    Text("Aa").font(.title2.weight(.semibold)).foregroundStyle(.black).frame(maxWidth: .infinity)
                    Text("Aa").font(.title2.weight(.semibold)).foregroundStyle(.white).frame(maxWidth: .infinity)
                }
            }
        } else {
            let accentHex = Palette.normalizedHex(scheme.str("accent")) ?? "#5B8DEF"
            let bgHex = Palette.normalizedHex(scheme.str("background")) ?? "#000000"
            ZStack {
                color(bgHex)
                VStack(alignment: .leading, spacing: AppSpacing.xs) {
                    Text("Aa").font(.title2.weight(.semibold)).foregroundStyle(color(scheme.str("foreground")))
                    Capsule().fill(color(scheme.str("muted"))).frame(width: 70, height: 4)
                    HStack(spacing: AppSpacing.sm) {
                        Text("Button").font(.caption2.weight(.medium))
                            .foregroundStyle(color(Palette.labelHex(onAccent: accentHex, background: bgHex)))
                            .padding(.horizontal, AppSpacing.md).padding(.vertical, AppSpacing.hairline)
                            .background(color(accentHex), in: Capsule())
                        Circle().fill(color(scheme.str("warning"))).frame(width: 8, height: 8)
                        Circle().fill(color(scheme.str("danger"))).frame(width: 8, height: 8)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.horizontal, AppSpacing.xl)
            }
        }
    }
}

// MARK: Colour row

private struct ColorRow: View {
    let label: String
    @Binding var hex: String
    @State private var text = ""
    @State private var invalid = false

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.hairline) {
            HStack {
                Text(label)
                Spacer()
                ColorPicker(label, selection: Binding(get: { color(hex) }, set: { hex = hexString($0) }), supportsOpacity: false)
                    .labelsHidden()
                TextField("", text: $text)
                    .font(.body.monospaced())
                    .frame(width: 90)
                    .onSubmit(commit)
                    .accessibilityLabel("\(label) hex")
            }
            if invalid {
                Text("Not a valid color. Use #RGB or #RRGGBB.").font(AppFont.meta).foregroundStyle(.red)
            }
        }
        .onAppear { text = hex }
        .onChange(of: hex) { _, new in
            if Palette.normalizedHex(text) != new { text = new }
            invalid = false
        }
        .onChange(of: text) { _, new in
            if let h = Palette.normalizedHex(new) {
                invalid = false
                if h != hex { hex = h }
            } else {
                invalid = true
            }
        }
    }

    private func commit() {
        if let h = Palette.normalizedHex(text) { text = h }
    }
}

// MARK: Pane

struct AppearancePane: View {
    @EnvironmentObject var model: AppModel
    @State private var draft = SchemeDraft()
    @State private var selected = ""
    @State private var pendingActive: String?
    @State private var describe = ""
    @State private var busy = false
    @State private var error = ""
    @State private var confirmDelete = false

    private var schemes: [JSON] { model.settings.list("schemes") }
    private var active: String { pendingActive ?? model.settings.str("active_scheme") }
    private var saved: JSON? { schemes.first { $0.str("name") == selected } }
    private var savedDraft: SchemeDraft? { saved.map { SchemeDraft($0) } }
    private var nameIsBuiltin: Bool { schemes.contains { $0.bool("builtin") && $0.str("name") == draft.name.trimmingCharacters(in: .whitespaces) } }
    private var editingBuiltin: Bool { saved?.bool("builtin") ?? false }
    private var colorsValid: Bool { [draft.background, draft.foreground, draft.accent, draft.warning, draft.danger, draft.muted].allSatisfy { Palette.normalizedHex($0) != nil } }
    private var unchanged: Bool { savedDraft == draft }
    private var canSave: Bool { !draft.name.trimmingCharacters(in: .whitespaces).isEmpty && !nameIsBuiltin && colorsValid }

    private var zoomFooter: String {
        model.caption(keys: "⌘+ and ⌘− work anywhere in the app; ⌘0 goes back to 100%.",
                      "Makes text and icons bigger or smaller. The Reset button goes back to 100%.")
    }

    var body: some View {
        Form {
            Section {
                HStack(spacing: AppSpacing.lg) {
                    Button { model.zoomOut() } label: { Image(systemName: "minus") }
                        .disabled(!Zoom.canZoomOut(model.zoom)).help(model.tip("Make text and icons smaller", literal: "⌘−"))
                    Text(Zoom.percentText(model.zoom)).monospacedDigit().frame(minWidth: 48)
                    Button { model.zoomIn() } label: { Image(systemName: "plus") }
                        .disabled(!Zoom.canZoomIn(model.zoom)).help(model.tip("Make text and icons bigger", literal: "⌘+"))
                    Spacer()
                    Button("Reset to 100%") { model.resetZoom() }.disabled(model.zoom == Zoom.standard)
                }
            } header: { Text("Zoom") } footer: {
                Text(zoomFooter)
            }

            Section {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 140), spacing: AppSpacing.xl)], spacing: AppSpacing.xl) {
                    ForEach(schemes.indices, id: \.self) { i in
                        let s = schemes[i]
                        SchemeCard(scheme: s, isActive: active == s.str("name")) { choose(s) }
                    }
                }
                .padding(.vertical, AppSpacing.xs)
                HStack {
                    Button("Use System") { choose(schemes.first { $0.str("name") == "system" }) }
                        .disabled(active == "system")
                    Spacer()
                }
                ErrorLine(text: error)
            } header: { Text("Color scheme") } footer: {
                Text("The scheme colors the window and the terminal. System follows the macOS appearance.")
            }

            Section {
                TextField("Name", text: $draft.name)
                if nameIsBuiltin {
                    Label("That name belongs to a built-in scheme. Choose another name.", systemImage: "exclamationmark.triangle.fill")
                        .font(AppFont.meta).foregroundStyle(.orange)
                }
                ColorRow(label: "Background", hex: $draft.background)
                ColorRow(label: "Text", hex: $draft.foreground)
                ColorRow(label: "Accent", hex: $draft.accent)
                ColorRow(label: "Warning", hex: $draft.warning)
                ColorRow(label: "Danger", hex: $draft.danger)
                ColorRow(label: "Muted", hex: $draft.muted)
                preview
                if colorsValid { badges }
                HStack {
                    Button("Revert") { if let d = savedDraft { draft = d } }.disabled(unchanged)
                    Button(editingBuiltin ? "Save as New Scheme" : "Save") { Task { await save() } }
                        .disabled(!canSave)
                    Spacer()
                    if let saved, !saved.bool("builtin") {
                        Button("Delete…", role: .destructive) { confirmDelete = true }
                    }
                }
                HStack {
                    TextField("Describe a look, e.g. warm dusk", text: $describe)
                    if busy { ProgressView().controlSize(.small) }
                    Button("Generate") { Task { await generate() } }.disabled(describe.isEmpty || busy)
                }
            } header: { Text("Customize") } footer: {
                Text("Built-in schemes keep their colors. Change the name to save a copy.")
            }
        }
        .formStyle(.grouped)
        .onAppear { select(model.settings.str("active_scheme")) }
        .onChange(of: schemes.map { $0.str("name") + $0.str("accent") + $0.str("background") } + [model.settings.str("active_scheme")]) { _, _ in
            pendingActive = nil
            if saved == nil { select(model.settings.str("active_scheme")) }
        }
        .confirmationDialog("Delete \"\(selected)\"?", isPresented: $confirmDelete) {
            Button("Delete", role: .destructive) { Task { await delete() } }
        } message: {
            Text(selected == model.settings.str("active_scheme") ? "This scheme is active. Guild will switch back to System." : "This cannot be undone.")
        }
    }

    // MARK: Views

    private var preview: some View {
        let label = color(draft.labelHex)
        return HStack(spacing: AppSpacing.xl) {
            Text("Sample text").foregroundStyle(color(draft.foreground))
            Text("muted").foregroundStyle(color(draft.muted))
            Text("Button").font(AppFont.label).foregroundStyle(label)
                .padding(.horizontal, AppSpacing.lg).padding(.vertical, 3).background(color(draft.accent), in: Capsule())
            Circle().fill(color(draft.warning)).frame(width: 10, height: 10)
            Circle().fill(color(draft.danger)).frame(width: 10, height: 10)
            Spacer()
        }
        .padding(AppSpacing.lg)
        .background(color(draft.background), in: RoundedRectangle(cornerRadius: AppRadius.field))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.field).strokeBorder(Color(nsColor: .separatorColor)))
        .accessibilityHidden(true)
    }

    private var badges: some View {
        let text = Palette.contrast(draft.foreground, draft.background)
        let button = Palette.contrast(draft.labelHex, draft.accent)
        return HStack(spacing: AppSpacing.md) {
            badge("Text", text)
            Text("·").foregroundStyle(.secondary)
            badge("Button text", button)
        }
        .font(AppFont.body)
    }

    private func badge(_ title: String, _ ratio: Double) -> some View {
        let grade = Palette.grade(ratio)
        let tint: Color = grade == "AAA" || grade == "AA" ? .green : (grade == "Large text" ? .orange : .red)
        return Text(String(format: "%@ %.1f:1 · %@", title, ratio, grade)).foregroundStyle(tint)
    }

    // MARK: Actions

    private func select(_ name: String) {
        selected = name
        if let j = schemes.first(where: { $0.str("name") == name }) { draft = SchemeDraft(j) }
    }

    private func choose(_ scheme: JSON?) {
        guard let scheme else { return }
        let name = scheme.str("name")
        error = ""
        select(name)
        pendingActive = name
        Task {
            let e = await saveSettings(model, [("active_scheme", name)])
            if !e.isEmpty {
                error = e
                pendingActive = nil
            }
        }
    }

    private func save() async {
        error = ""
        var d = draft
        d.name = d.name.trimmingCharacters(in: .whitespaces)
        do {
            _ = try await model.postJSON("/v1/schemes", d.json)
            await model.reloadSettings()
            selected = d.name
            if let j = schemes.first(where: { $0.str("name") == d.name }) { draft = SchemeDraft(j) }
        } catch { self.error = errorText(error) }
    }

    private func delete() async {
        error = ""
        let name = selected
        do {
            _ = try await model.client.delete("/v1/schemes/" + (name.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? name))
            await model.reloadSettings()
            select(model.settings.str("active_scheme"))
        } catch { self.error = errorText(error) }
    }

    private func generate() async {
        busy = true; error = ""
        defer { busy = false }
        do {
            let r = try await model.postJSON("/v1/schemes/describe", ["prompt": describe])
            var d = SchemeDraft(r)
            d.builtin = false
            d.name = ""
            draft = d
        } catch { self.error = errorText(error) }
    }
}
