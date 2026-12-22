import AgentKit
import SwiftUI

/// A page Home opens.
enum Destination: Hashable {
    case commission(repo: CloudRepo, id: String)
    case errand(repo: CloudRepo, id: String)

    init(_ row: HomeRow) {
        switch row.kind {
        case .commission: self = .commission(repo: row.repo, id: row.itemID)
        case .errand: self = .errand(repo: row.repo, id: row.itemID)
        }
    }
}

/// Home: what needs the person first, then the commissions and errands of every repo they follow,
/// and what they sent from here.
struct HomeView: View {
    let app: GuildApp
    let home: HomeModel
    @State private var path: [Destination] = []
    @State private var creating = false
    @State private var managingRepos = false

    var body: some View {
        NavigationStack(path: $path) {
            List {
                if !home.sections.needsYou.isEmpty {
                    Section("Needs you") { ForEach(home.sections.needsYou, content: link) }
                }
                if !home.sections.commissions.isEmpty {
                    Section("Commissions") { ForEach(home.sections.commissions, content: link) }
                }
                if !home.sections.errands.isEmpty {
                    Section("Errands") { ForEach(home.sections.errands, content: link) }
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
            .overlay {
                if !home.loaded {
                    ProgressView()
                } else if home.repos.isEmpty {
                    ContentUnavailableView("No repos yet", systemImage: "tray",
                                           description: Text("Turn on Cloud sync for a repo in Guild on your Mac, or add a repo you can see on GitHub."))
                } else if home.sections.isEmpty && home.sent.isEmpty && home.error == nil {
                    ContentUnavailableView("Nothing running", systemImage: "tray",
                                           description: Text("Start a commission or an errand with New."))
                }
            }
            .safeAreaInset(edge: .top, spacing: 0) { ConnectionBanner(state: home.connection) }
            .refreshable { await home.reload() }
            .navigationTitle("Guild")
            .navigationDestination(for: Destination.self, destination: page)
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    Button("New", systemImage: "plus") { creating = true }
                        .disabled(home.machines.isEmpty)
                }
                ToolbarItem(placement: .secondaryAction) {
                    Button("Repos") { managingRepos = true }
                }
                ToolbarItem(placement: .secondaryAction) {
                    Button("Sign out") { app.signOut() }
                }
            }
            .sheet(isPresented: $creating) {
                NewRequestView(home: home) { creating = false }
            }
            .sheet(isPresented: $managingRepos) { ReposView(home: home) }
            .task { await home.reload() }
        }
    }

    private func link(_ row: HomeRow) -> some View {
        NavigationLink(value: Destination(row)) {
            VStack(alignment: .leading, spacing: 2) {
                Text(row.title).font(.body.weight(.medium))
                Text(row.subtitle).font(.footnote).foregroundStyle(row.needsYou > 0 ? .orange : .secondary)
            }
            .badge(row.kind == .commission ? row.needsYou : 0)
        }
    }

    @ViewBuilder private func page(_ destination: Destination) -> some View {
        switch destination {
        case .commission(let repo, let id): CommissionView(repo: repo, id: id, home: home)
        case .errand(let repo, let id): ChatView(repo: repo, sessionID: id, home: home)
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
