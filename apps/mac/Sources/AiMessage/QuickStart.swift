import AgentKit
import SwiftUI

/// Remembered choices for the sidebar's Quick Start.
enum QuickStartMemory {
    static let repoKey = "quickStart.repo"
    static let modelKey = "quickStart.model"
}

/// Pick a repo and model, type a prompt, press Return: the session starts in the background.
/// The repo and model are remembered for next time.
struct QuickStartSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @State private var repos: [String] = []
    @State private var models: [JSON] = []
    @State private var repo = UserDefaults.standard.string(forKey: QuickStartMemory.repoKey) ?? ""
    @State private var modelID = UserDefaults.standard.string(forKey: QuickStartMemory.modelKey) ?? ""
    @State private var prompt = ""
    @State private var busy = false
    @State private var error = ""
    @FocusState private var focused: Bool

    private var canStart: Bool {
        !busy && !repo.isEmpty && !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            Text("Quick start").font(AppFont.title)
            HStack(spacing: AppSpacing.lg) {
                Picker("Repo", selection: $repo) {
                    if repo.isEmpty { Text("Choose…").tag("") }
                    if !repo.isEmpty && !repos.contains(repo) { Text(repo).tag(repo) }
                    ForEach(repos, id: \.self) { Text($0).tag($0) }
                }
                Picker("Model", selection: $modelID) {
                    Text("Default").tag("")
                    if !modelID.isEmpty && !models.contains(where: { $0.str("id") == modelID }) {
                        Text(modelID).tag(modelID)
                    }
                    ForEach(Array(ModelChoice.ordered(models).enumerated()), id: \.offset) { _, m in
                        Text("\(ModelChoice.toolName(m.str("tool"))) · \(ModelChoice.label(m))").tag(m.str("id"))
                    }
                }
            }
            TextField("What should it do? Press Return to start in the background.", text: $prompt, axis: .vertical)
                .lineLimit(3...8)
                .textFieldStyle(.roundedBorder)
                .focused($focused)
                .onSubmit { Task { await start() } }
            ErrorLine(text: error)
            HStack {
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                Button("Cancel") { dismiss() }.keyboardShortcut(.cancelAction)
                Button("Start") { Task { await start() } }
                    .buttonStyle(KeyButtonStyle(key: "⏎", prominent: true))
                    .disabled(!canStart)
            }
        }
        .padding(AppSpacing.section)
        .frame(width: 520)
        .task {
            focused = true
            await load()
        }
    }

    private func load() async {
        do {
            let r = try await model.getJSON("/v1/repos")
            repos = r.list("repos").map { $0.str("name") }.filter { !$0.isEmpty }
            if repo.isEmpty || !repos.contains(repo) { repo = repos.contains(r.str("active")) ? r.str("active") : (repos.first ?? "") }
        } catch { self.error = "Could not load repositories: \(errorText(error))" }
        if let list = try? await model.getJSON("/v1/models").list("models") { models = list }
    }

    private func start() async {
        guard canStart else { return }
        busy = true
        error = ""
        defer { busy = false }
        let tool = models.first { $0.str("id") == modelID }?.str("tool") ?? Compare.modelTool(modelID)
        let outcome = await model.create(
            repo: repo, model: modelID, tool: tool.isEmpty ? "auto" : tool, name: "", prompt: prompt,
            background: true, compare: false)
        switch outcome {
        case .started:
            UserDefaults.standard.set(repo, forKey: QuickStartMemory.repoKey)
            UserDefaults.standard.set(modelID, forKey: QuickStartMemory.modelKey)
            dismiss()
        case .conflicts(let list): error = list.joined(separator: "\n")
        case .budgetWarning(let text): error = text
        case .failed(let text): error = text
        }
    }
}
