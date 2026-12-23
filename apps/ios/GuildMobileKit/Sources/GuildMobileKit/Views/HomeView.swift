import AgentKit
import SwiftUI

/// A page Home's toolbar opens as a sheet.
enum ToolPage: String, Hashable, Identifiable {
    case todos, search, history, memory, analytics, settings

    var id: String { rawValue }
}

/// Home: the Mac's work page on the phone. Commissions and errands in one list, Needs me first,
/// then one group per repo, then Earlier; a search field and the Mac's filters; and what was
/// sent from this phone, quietly at the bottom.
struct HomeView: View {
    let app: GuildApp
    let home: HomeModel
    @State private var path: [Destination] = []
    @State private var creating: NewRequestSheet?
    @State private var mending = false
    @State private var comparing = false
    @State private var tool: ToolPage?

    var body: some View {
        NavigationStack(path: $path) {
            let list = home.list
            List {
                Section { HomeFilterBar(home: home, list: list) }
                ForEach(list.layout.groups) { group in
                    Section {
                        ForEach(group.entries) { entry in
                            if let destination = home.destination(of: entry) {
                                NavigationLink(value: destination) {
                                    HomeRowView(entry: entry, viewers: home.viewers(of: entry), me: home.me)
                                }
                            }
                        }
                        if group.hidden > 0 {
                            Button("Show more") { home.showMore(group.id) }
                        }
                        if group.kind == .earlier {
                            Button("History", systemImage: "clock.arrow.circlepath") { tool = .history }
                        }
                    } header: {
                        GroupHeader(group: group)
                    }
                }
                if !home.sent.isEmpty {
                    Section("Sent from this phone") { ForEach(home.sent, content: SentRow.init) }
                }
                let problems = home.repoErrors.sorted { $0.key < $1.key }
                if home.error != nil || !problems.isEmpty {
                    Section {
                        if let error = home.error { Text(error).foregroundStyle(.red) }
                        ForEach(problems, id: \.key) { repo, problem in
                            LabeledContent(repo.slug) { Text(problem).foregroundStyle(.red) }
                        }
                    }
                }
            }
            .searchable(text: Binding(get: { home.filters.query }, set: { home.filters.query = $0 }),
                        prompt: "Search commissions and errands")
            .overlay {
                if !home.loaded {
                    ProgressView()
                } else if home.repos.isEmpty {
                    ContentUnavailableView("No repos yet", systemImage: "tray",
                                           description: Text("Turn on Cloud sync for a repo in Guild on your Mac, or add a repo you can see on GitHub."))
                } else if list.total == 0 && home.sent.isEmpty && home.error == nil {
                    ContentUnavailableView("Nothing running", systemImage: "tray",
                                           description: Text("Start a commission or an errand with New."))
                } else if list.layout.isEmpty && list.total > 0 {
                    ContentUnavailableView("Nothing matches", systemImage: "line.3.horizontal.decrease.circle",
                                           description: Text("Try other words, or clear the filters."))
                }
            }
            .safeAreaInset(edge: .top, spacing: 0) { ConnectionBanner(state: home.connection) }
            .refreshable { await home.reload() }
            .navigationTitle("Work")
            .navigationDestination(for: Destination.self, destination: page)
            .onChange(of: path) { _, now in home.look(at: now.last) }
            .onChange(of: app.opening, initial: true) { _, destination in
                guard let destination else { return }
                path = [destination]
                app.opening = nil
            }
            .alert("Hear when Guild needs you", isPresented: Binding(get: { app.push.explaining }, set: { _ in })) {
                Button("Turn on notifications") { Task { await app.push.answerExplanation(allow: true) } }
                Button("Not now", role: .cancel) { Task { await app.push.answerExplanation(allow: false) } }
            } message: {
                Text("Guild can tell you when a plan is ready for your approval, when it has a question for you, when an errand needs your approval and when work is delivered. A notification shows only the title and a few plain words.")
            }
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    Menu("New", systemImage: "plus") {
                        Button("New commission", systemImage: "list.bullet.rectangle") { creating = NewRequestSheet(kind: .commission) }
                        Button("Quick errand", systemImage: "bolt") { creating = NewRequestSheet(kind: .errand) }
                        Button("Compare Claude and Grok", systemImage: "square.split.2x1") { comparing = true }
                        Button("Mend a PR", systemImage: "bandage") { mending = true }
                    }
                    .disabled(home.machines.isEmpty)
                }
                ToolbarItemGroup(placement: .topBarLeading) {
                    Button("To-dos", systemImage: "checklist") { tool = .todos }
                    Button("Search", systemImage: "magnifyingglass") { tool = .search }
                    Button("History", systemImage: "clock.arrow.circlepath") { tool = .history }
                    Button("Memory", systemImage: "brain") { tool = .memory }
                    Button("Analytics", systemImage: "chart.bar") { tool = .analytics }
                    Button("Settings", systemImage: "gearshape") { tool = .settings }
                }
            }
            .sheet(item: $creating) { sheet in
                NewRequestView(kind: sheet.kind, home: home) { creating = nil }
            }
            .sheet(isPresented: $mending) {
                MendView(home: home, pulls: app.pulls, audience: app.settings.audience) { mending = false }
            }
            .sheet(isPresented: $comparing) {
                CompareView(home: home) { destination in
                    comparing = false
                    if let destination { path = [destination] }
                }
            }
            .sheet(item: $tool, content: toolPage)
            .task { await home.reload() }
        }
    }

    @ViewBuilder private func page(_ destination: Destination) -> some View {
        switch app.page(destination, in: home) {
        case .commission(let model): CommissionView(model: model)
        case .errand(let model): ChatView(model: model)
        }
    }

    @ViewBuilder private func toolPage(_ page: ToolPage) -> some View {
        switch page {
        case .todos: TodosView(home: home)
        case .search:
            SearchView(home: home) { destination in
                tool = nil
                path = [destination]
            }
        case .history:
            HistoryView(home: home, audience: app.settings.audience) { destination in
                tool = nil
                path = [destination]
            }
        case .memory: MemoryView(home: home)
        case .analytics:
            AnalyticsView(home: home) { destination in
                tool = nil
                path = [destination]
            }
        case .settings: SettingsView(app: app, home: home)
        }
    }
}

/// A group's heading: Needs me carries its count in an accent capsule, as on the Mac.
private struct GroupHeader: View {
    let group: NavGroup

    var body: some View {
        HStack(spacing: 6) {
            Text(group.title)
            if group.kind == .needsMe {
                Text("\(group.entries.count + group.hidden)")
                    .font(.caption2.weight(.bold)).foregroundStyle(.white)
                    .padding(.horizontal, 6).padding(.vertical, 1)
                    .background(Capsule().fill(Color.accentColor))
            }
        }
    }
}

/// One commission or errand: its ring or status dot, title, what it is and where it stands, when
/// it last changed, the red dot when it needs the person, and who else is looking.
struct HomeRowView: View {
    let entry: NavEntry
    let viewers: [CloudViewer]
    let me: String

    var body: some View {
        HStack(spacing: 12) {
            Group {
                if let request = entry.request {
                    RingView(item: request)
                } else {
                    StatusDotView(status: entry.sessionStatus)
                }
            }
            .frame(width: 30, height: 30)
            VStack(alignment: .leading, spacing: 2) {
                Text(entry.title).font(.body.weight(.medium)).lineLimit(1)
                Text(navLine(entry)).font(.footnote).foregroundStyle(.secondary).lineLimit(2)
            }
            Spacer(minLength: 4)
            VStack(alignment: .trailing, spacing: 4) {
                HStack(spacing: 6) {
                    Text(RequestList.relativeTime(entry.updated)).font(.caption).foregroundStyle(.secondary)
                    if entry.needsAttention {
                        Circle().fill(Color.red).frame(width: 8, height: 8).accessibilityLabel("Needs you")
                    }
                }
                PresenceFaces(viewers: viewers, me: me, size: 20)
            }
        }
        .opacity(entry.isFinished ? 0.55 : 1)
    }
}

/// A commission's circle, as the Mac's request ring: the step's icon and a ring for how far along.
struct RingView: View {
    let item: RequestItem
    private static let line: CGFloat = 3

    var body: some View {
        ZStack {
            Circle().stroke(Color.primary.opacity(0.14), lineWidth: Self.line)
            ring
            Image(systemName: item.mark.symbol).font(.system(size: 11, weight: .semibold))
                .foregroundStyle(item.mark.dimmed ? Color.secondary : Color.primary)
        }
        .padding(2)
        .accessibilityHidden(true)
    }

    @ViewBuilder private var ring: some View {
        switch item.mark.ring {
        case .progress:
            if let progress = item.progress {
                Circle().trim(from: 0, to: max(0.02, progress))
                    .stroke(Color.accentColor, style: StrokeStyle(lineWidth: Self.line, lineCap: .round))
                    .rotationEffect(.degrees(-90))
            }
        case .full(let role):
            Circle().stroke(Color(ring: role), lineWidth: Self.line)
        case .dashed(let role):
            Circle().stroke(Color(ring: role), style: StrokeStyle(lineWidth: Self.line, dash: [3, 3]))
        case .empty:
            EmptyView()
        }
    }
}

/// An errand's status glyph in its tone.
struct StatusDotView: View {
    let status: String

    var body: some View {
        Text(StatusGlyph.symbol(status))
            .foregroundStyle(Color(tone: StatusGlyph.tone(status)))
            .accessibilityLabel(StatusGlyph.words(status))
    }
}

extension Color {
    /// The Mac's tones in system colours: wait orange, good green, bad red.
    init(tone: Tone) {
        switch tone {
        case .good: self = .green
        case .wait: self = .orange
        case .bad: self = .red
        case .quiet: self = .secondary
        }
    }

    init(ring: RingColor) {
        switch ring {
        case .accent: self = .accentColor
        case .wait: self = .orange
        case .good: self = .green
        case .muted: self = .secondary
        }
    }
}

/// The filters over Home, each a menu with how many each choice would list: Show, Kind, Repo and
/// Whose (mine, others, or one person).
private struct HomeFilterBar: View {
    let home: HomeModel
    let list: HomeList

    var body: some View {
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                chip(home.filters.state == .all ? "Show" : home.filters.state.title, on: home.filters.state != .all) {
                    ForEach(NavStateFilter.allCases, id: \.self) { choice in
                        pick(choice.title, list.stateCounts[choice] ?? 0, home.filters.state == choice) { home.filters.state = choice }
                    }
                }
                chip(home.filters.kind == .all ? "Kind" : home.filters.kind.title, on: home.filters.kind != .all) {
                    ForEach(NavKindFilter.allCases, id: \.self) { choice in
                        pick(choice.title, list.kindCounts[choice] ?? 0, home.filters.kind == choice) { home.filters.kind = choice }
                    }
                }
                chip(home.filters.project.isEmpty ? "Repo" : home.filters.project, on: !home.filters.project.isEmpty) {
                    pick("All", nil, home.filters.project.isEmpty) { home.filters.project = "" }
                    ForEach(list.projectCounts, id: \.repo) { project in
                        pick(project.repo, project.count, home.filters.project == project.repo) { home.filters.project = project.repo }
                    }
                }
                chip(whoseTitle, on: home.filters.owner != .all || !home.filters.person.isEmpty) {
                    ForEach(NavOwnerFilter.allCases, id: \.self) { choice in
                        pick(choice.title, list.ownerCounts[choice] ?? 0, home.filters.owner == choice && home.filters.person.isEmpty) {
                            home.filters.owner = choice
                            home.filters.person = ""
                        }
                    }
                    if !list.people.isEmpty {
                        Section("People") {
                            ForEach(list.people, id: \.login) { person in
                                pick(person.login, person.count, NavOwnerFilter.sameLogin(home.filters.person, person.login)) {
                                    home.filters.person = person.login
                                }
                            }
                        }
                    }
                }
            }
        }
        .listRowInsets(EdgeInsets(top: 4, leading: 16, bottom: 4, trailing: 16))
        .listRowBackground(Color.clear)
    }

    private var whoseTitle: String {
        if !home.filters.person.isEmpty { return home.filters.person }
        return home.filters.owner == .all ? "Whose" : home.filters.owner.title
    }

    private func chip(_ title: String, on: Bool, @ViewBuilder _ choices: () -> some View) -> some View {
        Menu {
            choices()
        } label: {
            HStack(spacing: 4) {
                Text(title)
                Image(systemName: "chevron.down").font(.caption2)
            }
            .font(.subheadline.weight(on ? .semibold : .regular))
            .padding(.horizontal, 10).padding(.vertical, 5)
            .background(Capsule().fill(on ? Color.accentColor.opacity(0.18) : Color.secondary.opacity(0.12)))
        }
    }

    private func pick(_ title: String, _ count: Int?, _ chosen: Bool, _ choose: @escaping () -> Void) -> some View {
        Button(action: choose) {
            if chosen {
                Label(count.map { "\(title) (\($0))" } ?? title, systemImage: "checkmark")
            } else {
                Text(count.map { "\(title) (\($0))" } ?? title)
            }
        }
    }
}

/// A command sent from this phone and where it stands.
struct SentRow: View {
    let command: SentCommand

    var body: some View {
        VStack(alignment: .leading, spacing: 2) {
            Text(command.title)
            Text(command.statusText).font(.footnote).foregroundStyle(Self.tone(command.status))
        }
    }

    static func tone(_ status: CloudCommandStatus) -> Color {
        switch status {
        case .pending: return .secondary
        case .done: return .green
        case .rejected, .failed: return .red
        }
    }
}

/// The repos followed: those the person's Macs sync, and those added here, which can be removed.
struct ReposView: View {
    let home: HomeModel
    @State private var typed = ""
    @State private var problem: String?
    @State private var adding = false
    @Environment(\.dismiss) private var dismiss

    var body: some View {
        NavigationStack {
            Form {
                let synced = Set(home.machines.flatMap(\.repos)).sorted()
                if !synced.isEmpty {
                    Section("Synced by your Macs") { ForEach(synced, id: \.self) { Text($0.slug) } }
                }
                if !home.addedRepos.isEmpty {
                    Section("Added here") {
                        ForEach(home.addedRepos, id: \.self) { Text($0.slug) }
                            .onDelete { $0.map { home.addedRepos[$0] }.forEach(home.removeRepo) }
                    }
                }
                Section {
                    TextField("owner/name", text: $typed)
                        .textInputAutocapitalization(.never)
                        .autocorrectionDisabled()
                    if let problem { Text(problem).foregroundStyle(.red) }
                    Button("Add") {
                        adding = true
                        Task {
                            problem = await home.addRepo(typed)
                            if problem == nil { typed = "" }
                            adding = false
                        }
                    }
                    .disabled(adding || typed.trimmingCharacters(in: .whitespaces).isEmpty)
                } header: {
                    Text("Add a repo")
                } footer: {
                    Text("Follow a teammate's repo that none of your Macs syncs. You see what your GitHub account can see.")
                }
            }
            .navigationTitle("Repos")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
    }
}
