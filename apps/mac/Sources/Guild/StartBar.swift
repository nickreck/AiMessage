import AgentKit
import SwiftUI

/// The four ways to start, on the page and in the bar: New commission, Quick errand, Mend a PR and Attach bug. The page
/// shows them as four buttons; the bar, short of room, as one icon menu with the same four items. Quick errand opens a
/// prompt panel, Mend a PR a pull request picker and Attach bug a description field, all under the button, with the
/// project and model they will use remembered between launches.
struct StartBar: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject private var mendRequest = MendRequest.shared
    @ObservedObject private var attachRequest = AttachBugRequest.shared
    /// The page's four buttons; the bar has just the icon menu.
    var prominent = false
    @AppStorage(QuickStartMemory.repoKey) private var repo = ""
    @AppStorage(QuickStartMemory.modelKey) private var modelID = ""
    @State private var repos: [String] = []
    /// The projects picked for the errand; the first is the main one, which `repo` remembers.
    @State private var picks: [String] = []
    @State private var models: [JSON] = []
    @State private var open = false
    @State private var mendOpen = false
    @State private var attachOpen = false
    @State private var prompt = ""
    @State private var attachments: [DraftAttachment] = []
    @State private var dropTargeted = false
    @State private var extracting = false
    @State private var pasteMonitor = PasteMonitor()
    @State private var busy = false
    @State private var error = ""
    @FocusState private var focused: Bool

    private var canStart: Bool {
        !busy && !extracting && !repo.isEmpty && !prompt.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        Group {
            if prominent {
                HStack(spacing: AppSpacing.md) {
                    Button { model.newRequest() } label: { Label("New commission", systemImage: "list.bullet.clipboard") }
                        .buttonStyle(.borderedProminent)
                        .help(model.tip("Plan, build and check a piece of work", "new_job"))
                    Button { open = true } label: { Label("Quick errand", systemImage: "bolt") }
                        .buttonStyle(.bordered)
                        .help(model.tip("One agent on a project, with the model you pick", "quick"))
                        .popover(isPresented: $open, arrowEdge: .bottom) { promptPanel }
                    Button { mendOpen = true } label: { Label("Mend a PR", systemImage: "bandage") }
                        .buttonStyle(.bordered)
                        .help("Fix failing checks or review comments on an open pull request")
                        .popover(isPresented: $mendOpen, arrowEdge: .bottom) { mendPanel }
                    Button { attachOpen = true } label: { Label("Attach bug", systemImage: "ladybug") }
                        .buttonStyle(.bordered)
                        .help("Describe a bug; an assistant looks for the commission or errand it came from")
                        .popover(isPresented: $attachOpen, arrowEdge: .bottom) { attachPanel }
                }
                .controlSize(.large)
                .fixedSize()
            } else {
                Menu {
                    Button { model.newRequest() } label: { Label("New commission…", systemImage: "list.bullet.clipboard") }
                    Button { open = true } label: { Label("Quick errand…", systemImage: "bolt") }
                    Button { mendOpen = true } label: { Label("Mend a PR…", systemImage: "bandage") }
                    Button { attachOpen = true } label: { Label("Attach bug…", systemImage: "ladybug") }
                } label: {
                    Image(systemName: "square.and.pencil").font(AppFont.system(size: 15)).frame(width: 28, height: 26).contentShape(Rectangle())
                }
                .menuStyle(.borderlessButton).menuIndicator(.hidden).fixedSize()
                .help("Start a commission or an errand, mend a PR or attach a bug")
                .accessibilityLabel("Start")
                .popover(isPresented: $open, arrowEdge: .bottom) { promptPanel }
                .background(Color.clear.popover(isPresented: $mendOpen, arrowEdge: .bottom) { mendPanel })
                .background(Color.clear.popover(isPresented: $attachOpen, arrowEdge: .bottom) { attachPanel })
            }
        }
        .task { await load() }
        .onAppear { takeQuickRequest(); takeMendRequest(); takeAttachRequest() }
        .onChange(of: model.quickRequest) { _, _ in takeQuickRequest() }
        .onChange(of: mendRequest.pending) { _, _ in takeMendRequest() }
        .onChange(of: attachRequest.pending) { _, _ in takeAttachRequest() }
        .onChange(of: open) { _, on in
            KeyGate.textPopoverOpen = on || mendOpen || attachOpen
            if on { error = ""; Task { await load() } }
        }
        .onChange(of: mendOpen) { _, on in KeyGate.textPopoverOpen = on || open || attachOpen }
        .onChange(of: attachOpen) { _, on in KeyGate.textPopoverOpen = on || open || mendOpen }
        .onDisappear { KeyGate.textPopoverOpen = false }
    }

    private var mendPanel: some View {
        MendPanel { mendOpen = false }.environmentObject(model)
    }

    private var attachPanel: some View {
        AttachBugPanel { attachOpen = false }.environmentObject(model)
    }

    /// Attach bug asked for from the menu or the palette: open its panel.
    private func takeAttachRequest() {
        if attachRequest.pending.take() { attachOpen = true }
    }

    /// Quick errand asked for from a key, a menu or the palette: open the panel.
    private func takeQuickRequest() {
        if model.quickRequest.take() { open = true }
    }

    /// Mend a PR asked for from the menu or the palette: open its panel.
    private func takeMendRequest() {
        if mendRequest.pending.take() { mendOpen = true }
    }

    private var errandTool: String { models.first { $0.str("id") == modelID }?.str("tool") ?? Compare.modelTool(modelID) }

    private var extraUnavailable: String? {
        ErrandBody.extraProjectsUnavailable(tool: errandTool)
    }

    private var promptPanel: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Quick errand").font(AppFont.section)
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
            HStack(spacing: AppSpacing.md) {
                ProjectsMenu(picked: $picks, names: repos, titles: model.projectTitles, unavailable: extraUnavailable)
                ModelMenu(modelID: $modelID, models: models, purpose: "the quick errand")
                Spacer(minLength: 0)
            }
            .onChange(of: picks) { _, now in repo = now.first ?? "" }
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

    /// Adds files to the errand. A screen recording also brings still frames of itself.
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
            picks = ProjectPicks.kept(picks, in: repos, fallback: repo)
        }
        if let list = try? await model.getJSON("/v1/models").list("models") { models = list }
    }

    private func start() async {
        guard canStart else { return }
        busy = true
        error = ""
        defer { busy = false }
        let tool = errandTool
        let outcome = await model.create(
            repo: repo, model: modelID, tool: tool.isEmpty ? "auto" : tool, name: "", prompt: prompt,
            background: true, compare: false, role: "quick", attachments: attachments,
            extraRepos: extraUnavailable == nil ? Array(picks.dropFirst()) : [])
        switch outcome {
        case .started:
            prompt = ""
            picks = ProjectPicks.limited(picks, several: false)
            attachments = []
            open = false
        case .conflicts(let list): error = list.joined(separator: "\n")
        case .budgetWarning(let text): error = text
        case .failed(let text): error = text
        }
    }
}

/// The project menu Quick errand, Mend a PR and Attach bug share.
struct RepoMenu: View {
    @Binding var repo: String
    let repos: [String]
    /// Finishes the tooltip: "Project for <purpose>".
    let purpose: String

    var body: some View {
        Menu {
            Picker("Project", selection: $repo) {
                if !repo.isEmpty && !repos.contains(repo) { Text(repo).tag(repo) }
                ForEach(repos, id: \.self) { Text($0).tag($0) }
            }
            .pickerStyle(.inline)
        } label: { Text(repo.isEmpty ? "Project" : repo).lineLimit(1).truncationMode(.middle) }
            .menuStyle(.button).controlSize(.small)
            .help("Project for \(purpose)")
    }
}

/// The project and model menus Quick errand and Mend a PR share.
struct ProjectModelPickers: View {
    @Binding var repo: String
    @Binding var modelID: String
    let repos: [String]
    let models: [JSON]
    /// Finishes the tooltips: "Project for <purpose>", "Model for <purpose>".
    let purpose: String

    var body: some View {
        HStack(spacing: AppSpacing.md) {
            RepoMenu(repo: $repo, repos: repos, purpose: purpose)
            ModelMenu(modelID: $modelID, models: models, purpose: purpose)
            Spacer(minLength: 0)
        }
    }
}
