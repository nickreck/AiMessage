import AgentKit
import SwiftUI

/// Mend a PR asked for from the app menu or the palette: the start bar on screen takes it and opens its panel.
@MainActor
final class MendRequest: ObservableObject {
    static let shared = MendRequest()
    @Published var pending = PendingRequest()
}

extension AppModel {
    /// Mend a PR: brings up the work page and asks its start bar to open the panel, like Quick errand.
    func openMend() {
        showPage()
        let token = MendRequest.shared.pending.request()
        Task {
            try? await Task.sleep(for: .seconds(1))
            MendRequest.shared.pending.expire(token)
        }
    }
}

/// The Mend a PR panel: pick a project, one of its open pull requests, what to fix and a model. An agent then works on
/// the PR's own branch in the background, fixing failing CI and/or review comments and resolving the threads it fixed.
struct MendPanel: View {
    @EnvironmentObject var model: AppModel
    /// Called once the run has started.
    let close: () -> Void
    @AppStorage(QuickStartMemory.repoKey) private var repo = ""
    @AppStorage(QuickStartMemory.modelKey) private var modelID = ""
    @State private var repos: [String] = []
    @State private var models: [JSON] = []
    @State private var prs: [MendPR] = []
    @State private var loading = false
    @State private var loadError = ""
    @State private var query = ""
    @State private var picked: MendPR?
    @State private var fix: MendFix = .both
    @State private var note = ""
    @State private var busy = false
    @State private var error = ""

    private var chosenModel: JSON? { models.first { $0.str("id") == modelID } }
    private var shown: [MendPR] { prs.filter { $0.matches(query) } }
    private var canStart: Bool { !busy && !repo.isEmpty && picked != nil }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Mend a PR").font(AppFont.section)
            Text("An agent fixes failing checks or review comments on the pull request's own branch.")
                .font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            ProjectModelPickers(repo: $repo, modelID: $modelID, repos: repos, models: models, purpose: "mending the pull request")
            prList
            if picked != nil {
                Picker("Fix", selection: $fix) {
                    ForEach(MendFix.allCases) { Text($0.label).tag($0) }
                }
                .pickerStyle(.segmented)
                .labelsHidden()
                .help("What the agent fixes")
                TextField("Anything it should know", text: $note, axis: .vertical)
                    .lineLimit(1...4)
                    .textFieldStyle(.roundedBorder)
            }
            Text("Runs in the background")
                .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
            ErrorLine(text: error)
            HStack {
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                Button("Start") { Task { await start() } }
                    .buttonStyle(.borderedProminent)
                    .keyboardShortcut(.defaultAction)
                    .disabled(!canStart)
                    .help(picked == nil ? "Pick a pull request first" : "Start mending the pull request")
            }
        }
        .padding(AppSpacing.xl)
        .zoomedFrame(width: 400)
        .task { await loadChoices() }
        .task(id: repo) { await loadPRs() }
    }

    @ViewBuilder
    private var prList: some View {
        if repo.isEmpty {
            notice("Pick a project to see its pull requests")
        } else if loading {
            HStack(spacing: AppSpacing.sm) {
                ProgressView().controlSize(.small)
                Text("Reading pull requests…").font(AppFont.meta).foregroundStyle(.secondary)
            }
        } else if !loadError.isEmpty {
            ErrorLine(text: "Couldn't read pull requests from GitHub: \(loadError)")
        } else if prs.isEmpty {
            notice("No open pull requests in \(model.projectTitle(repo))")
        } else {
            TextField("Search pull requests", text: $query).textFieldStyle(.roundedBorder)
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 2) {
                    ForEach(shown) { pr in row(pr) }
                    if shown.isEmpty { notice("No pull request matches") }
                }
            }
            .frame(maxHeight: 220)
        }
    }

    private func notice(_ text: String) -> some View {
        Text(text).font(AppFont.meta).foregroundStyle(.secondary).padding(.vertical, AppSpacing.sm)
    }

    private func row(_ pr: MendPR) -> some View {
        let selected = picked?.number == pr.number
        return Button { pick(pr) } label: {
            VStack(alignment: .leading, spacing: 2) {
                Text("#\(pr.number) \(pr.title)").font(AppFont.body).lineLimit(1).truncationMode(.tail)
                Text("\(pr.head) · \(MendPrompt.status(ci: pr.ci, review: pr.review, draft: pr.draft))")
                    .font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
            }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(.horizontal, AppSpacing.md).padding(.vertical, AppSpacing.sm)
            .background(selected ? Color.accentColor.opacity(0.18) : Color.clear,
                        in: RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func pick(_ pr: MendPR) {
        picked = pr
        fix = MendPrompt.defaultFix(ci: pr.ci, review: pr.review)
        error = ""
    }

    private func loadChoices() async {
        do {
            let r = try await model.getJSON("/v1/repos")
            repos = r.list("repos").map { $0.str("name") }.filter { !$0.isEmpty }
            if repo.isEmpty || !repos.contains(repo) { repo = repos.contains(r.str("active")) ? r.str("active") : (repos.first ?? "") }
        } catch { self.error = errorText(error) }
        do { models = try await model.getJSON("/v1/models").list("models") } catch { self.error = errorText(error) }
    }

    private func loadPRs() async {
        picked = nil
        query = ""
        prs = []
        loadError = ""
        guard !repo.isEmpty else { return }
        let asked = repo
        loading = true
        defer { if asked == repo { loading = false } }
        do {
            let path = asked.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? asked
            let r = try await model.getJSON("/v1/repos/\(path)/prs")
            guard asked == repo else { return }
            prs = MendPR.list(r)
            loadError = r.str("error")
        } catch {
            guard asked == repo else { return }
            loadError = errorText(error)
        }
    }

    private func start() async {
        guard canStart, let pr = picked else { return }
        busy = true
        error = ""
        defer { busy = false }
        let tool = chosenModel?.str("tool") ?? Compare.modelTool(modelID)
        let outcome = await model.create(
            repo: repo, model: modelID, tool: tool.isEmpty ? "auto" : tool,
            name: MendPrompt.name(number: pr.number, title: pr.title),
            prompt: MendPrompt.build(number: pr.number, title: pr.title, url: pr.url, head: pr.head, base: pr.base, fix: fix, note: note),
            base: pr.base, branch: pr.head, background: true, compare: false, role: "quick")
        switch outcome {
        case .started:
            note = ""
            picked = nil
            model.toast = "Mending PR #\(pr.number). It is in the work list."
            close()
        case .conflicts(let list): error = list.joined(separator: "\n")
        case .budgetWarning(let text): error = text
        case .failed(let text): error = text
        }
    }
}
