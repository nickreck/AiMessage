import AgentKit
import AppKit
import SwiftUI

/// Settings > Projects: the folders you build in. Add one (with a name you will recognise), rename it, or remove it.
/// Removing a project does not delete its folder or its requests.
struct ProjectsPane: View {
    @EnvironmentObject var model: AppModel
    @State private var repos: [(name: String, path: String)] = []
    /// Each project's deploy workflow by project name; empty when it names none.
    @State private var deployWorkflows: [String: String] = [:]
    @State private var error = ""
    @State private var busy = false
    @State private var loaded = false
    /// The project being renamed, and what is typed so far.
    @State private var renaming: String?
    @State private var renameText = ""
    @FocusState private var renameFocused: Bool
    /// The project whose deploy workflow is being edited, and what is typed so far.
    @State private var deploying: String?
    @State private var deployText = ""
    @FocusState private var deployFocused: Bool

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
        if deploying == p.name {
            deployRow(p)
        } else if renaming == p.name {
            HStack(spacing: AppSpacing.xl) {
                IconTile(symbol: "folder", size: 32)
                VStack(alignment: .leading, spacing: 2) {
                    TextField("Project name", text: $renameText, prompt: Text(p.name))
                        .textFieldStyle(.roundedBorder)
                        .focused($renameFocused)
                        .onSubmit { Task { await saveRename(p.name) } }
                        .onExitCommand { renaming = nil }
                        .accessibilityLabel("Project name")
                    Text(model.caption("Leave it empty to show \(p.name).", keys: "Return saves, Esc cancels."))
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
                    Text(deployNote(p.name)).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                }
                Spacer(minLength: AppSpacing.md)
                Button { startDeploy(p) } label: { Image(systemName: "shippingbox") }
                    .buttonStyle(.borderless).help("Set the deploy workflow for this project").accessibilityLabel("Set the deploy workflow for \(p.title)")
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

    /// The project's editing row for its deploy workflow: the GitHub Actions workflow whose runs say a fix is live.
    private func deployRow(_ p: ProjectSummary) -> some View {
        HStack(spacing: AppSpacing.xl) {
            IconTile(symbol: "shippingbox", size: 32)
            VStack(alignment: .leading, spacing: 2) {
                TextField("Deploy workflow, such as cloud-deploy.yml", text: $deployText)
                    .textFieldStyle(.roundedBorder)
                    .focused($deployFocused)
                    .onSubmit { Task { await saveDeploy(p.name) } }
                    .onExitCommand { deploying = nil }
                    .accessibilityLabel("Deploy workflow")
                Text("Bugs marked Deployment count as fixed only after this GitHub Actions workflow succeeds. Leave it empty to mark those fixes deployed by hand.")
                    .font(AppFont.meta).foregroundStyle(.secondary)
            }
            Button("Save") { Task { await saveDeploy(p.name) } }
            Button("Cancel") { deploying = nil }.buttonStyle(.borderless)
        }
    }

    /// "Deploy workflow: cloud-deploy.yml", or what happens while the project names none.
    private func deployNote(_ name: String) -> String {
        let workflow = deployWorkflows[name] ?? ""
        return workflow.isEmpty ? "No deploy workflow. Deployment bugs wait until you mark them deployed." : "Deploy workflow: \(workflow)"
    }

    private func startDeploy(_ p: ProjectSummary) {
        deployText = deployWorkflows[p.name] ?? ""
        deploying = p.name
        deployFocused = true
    }

    private func saveDeploy(_ name: String) async {
        guard let body = Projects.deployWorkflowBody(deployText) else {
            error = "A deploy workflow can be at most \(Projects.maxDeployWorkflow) characters."
            return
        }
        error = ""
        do {
            _ = try await model.client.json("PATCH", Projects.deployWorkflowPath(name), body)
            deploying = nil
            await load()
        } catch { self.error = errorText(error) }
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
            apply(r.repos)
            await model.reloadProjects()
        } catch { self.error = "Could not load projects: \(errorText(error))" }
        loaded = true
    }

    /// Takes the daemon's project list: the names and folders, and each project's deploy workflow.
    private func apply(_ list: [JSON]) {
        repos = list.map { ($0.str("name"), $0.str("path")) }
        deployWorkflows = Dictionary(list.map { ($0.str("name"), $0.str("deploy_workflow")) }, uniquingKeysWith: { first, _ in first })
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
            apply(added.repos)
            await model.reloadProjects()
        } catch { self.error = errorText(error) }
    }
}
