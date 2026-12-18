import AgentKit
import AppKit
import SwiftUI

/// The page a navigation selection shows: Home, Needs you, Projects or History.
struct PageHost: View {
    let page: ShellPage

    var body: some View {
        switch page {
        case .home: HomeView()
        case .needs: NeedsYouPage()
        case .projects: ProjectsPage()
        case .history: HistoryPage()
        }
    }
}

/// A scrolling column, as the request page has.
private struct PageColumn<Content: View>: View {
    @ViewBuilder var content: Content

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 28) { content }
                .padding(AppSpacing.wide)
                .frame(maxWidth: 820, alignment: .topLeading)
                .frame(maxWidth: .infinity, alignment: .top)
        }
    }
}

private struct LaneHeader: View {
    let title: String
    var count = 0
    var trailing: AnyView?

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
            Text(title).font(AppFont.section)
            if count > 0 { Text("\(count)").font(AppFont.meta.monospacedDigit()).foregroundStyle(.secondary) }
            Spacer()
            trailing
        }
    }
}

// MARK: - Home

/// Home is only the place to start something: the new-task box. What is going on lives in the rail, Needs you and History.
struct HomeView: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        if model.loaded && model.status != "Ready" {
            EmptyHome()
        } else {
            StartHere()
        }
    }
}

// MARK: - Decisions

/// Every decision waiting on you, grouped by request, answerable right here with the same cards as the request page.
struct DecisionsLane: View {
    @EnvironmentObject var model: AppModel
    let title: String
    var showsEmpty = true

    private var waiting: [WorkItem] { model.works.filter { !$0.isReadOnly && $0.needsYou > 0 } }
    private var fastWaiting: [FastLaneItem] { model.fastLane.filter { $0.status == "approval" && !$0.exited } }
    private var key: String { waiting.map { "\($0.id)/\($0.needsYou)/\($0.updatedAt)" }.joined(separator: ",") }

    var body: some View {
        if waiting.isEmpty && fastWaiting.isEmpty {
            if showsEmpty {
                VStack(alignment: .leading, spacing: AppSpacing.xl) {
                    LaneHeader(title: title)
                    Text("Nothing needs you right now.").font(AppFont.body).foregroundStyle(.secondary)
                }
            }
        } else {
            VStack(alignment: .leading, spacing: AppSpacing.xl) {
                LaneHeader(title: title, count: model.needsYouCount)
                ForEach(waiting) { w in
                    RequestDecisions(controller: model.workController(for: w.id), work: w)
                }
                ForEach(fastWaiting, id: \.id) { f in
                    HStack {
                        Label(f.name, systemImage: "bolt.fill").font(AppFont.label)
                        Text("needs your approval").font(AppFont.meta).foregroundStyle(.secondary)
                        Spacer()
                        Button("Open") { model.openSession(f.id) }
                    }
                    .padding(AppSpacing.xl)
                    .overviewCardBackground()
                }
            }
            .task(id: key) {
                for w in waiting { await model.workController(for: w.id).refresh() }
            }
        }
    }
}

/// One request's waiting decisions, each answerable inline, under the request's name.
private struct RequestDecisions: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let work: WorkItem

    var body: some View {
        let items = WorkNeeds.items(controller.detail?.openItems ?? [])
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            HStack(alignment: .firstTextBaseline) {
                Text(work.title).font(AppFont.label).lineLimit(1)
                Text(model.projectTitle(work.repo)).font(AppFont.meta).foregroundStyle(.secondary)
                Spacer()
                Button("Open request") { model.openWork(work.id) }.buttonStyle(.borderless).font(AppFont.meta)
            }
            if items.isEmpty {
                // The detail is on its way, or the item changed: one click goes to the request.
                HStack(spacing: AppSpacing.md) {
                    if controller.detail == nil { ProgressView().controlSize(.small) }
                    Text("\(work.needsYou) decision\(work.needsYou == 1 ? "" : "s") waiting for you").font(AppFont.body).foregroundStyle(.secondary)
                }
            }
            ForEach(items, id: \.id) { e in DecisionCard(controller: controller, entry: e) }
        }
        .padding(AppSpacing.xl)
        .frame(maxWidth: .infinity, alignment: .leading)
        .overviewCardBackground()
    }
}

/// Needs you as a page of its own: the same decisions as Home's first lane.
struct NeedsYouPage: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        PageColumn {
            Text("Needs you").font(.title.bold())
            if model.needsYouCount == 0 {
                EmptyState(symbol: "checkmark", title: "You're all caught up",
                           message: "Questions and approvals from your requests show up here.")
            } else {
                DecisionsLane(title: "Decisions and approvals")
            }
        }
    }
}

// MARK: - Projects

/// Projects: the repos you work in, with how many requests are going and delivered and what they cost.
struct ProjectsPage: View {
    @EnvironmentObject var model: AppModel
    @State private var repos: [(name: String, path: String)] = []
    @State private var selected: String?
    @State private var error = ""
    @State private var busy = false
    /// The project being renamed, and what is typed so far.
    @State private var renaming: String?
    @State private var renameText = ""
    @FocusState private var renameFocused: Bool

    private var spend: [String: Double] {
        var out: [String: Double] = [:]
        for w in model.works {
            if let micros = model.workController(for: w.id).detail?.costMicros { out[w.id] = Double(micros) / 1_000_000 }
        }
        return out
    }

    private var projects: [ProjectSummary] { Projects.summarize(repos: repos, works: model.works, spend: spend, titles: model.projectTitles) }

    var body: some View {
        PageColumn {
            HStack(alignment: .firstTextBaseline) {
                Text("Projects").font(.title.bold())
                Spacer()
                if busy { ProgressView().controlSize(.small) }
                Menu("Add a project") {
                    Button("Choose a folder…") { addFolder() }
                    Button("Copy from a web address…") { addFromURL() }
                }
                .menuStyle(.button).fixedSize()
            }
            ErrorLine(text: error)
            if projects.isEmpty {
                EmptyState(symbol: "folder", title: "No projects yet",
                           message: "Add the folder of a project you want built or changed, or copy one from a web address.")
            }
            ForEach(projects) { p in
                VStack(alignment: .leading, spacing: AppSpacing.lg) {
                    header(of: p)
                    if selected == p.name { requests(of: p) }
                }
                .padding(AppSpacing.xl)
                .frame(maxWidth: .infinity, alignment: .leading)
                .overviewCardBackground()
            }
        }
        .task { await load() }
    }

    /// The card's top row: the project's name and counts (click to open), with a pencil to rename it.
    @ViewBuilder
    private func header(of p: ProjectSummary) -> some View {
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
                    Text("Return saves, Esc cancels. Leave it empty to show \(p.name).")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                }
                Button("Save") { Task { await saveRename(p.name) } }
                Button("Cancel") { renaming = nil }.buttonStyle(.borderless)
            }
        } else {
            HStack(spacing: AppSpacing.md) {
                Button { selected = selected == p.name ? nil : p.name } label: {
                    HStack(spacing: AppSpacing.xl) {
                        IconTile(symbol: "folder", size: 32)
                        VStack(alignment: .leading, spacing: 2) {
                            Text(p.title).font(AppFont.label).lineLimit(1)
                            Text(p.line).font(AppFont.meta).foregroundStyle(.secondary)
                        }
                        Spacer()
                    }
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                Button { startRename(p) } label: { Image(systemName: "pencil") }
                    .buttonStyle(.borderless).foregroundStyle(.secondary)
                    .help("Rename this project").accessibilityLabel("Rename \(p.title)")
                Button { selected = selected == p.name ? nil : p.name } label: {
                    Image(systemName: selected == p.name ? "chevron.up" : "chevron.down").foregroundStyle(.tertiary)
                }
                .buttonStyle(.plain).accessibilityLabel(selected == p.name ? "Hide requests" : "Show requests")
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

    @ViewBuilder
    private func requests(of p: ProjectSummary) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Divider()
            if p.requestIDs.isEmpty {
                Text("No requests for this project yet.").font(AppFont.body).foregroundStyle(.secondary).padding(.vertical, AppSpacing.lg)
            }
            ForEach(p.requestIDs, id: \.self) { id in
                if let w = model.workItem(id) {
                    Button { model.openWork(id) } label: {
                        HStack {
                            Text(w.title).lineLimit(1)
                            Spacer()
                            Text(w.phaseWithPause).font(AppFont.meta).foregroundStyle(.secondary)
                        }
                        .padding(.vertical, AppSpacing.md)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    Divider()
                }
            }
            HStack {
                Button("New request in \(p.title)") {
                    UserDefaults.standard.set(p.name, forKey: RequestMemory.projectKey)
                    model.newRequest()
                }
                .buttonStyle(.borderless)
                Button("Rename…") { startRename(p) }.buttonStyle(.borderless)
                if !p.path.isEmpty {
                    Button("Show in Finder") { model.revealInFinder(path: p.path) }.buttonStyle(.borderless)
                }
            }
            .font(AppFont.meta).padding(.top, AppSpacing.md)
        }
    }

    private func load() async {
        do {
            let r = try await RepoSteps.repos(model)
            repos = r.repos.map { ($0.str("name"), $0.str("path")) }
            await model.reloadProjects()
        } catch { self.error = "Could not load projects: \(errorText(error))" }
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
            selected = added.name
        } catch { self.error = errorText(error) }
    }
}

// MARK: - History

/// History: every delivered or closed request, newest first, as the sidebar's short lists cut them off.
struct HistoryPage: View {
    @EnvironmentObject var model: AppModel
    @State private var query = ""

    private var rows: [RequestRow] { RequestGrouping.past(works: model.works, fast: model.fastLane, query: query) }

    var body: some View {
        PageColumn {
            HStack(alignment: .firstTextBaseline) {
                Text("History").font(.title.bold())
                Spacer()
                Button("Past sessions…") { model.present(.history) }
                    .help("Sessions you closed in the Developer view")
            }
            if rows.isEmpty && query.isEmpty {
                EmptyState(symbol: "clock.arrow.circlepath", title: "No past requests yet",
                           message: "Delivered and closed requests collect here.")
            } else {
                SearchField(prompt: "Search past requests", text: $query)
                if rows.isEmpty {
                    Text("No past requests match.").font(AppFont.body).foregroundStyle(.secondary)
                }
            }
            VStack(spacing: 0) {
                ForEach(rows) { row in
                    Button { model.openItem(row.id) } label: {
                        HStack(spacing: AppSpacing.lg) {
                            Image(systemName: row.isFast ? "bolt.fill" : "list.bullet.clipboard").foregroundStyle(.secondary).frame(width: 16)
                            Text(row.title).lineLimit(1)
                            Spacer(minLength: AppSpacing.lg)
                            Text(model.projectTitle(row.project)).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
                            Text(row.stage).font(AppFont.meta).foregroundStyle(.tertiary).lineLimit(1)
                        }
                        .padding(.vertical, AppSpacing.md)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    Divider()
                }
            }
        }
    }
}

/// A search box on the app's input surface.
struct SearchField: View {
    let prompt: String
    @Binding var text: String
    @FocusState private var focused: Bool

    var body: some View {
        HStack(spacing: AppSpacing.md) {
            Image(systemName: "magnifyingglass").foregroundStyle(.secondary).accessibilityHidden(true)
            TextField(prompt, text: $text)
                .textFieldStyle(.plain)
                .focusEffectDisabled()
                .focused($focused)
            if !text.isEmpty {
                Button { text = "" } label: { Image(systemName: "xmark.circle.fill") }
                    .buttonStyle(.plain).foregroundStyle(.tertiary).accessibilityLabel("Clear")
            }
        }
        .font(AppFont.body)
        .padding(.horizontal, AppSpacing.xxl).padding(.vertical, AppSpacing.md)
        .inputSurface(focused: focused)
        .onTapGesture { focused = true }
    }
}
