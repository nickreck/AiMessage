import AgentKit
import SwiftUI

/// The model question, shared by the new-session wizard and Change model: one row per model the
/// daemon knows (Claude first, then Grok), a final "Other…" row for a typed id, and the effort
/// question that follows a pick.
enum ModelChoice {
    static let other = "@other"
    static let defaultEffort = "@default"

    /// Models for one tool (any tool when nil or empty): Claude first, then Grok, then the rest,
    /// keeping the daemon's order within a tool.
    static func ordered(_ models: [JSON], tool: String? = nil) -> [JSON] {
        let rank = { (m: JSON) in ["claude": 0, "grok": 1][m.str("tool")] ?? 2 }
        let kept = models.enumerated().filter { tool == nil || tool!.isEmpty || $0.element.str("tool") == tool }
        return kept.sorted { rank($0.element) != rank($1.element) ? rank($0.element) < rank($1.element) : $0.offset < $1.offset }
            .map(\.element)
    }

    /// The models a role may pick: a planner only Claude's (`WorkRole.modelTool`), anyone else all of them.
    static func forRole(_ role: String, models: [JSON]) -> [JSON] {
        ordered(models, tool: WorkRole.modelTool(role: role))
    }

    static func label(_ m: JSON) -> String { m.str("name").isEmpty ? m.str("id") : m.str("name") }

    static func toolName(_ tool: String) -> String {
        switch tool {
        case "claude": return "Claude"
        case "grok": return "Grok"
        default: return tool
        }
    }

    /// The row to start on: the current model, else the configured default, else the first.
    static func start(_ list: [JSON], prefer: String, configured: String) -> String? {
        for want in [prefer, configured] where !want.isEmpty {
            if list.contains(where: { $0.str("id") == want }) { return want }
        }
        return list.first(where: { $0.bool("default") })?.str("id") ?? list.first?.str("id") ?? other
    }

    /// Efforts a tool offers, as (id, label, detail). Unknown tools get the ones every tool has.
    static func efforts(tool: String) -> [(id: String, label: String, detail: String)] {
        var rows = [
            (defaultEffort, "Default", "The agent picks"),
            ("low", "Low", "Quickest and cheapest; fine for small, clear errands"),
            ("medium", "Medium", "A balance for everyday work"),
            ("high", "High", "Thinks harder; good for tricky changes"),
        ]
        if tool == "claude" {
            rows += [("xhigh", "Extra high", "For hard, multi-step work"),
                     ("max", "Max", "Most thorough; slowest and most expensive")]
        }
        return rows
    }

    static func effortLabel(_ effort: String) -> String {
        effort == "xhigh" ? "extra high" : effort
    }
}

/// Searchable list of models plus "Other…".
struct ModelPickList: View {
    let models: [JSON]
    /// The session's model, or the one last used: marked "current".
    var current: String = ""
    /// The daemon's configured default model: marked "default" (as is any model the daemon flags).
    var configured: String = ""
    @Binding var selection: String?
    var activate: (String) -> Void

    private func mark(_ m: JSON) -> String {
        let id = m.str("id")
        if !current.isEmpty && id == current { return "current" }
        if m.bool("default") || (!configured.isEmpty && id == configured) { return "default" }
        return ""
    }

    private var ids: [String] { models.map { $0.str("id") } + [ModelChoice.other] }

    var body: some View {
        PickList(ids: ids, selection: $selection, activate: activate,
                 search: { id in
                     guard let m = models.first(where: { $0.str("id") == id }) else { return "other type a model id" }
                     return ModelChoice.label(m) + " " + id + " " + m.str("tool")
                 }) { id in
            if let m = models.first(where: { $0.str("id") == id }) {
                HStack {
                    VStack(alignment: .leading) {
                        Text(ModelChoice.label(m))
                        if m.str("id") != ModelChoice.label(m) { Text(m.str("id")).font(AppFont.meta).foregroundStyle(.secondary) }
                    }
                    Spacer()
                    if !mark(m).isEmpty { Text(mark(m)).font(AppFont.meta).foregroundStyle(.secondary) }
                    Text(ModelChoice.toolName(m.str("tool")))
                        .font(AppFont.note).padding(.horizontal, 5).padding(.vertical, 1)
                        .background(.quaternary, in: Capsule())
                }
            } else {
                VStack(alignment: .leading) {
                    Text("Other…")
                    Text("Type a model id").font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
        }
    }
}

/// The typed-model-id field behind "Other…".
struct ModelOtherField: View {
    @Binding var text: String
    var onSubmit: () -> Void
    @FocusState private var focused: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            TextField("claude-sonnet-5-5", text: $text)
                .textFieldStyle(.roundedBorder)
                .focused($focused)
                .onSubmit(onSubmit)
            Text("Claude names run in Claude; grok-* runs in Grok.").font(AppFont.meta).foregroundStyle(.secondary)
        }
        .onAppear { DispatchQueue.main.asyncAfter(deadline: .now() + 0.05) { focused = true } }
    }
}

/// The effort question for one model.
struct EffortPickList: View {
    let tool: String
    @Binding var selection: String?
    var activate: (String) -> Void

    var body: some View {
        let rows = ModelChoice.efforts(tool: tool)
        PickList(ids: rows.map(\.id), selection: $selection, activate: activate) { id in
            if let r = rows.first(where: { $0.id == id }) {
                VStack(alignment: .leading) {
                    Text(r.label)
                    Text(r.detail).font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
        }
    }
}

/// The models the daemon offers. A failed load is kept to be shown, not swallowed.
@MainActor
final class ModelCatalog: ObservableObject {
    @Published private(set) var models: [JSON] = []
    @Published private(set) var error = ""

    func load(from model: AppModel) async {
        do {
            models = try await model.getJSON("/v1/models").list("models")
            error = ""
        } catch {
            self.error = "Couldn't load the models: " + errorText(error)
        }
    }
}

/// A menu to pick the model of an agent; "Default" leaves it to the daemon's settings.
struct ModelMenu: View {
    @Binding var modelID: String
    let models: [JSON]
    /// Finishes the tooltip: "Model for <purpose>".
    let purpose: String

    private var chosenModel: JSON? { models.first { $0.str("id") == modelID } }
    private var title: String { chosenModel.map { ModelChoice.label($0) } ?? (modelID.isEmpty ? "Default" : modelID) }

    var body: some View {
        Menu {
            Picker("Model", selection: $modelID) {
                Text("Default").tag("")
                if !modelID.isEmpty && chosenModel == nil { Text(modelID).tag(modelID) }
                ForEach(Array(ModelChoice.ordered(models).enumerated()), id: \.offset) { _, m in
                    Text("\(ModelChoice.toolName(m.str("tool"))) · \(ModelChoice.label(m))").tag(m.str("id"))
                }
            }
            .pickerStyle(.inline)
        } label: { Text(title).lineLimit(1).truncationMode(.tail) }
            .menuStyle(.button).controlSize(.small)
            .help("Model for \(purpose)")
    }
}
