import AgentKit
import SwiftUI

/// Remembered choices for the sidebar's start bar.
enum QuickStartMemory {
    static let repoKey = "quickStart.repo"
    static let modelKey = "quickStart.model"
    static let effortKey = "quickStart.effort"
    static let backgroundKey = "quickStart.background"

    /// Records what the new-session wizard just started, so the next wizard and the start bar open on it.
    /// A compare run has two models, so it only remembers the repo.
    static func remember(repo: String, model: String, effort: String, background: Bool, compare: Bool) {
        let d = UserDefaults.standard
        if !repo.isEmpty { d.set(repo, forKey: repoKey) }
        guard !compare else { return }
        d.set(model, forKey: modelKey)
        d.set(effort, forKey: effortKey)
        d.set(background, forKey: backgroundKey)
    }
}

/// One row at the top of the sidebar for starting work: a bolt that opens a prompt popover,
/// the repo and model it will use (remembered between launches), and the full session wizard.
struct StartBar: View {
    @EnvironmentObject var model: AppModel
    @AppStorage(QuickStartMemory.repoKey) private var repo = ""
    @AppStorage(QuickStartMemory.modelKey) private var modelID = ""
    @State private var repos: [String] = []
    @State private var models: [JSON] = []
    @State private var open = false
    @State private var prompt = ""
    @State private var attachments: [DraftAttachment] = []
    @State private var dropTargeted = false
    @State private var extracting = false
    @State private var pasteMonitor = PasteMonitor()
    @State private var busy = false
    @State private var error = ""
    @FocusState private var focused: Bool

    private var chosenModel: JSON? { models.first { $0.str("id") == modelID } }
    private var modelTitle: String { chosenModel.map { ModelChoice.label($0) } ?? (modelID.isEmpty ? "Default" : modelID) }
    private var canStart: Bool {
        !busy && !extracting && !repo.isEmpty && !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        HStack(spacing: AppSpacing.sm) {
            Button { open.toggle() } label: { Image(systemName: "bolt.fill") }
                .buttonStyle(.borderedProminent)
                .controlSize(.small)
                .help(model.tip("Quick task: describe a problem, attach screenshots, and an agent solves it in the background", "quick"))
                .accessibilityLabel("Quick task")
                .popover(isPresented: $open, arrowEdge: .bottom) { promptPanel }
            Menu {
                Picker("Repository", selection: $repo) {
                    if !repo.isEmpty && !repos.contains(repo) { Text(repo).tag(repo) }
                    ForEach(repos, id: \.self) { Text($0).tag($0) }
                }
                .pickerStyle(.inline)
            } label: { Text(repo.isEmpty ? "Repo" : repo).lineLimit(1).truncationMode(.middle) }
                .menuStyle(.button).controlSize(.small)
                .help("Repository for quick start")
            Menu {
                Picker("Model", selection: $modelID) {
                    Text("Default").tag("")
                    if !modelID.isEmpty && chosenModel == nil { Text(modelID).tag(modelID) }
                    ForEach(Array(ModelChoice.ordered(models).enumerated()), id: \.offset) { _, m in
                        Text("\(ModelChoice.toolName(m.str("tool"))) · \(ModelChoice.label(m))").tag(m.str("id"))
                    }
                }
                .pickerStyle(.inline)
            } label: { Text(modelTitle).lineLimit(1).truncationMode(.tail) }
                .menuStyle(.button).controlSize(.small)
                .help("Model for quick start")
            Menu {
                Button("New Session…") { model.present(.newSession(background: false, compare: false)) }
                Button("Compare Claude and Grok…") { model.present(.newSession(background: false, compare: true)) }
                Divider()
                Button("Plan Work…") { model.present(.newWork) }
            } label: { Image(systemName: "plus") }
                primaryAction: { model.present(.newSession(background: false, compare: false)) }
                .menuStyle(.button).menuIndicator(.hidden).controlSize(.small)
                .fixedSize()
                .help(model.tip("New session…", "new"))
                .accessibilityLabel("New session")
        }
        .padding(.horizontal, AppSpacing.md)
        .padding(.vertical, AppSpacing.md)
        .task { await load() }
        .onChange(of: model.quickRequest) { _, _ in open = true }
        .onChange(of: open) { _, on in
            KeyGate.textPopoverOpen = on
            if on { error = ""; Task { await load() } }
        }
        .onDisappear { KeyGate.textPopoverOpen = false }
    }

    private var promptPanel: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Quick task").font(AppFont.section)
            if !attachments.isEmpty {
                AttachmentStrip(items: attachments) { a in attachments.removeAll { $0.id == a.id } }
            }
            TextField("What is the problem?", text: $prompt, axis: .vertical)
                .lineLimit(3...8)
                .textFieldStyle(.roundedBorder)
                .focused($focused)
                .onSubmit { Task { await start() } }
            HStack(spacing: AppSpacing.md) {
                Button { add(DraftAttachment.choose()) } label: { Image(systemName: "paperclip") }
                    .buttonStyle(IconButtonStyle(tint: .secondary))
                    .help("Attach screenshots, logs or a screen recording")
                    .accessibilityLabel("Attach files")
                Text("Paste or drop screenshots and recordings")
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                if extracting { ProgressView().controlSize(.small) }
            }
            Text("\(repo.isEmpty ? "Choose a repo" : repo) · \(modelTitle) · runs in the background")
                .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            ErrorLine(text: error)
            HStack {
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                Button("Start") { Task { await start() } }
                    .buttonStyle(KeyButtonStyle(key: "⏎", prominent: true))
                    .disabled(!canStart)
            }
        }
        .padding(AppSpacing.xl)
        .frame(width: 320)
        .overlay {
            if dropTargeted {
                RoundedRectangle(cornerRadius: ChatMetrics.radius, style: .continuous)
                    .strokeBorder(Color.accentColor, style: StrokeStyle(lineWidth: 2, dash: [6]))
            }
        }
        .onDrop(of: [.fileURL, .image], isTargeted: $dropTargeted) { providers in
            DraftAttachment.load(providers) { add($0) }
            return true
        }
        .onAppear { pasteMonitor.start { add($0) } }
        .onDisappear { pasteMonitor.stop() }
        // The popover's window is not always key, which leaves typing going to the main window.
        .background(WindowAccessor { w in
            guard let w else { return }
            if !w.isKeyWindow { w.makeKey() }
            focused = true
        })
    }

    /// Adds files to the task. A screen recording also brings still frames of itself.
    private func add(_ more: [DraftAttachment]) {
        guard !more.isEmpty else { return }
        extracting = true
        Task {
            let expanded = await VideoStills.expanded(more)
            attachments.append(contentsOf: expanded)
            extracting = false
            focused = true
        }
    }

    private func load() async {
        if let r = try? await model.getJSON("/v1/repos") {
            repos = r.list("repos").map { $0.str("name") }.filter { !$0.isEmpty }
            if repo.isEmpty || !repos.contains(repo) { repo = repos.contains(r.str("active")) ? r.str("active") : (repos.first ?? "") }
        }
        if let list = try? await model.getJSON("/v1/models").list("models") { models = list }
    }

    private func start() async {
        guard canStart else { return }
        busy = true
        error = ""
        defer { busy = false }
        let tool = chosenModel?.str("tool") ?? Compare.modelTool(modelID)
        let outcome = await model.create(
            repo: repo, model: modelID, tool: tool.isEmpty ? "auto" : tool, name: "", prompt: prompt,
            background: true, compare: false, role: "quick", attachments: attachments)
        switch outcome {
        case .started:
            prompt = ""
            attachments = []
            open = false
        case .conflicts(let list): error = list.joined(separator: "\n")
        case .budgetWarning(let text): error = text
        case .failed(let text): error = text
        }
    }
}
