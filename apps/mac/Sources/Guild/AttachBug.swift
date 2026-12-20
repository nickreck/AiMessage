import AgentKit
import SwiftUI

/// Attach bug asked for from the app menu or the palette: the start bar on screen takes it and opens its panel.
@MainActor
final class AttachBugRequest: ObservableObject {
    static let shared = AttachBugRequest()
    @Published var pending = PendingRequest()
}

/// What the Attach bug panel remembers between launches.
enum AttachBugMemory {
    static let repoKey = "attachBug.repo"
}

extension AppModel {
    /// Attach bug: brings up the work page and asks its start bar to open the panel, like Mend a PR.
    func openAttachBug() {
        showPage()
        let token = AttachBugRequest.shared.pending.request()
        Task {
            try? await Task.sleep(for: .seconds(1))
            AttachBugRequest.shared.pending.expire(token)
        }
    }

    /// Files a bug on its own. The daemon answers at once; an assistant then looks for the commission or errand it came
    /// from and rates it, and the result arrives as a `bugs` event. Returns why it failed, or nil.
    func reportBug(description: String, repo: String) async -> String? {
        guard let body = BugRequests.report(description: description, repo: repo) else { return "Describe the bug and pick a project." }
        do {
            _ = try await postJSON(BugRequests.all, body)
            return nil
        } catch {
            return errorText(error)
        }
    }
}

/// The Attach bug panel: describe what went wrong and pick the project. An assistant looks for the commission or errand
/// the bug came from; when none fits, the bug is kept on its own.
struct AttachBugPanel: View {
    @EnvironmentObject var model: AppModel
    /// Called once the bug is saved.
    let close: () -> Void
    @AppStorage(AttachBugMemory.repoKey) private var repo = ""
    @State private var repos: [String] = []
    @State private var text = ""
    @State private var busy = false
    @State private var error = ""
    @FocusState private var focused: Bool

    private var canAttach: Bool {
        !busy && !repo.isEmpty && !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text("Attach bug").font(AppFont.section)
            TextField("What went wrong, and where you saw it", text: $text, axis: .vertical)
                .lineLimit(3...8)
                .textFieldStyle(.roundedBorder)
                .focused($focused)
            RepoMenu(repo: $repo, repos: repos, purpose: "the bug")
            Text("An assistant looks for the commission or errand this came from. If none fits, the bug is kept on its own.")
                .font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
            ErrorLine(text: error)
            HStack {
                if busy { ProgressView().controlSize(.small) }
                Spacer()
                Button("Attach") { Task { await attach() } }
                    .buttonStyle(.borderedProminent)
                    .disabled(!canAttach)
            }
        }
        .padding(AppSpacing.xl)
        .zoomedFrame(width: 320)
        .task { await load() }
        // The popover's window is not always key, which leaves typing going to the main window.
        .background(WindowAccessor { w in
            guard let w else { return }
            if !w.isKeyWindow { w.makeKey() }
            focused = true
        })
    }

    /// Reads the projects. With no remembered choice of its own the panel starts on the project Quick errand used, then on
    /// the active one.
    private func load() async {
        let r: JSON
        do {
            r = try await model.getJSON("/v1/repos")
        } catch {
            if !(error is CancellationError) { self.error = "Couldn't load your projects: " + errorText(error) }
            return
        }
        repos = r.list("repos").map { $0.str("name") }.filter { !$0.isEmpty }
        guard repo.isEmpty || !repos.contains(repo) else { return }
        let quick = UserDefaults.standard.string(forKey: QuickStartMemory.repoKey) ?? ""
        repo = [quick, r.str("active")].first { repos.contains($0) } ?? repos.first ?? ""
    }

    private func attach() async {
        guard canAttach else { return }
        busy = true
        error = ""
        defer { busy = false }
        if let failure = await model.reportBug(description: text, repo: repo) {
            error = failure
            return
        }
        text = ""
        model.toast = "Bug attached. It shows in Bugs once it is sorted."
        close()
    }
}
