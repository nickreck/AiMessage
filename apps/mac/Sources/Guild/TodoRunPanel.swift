import AgentKit
import SwiftUI

/// The model an errand from a to-do starts with. An empty model leaves it to the daemon.
struct TodoRunChoice {
    var model = ""
    var tool = ""
}

/// Asks which model to use before a to-do is run as an errand.
struct TodoRunPanel: View {
    let todo: JSON
    /// Starts the errand; returns an error text, or "" when it started.
    let start: (TodoRunChoice) async -> String
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @AppStorage(QuickStartMemory.modelKey) private var remembered = ""
    @State private var modelID = ""
    @State private var models: [JSON] = []
    @State private var starting = false
    @State private var error = ""

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Run as errand").font(AppFont.style(.headline))
            Text(todo["title"] as? String ?? "").lineLimit(2).foregroundStyle(.secondary)
            let repo = todo["repo"] as? String ?? ""
            LabeledContent("Project") { Text(repo.isEmpty ? "No project" : repo) }
            LabeledContent("Model") { ModelMenu(modelID: $modelID, models: models, purpose: "this errand") }
            ErrorLine(text: error)
            HStack {
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction).disabled(starting)
                Button {
                    Task {
                        starting = true
                        let tool = models.first { $0.str("id") == modelID }?.str("tool") ?? Compare.modelTool(modelID)
                        error = await start(TodoRunChoice(model: modelID, tool: tool))
                        starting = false
                    }
                } label: {
                    HStack(spacing: AppSpacing.sm) {
                        if starting { ProgressView().controlSize(.small) }
                        Text(starting ? "Starting…" : "Start")
                    }
                }
                .keyboardShortcut(.defaultAction)
                .buttonStyle(.borderedProminent)
                .disabled(starting)
            }
        }
        .padding(AppSpacing.lg)
        .frame(width: 320)
        .task {
            modelID = remembered
            if let m = try? await model.getJSON("/v1/models").list("models") { models = m }
        }
    }
}
