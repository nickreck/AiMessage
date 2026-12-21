import AgentKit
import AppKit
import SwiftUI

/// Settings > Projects: the folders you build in. Add one (with a name you will recognise), rename it, or remove it.
/// Removing a project does not delete its folder or its requests.
struct ProjectsPane: View {
    @EnvironmentObject var model: AppModel
    @State private var repos: [(name: String, path: String)] = []
    @State private var error = ""
    @State private var busy = false
    @State private var loaded = false
    /// The project being renamed, and what is typed so far.
    @State private var renaming: String?
    @State private var renameText = ""
    @FocusState private var renameFocused: Bool

    private var projects: [ProjectSummary] {
        Projects.summarize(repos: repos, works: model.works, spend: [:], titles: model.projectTitles)
    }

    var body: some View {
        Form {
            Section {
                if loaded && projects.isEmpty {
                    EmptyState(symbol: "folder", title: "No projects yet",
                               message: "Add the folder of a project you want built or changed, or copy one from a web address.")
                }
                ForEach(projects) { p in row(p) }
                ErrorLine(text: error)
            } header: {
                HStack {
                    Text("Projects")
                    Spacer()
                    if busy { ProgressView().controlSize(.small) }
                    Menu("Add a project") {
                        Button("Choose a folder…") { addFolder() }
                        Button("Copy from a web address…") { addFromURL() }
                    }
                    .menuStyle(.button).fixedSize()
                }
            } footer: {
                Text("Removing a project only takes it out of this list. Its folder and its commissions stay where they are.")
            }
        }
        .formStyle(.grouped)
        .task { await load() }
    }

    @ViewBuilder
    private func row(_ p: ProjectSummary) -> some View {
        if renaming == p.name {
            HStack(spacing: AppSpacing.xl) {
                IconTile(symbol: "folder", size: 32)
                VStack(alignment: .leading, spacing: 2) {
                    TextField("Project name", text: $renameText, prompt: Text(p.name))
                        .textFieldStyle(.roundedBorder)
                        .focused($renameFocused)
                        .onSubmit { Task { await saveRename(p.name) } }
                        .onExitCommand { renaming = nil }
                        .accessibilityLabel("Project name")
                    Text(model.caption(keys: "Return saves, Esc cancels.", "Leave it empty to show \(p.name)."))
                        .font(AppFont.meta).foregroundStyle(.secondary)
                }
                Button("Save") { Task { await saveRename(p.name) } }
                Button("Cancel") { renaming = nil }.buttonStyle(.borderless)
            }
        } else {
            HStack(spacing: AppSpacing.xl) {
                IconTile(symbol: "folder", size: 32)
                VStack(alignment: .leading, spacing: 2) {
                    Text(p.title).font(AppFont.label).lineLimit(1)
                    Text(p.path.isEmpty ? p.line : p.path).font(AppFont.meta).foregroundStyle(.secondary)
                        .lineLimit(1).truncationMode(.middle)
                }
                Spacer(minLength: AppSpacing.md)
                Button { startRename(p) } label: { Image(systemName: "pencil") }
                    .buttonStyle(.borderless).help("Rename this project").accessibilityLabel("Rename \(p.title)")
                if !p.path.isEmpty {
                    Button { model.revealInFinder(path: p.path) } label: { Image(systemName: "folder") }
                        .buttonStyle(.borderless).help("Show in Finder").accessibilityLabel("Show \(p.title) in Finder")
                }
                Button { remove(p) } label: { Image(systemName: "trash") }
                    .buttonStyle(.borderless).help("Remove this project from the list").accessibilityLabel("Remove \(p.title)")
            }
        }
    }

    private func startRename(_ p: ProjectSummary) {
        renameText = p.title
        renaming = p.name
        renameFocused = true
    }

    private func saveRename(_ name: String) async {
        let typed = renameText.trimmingCharacters(in: .whitespacesAndNewlines)
        guard typed.count <= ProjectNames.maxLength else {
            error = "A project name can be at most \(ProjectNames.maxLength) characters."
            return
        }
        error = ""
        do {
            // Typing the repo's own name, or nothing, goes back to showing the name.
            try await model.renameProject(name, to: typed == name ? "" : typed)
            renaming = nil
        } catch { self.error = errorText(error) }
    }

    private func remove(_ p: ProjectSummary) {
        guard confirmAction("Remove \(p.title)?", "It leaves the project list. Its folder and its commissions stay where they are.", "Remove") else { return }
        Task {
            error = ""
            do {
                let path = "/v1/repos/" + (p.name.addingPercentEncoding(withAllowedCharacters: .urlPathAllowed) ?? p.name)
                _ = try await model.client.json("DELETE", path)
                await load()
            } catch { self.error = errorText(error) }
        }
    }

    private func load() async {
        do {
            let r = try await RepoSteps.repos(model)
            repos = r.repos.map { ($0.str("name"), $0.str("path")) }
            await model.reloadProjects()
        } catch { self.error = "Could not load projects: \(errorText(error))" }
        loaded = true
    }

    private func addFolder() {
        guard let path = RepoSteps.chooseFolder(model),
              let title = RepoSteps.askName(suggested: ProjectNames.suggested(from: path)) else { return }
        Task { await add(path: path, title: title) }
    }

    private func addFromURL() {
        guard let url = promptText("Copy a project from the web", "A git address. It is copied into your projects folder.", "Add", placeholder: "https://github.com/owner/repo.git") else { return }
        let trimmed = url.trimmingCharacters(in: .whitespaces)
        guard !trimmed.isEmpty, let title = RepoSteps.askName(suggested: ProjectNames.suggested(from: trimmed)) else { return }
        Task { await add(url: trimmed, title: title) }
    }

    private func add(path: String = "", url: String = "", title: String = "") async {
        busy = true
        error = ""
        defer { busy = false }
        do {
            let added = try await RepoSteps.add(model, path: path, url: url, title: title)
            repos = added.repos.map { ($0.str("name"), $0.str("path")) }
            await model.reloadProjects()
        } catch { self.error = errorText(error) }
    }
}
