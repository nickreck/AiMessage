import AgentKit
import AppKit
import SwiftUI

// The repo and start-point questions, shared by the new-session wizard and Plan Work so the two
// ask them the same way. The model and effort questions are shared through ModelChoice, ModelPickList
// and EffortPickList (ModelPick.swift).

enum StartChoice {
    /// The "from scratch" row of the start question, and the "no repo" row of the repo question.
    static let none = "@none"
}

/// Which repo should it work in: the daemon's repos, "no repo", and the two ways to add one.
struct RepoStep: View {
    let repos: [JSON]
    var allowNone = true
    @Binding var selection: String?
    var activate: (String) -> Void
    var clone: () -> Void
    var addFolder: () -> Void

    private var ids: [String] { repos.map { $0.str("name") } + (allowNone ? [StartChoice.none] : []) }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            PickList(ids: ids, selection: $selection, activate: activate,
                     search: { id in
                         guard let r = repos.first(where: { $0.str("name") == id }) else { return "no repo" }
                         return r.str("name") + " " + r.str("path")
                     }) { id in
                if let r = repos.first(where: { $0.str("name") == id }) {
                    VStack(alignment: .leading) {
                        Text(r.str("name"))
                        if !r.str("path").isEmpty { Text(r.str("path")).font(AppFont.meta).foregroundStyle(.secondary) }
                    }
                } else {
                    VStack(alignment: .leading) {
                        Text("No repo")
                        Text("A scratch folder, no worktree").font(AppFont.meta).foregroundStyle(.secondary)
                    }
                }
            }
            HStack(spacing: AppSpacing.xxl) {
                Button(action: clone) { Label("Clone a repo from a URL…", systemImage: "arrow.down.circle") }
                    .buttonStyle(.bordered)
                Button(action: addFolder) { Label("Add a repo from this Mac…", systemImage: "folder.badge.plus") }
                    .buttonStyle(.bordered)
            }
        }
    }
}

/// Starting from scratch, or attaching an open pull request.
struct StartStep: View {
    let prs: [JSON]
    @Binding var selection: String?
    var activate: (String) -> Void

    private var ids: [String] { [StartChoice.none] + prs.map { $0.str("number") } }
    private func pr(_ id: String) -> JSON? { prs.first { $0.str("number") == id } }

    var body: some View {
        PickList(ids: ids, selection: $selection, activate: activate,
                 search: { id in id == StartChoice.none ? "scratch new" : (pr(id).map { "#\($0.str("number")) \($0.str("title")) \($0.str("head"))" } ?? id) }) { id in
            if id == StartChoice.none {
                VStack(alignment: .leading) {
                    Text("Start from scratch")
                    Text("A new branch off the repo's default branch").font(AppFont.meta).foregroundStyle(.secondary)
                }
            } else if let pr = pr(id) {
                VStack(alignment: .leading) {
                    Text("#\(pr.str("number")) \(pr.str("title"))")
                    Text(pr.str("head")).font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
        }
    }
}

/// The daemon calls behind the repo and start questions.
@MainActor
enum RepoSteps {
    static func repos(_ model: AppModel) async throws -> (repos: [JSON], active: String) {
        if let fixed = SnapshotFixture.shellProjects { return (fixed, "") }
        let r = try await model.getJSON("/v1/repos")
        return (r.list("repos"), r.str("active"))
    }

    /// Open pull requests of a repo. The daemon fetches origin first, so the list is current.
    static func prs(_ model: AppModel, repo: String) async throws -> [JSON] {
        try await model.getJSON("/v1/repos/\(repo)/prs").list("prs")
    }

    /// Adds a repo from a folder or a clone URL; answers its name and the new list.
    static func add(_ model: AppModel, path: String = "", url: String = "", title: String = "") async throws -> (name: String, repos: [JSON]) {
        var body: JSON = url.isEmpty ? ["path": path] : ["url": url]
        if !title.isEmpty { body["title"] = title }
        let r = try await model.postJSON("/v1/repos", body)
        let list = try await model.getJSON("/v1/repos")
        return (r.str("name"), list.list("repos"))
    }

    /// Asks what to call a project about to be added, prefilled with its folder or repo name. Nil when cancelled;
    /// an emptied box falls back to the suggestion.
    @MainActor
    static func askName(suggested: String) -> String? {
        guard let typed = promptText("Name this project", "Pick a name you will recognise. You can change it later in Settings, under Projects.",
                                     "Add", initial: suggested, placeholder: "Project name") else { return nil }
        let t = typed.trimmingCharacters(in: .whitespacesAndNewlines)
        return String((t.isEmpty ? suggested : t).prefix(ProjectNames.maxLength))
    }

    /// The system folder picker, opened in the repositories folder. Nil when cancelled.
    static func chooseFolder(_ model: AppModel) -> String? {
        let p = NSOpenPanel()
        p.canChooseDirectories = true
        p.canChooseFiles = false
        p.message = "Choose a git repo"
        let reposDir = (model.settings.str("repos_dir") as NSString).expandingTildeInPath
        if !reposDir.isEmpty, FileManager.default.fileExists(atPath: reposDir) { p.directoryURL = URL(fileURLWithPath: reposDir) }
        guard p.runModal() == .OK, let url = p.url else { return nil }
        return url.path
    }
}
