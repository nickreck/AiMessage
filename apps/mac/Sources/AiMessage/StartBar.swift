import AgentKit
import SwiftUI

/// The one New menu, on the page and in the bar: New job, New task, New task in background, Quick task and Compare. Quick task
/// opens a prompt panel under the button (with the project and model it will use, remembered between launches).
struct StartBar: View {
    @EnvironmentObject var model: AppModel
    /// The big button of the page; the bar has just the icon.
    var prominent = false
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
        styled(Menu {
            Button { model.newRequest() } label: { Label("New job…", systemImage: "list.bullet.clipboard") }
            Button { model.newTask() } label: { Label("New task…", systemImage: "square.and.pencil") }
            Button { model.present(.newSession(background: true, compare: false)) } label: {
                Label("New task in background…", systemImage: "square.and.arrow.down")
            }
            Button { open = true } label: { Label("Quick task…", systemImage: "bolt") }
            Button { model.present(.newSession(background: false, compare: true)) } label: {
                Label("Compare Claude and Grok…", systemImage: "square.split.2x1")
            }
        } label: {
            if prominent {
                Label("New", systemImage: "square.and.pencil")
            } else {
                Image(systemName: "square.and.pencil").font(AppFont.system(size: 15)).frame(width: 28, height: 26).contentShape(Rectangle())
            }
        })
        .help(model.tip("New job or task", "new"))
        .accessibilityLabel("New job or task")
        .popover(isPresented: $open, arrowEdge: .bottom) { promptPanel }
        .task { await load() }
        .onAppear { takeQuickRequest() }
        .onChange(of: model.quickPending) { _, _ in takeQuickRequest() }
        .onChange(of: open) { _, on in
            KeyGate.textPopoverOpen = on
            if on { error = ""; Task { await load() } }
        }
        .onDisappear { KeyGate.textPopoverOpen = false }
    }

    /// A bordered menu draws its own accent button; a borderless one drops any background the label brings.
    @ViewBuilder
    private func styled(_ menu: some View) -> some View {
        if prominent {
            menu.menuStyle(.button).buttonStyle(.borderedProminent).controlSize(.large).fixedSize()
        } else {
            menu.menuStyle(.borderlessButton).menuIndicator(.hidden).fixedSize()
        }
    }

    /// Quick task asked for from a key, a menu or the palette: open the panel.
    private func takeQuickRequest() {
        guard model.quickPending else { return }
        model.quickPending = false
        open = true
    }

    private var choices: some View {
        HStack(spacing: AppSpacing.md) {
            Menu {
                Picker("Project", selection: $repo) {
                    if !repo.isEmpty && !repos.contains(repo) { Text(repo).tag(repo) }
                    ForEach(repos, id: \.self) { Text($0).tag($0) }
                }
                .pickerStyle(.inline)
            } label: { Text(repo.isEmpty ? "Project" : repo).lineLimit(1).truncationMode(.middle) }
                .menuStyle(.button).controlSize(.small)
                .help("Project for the quick task")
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
                .help("Model for the quick task")
            Spacer(minLength: 0)
        }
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
            choices
            Text("Runs in the background")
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
        .zoomedFrame(width: 320)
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
