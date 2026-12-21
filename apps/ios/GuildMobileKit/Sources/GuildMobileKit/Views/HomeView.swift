import AgentKit
import SwiftUI

/// A page Home opens.
enum Destination: Hashable {
    case commission(String)
    case errand(id: String, name: String, isChat: Bool)

    init(_ started: NewRequestModel.Started) {
        switch started {
        case .commission(let id): self = .commission(id)
        case .errand(let id): self = .errand(id: id, name: "Errand", isChat: true)
        }
    }
}

/// Home: what needs the person first, then the commissions and errands on the Mac.
struct HomeView: View {
    let app: GuildApp
    let home: HomeModel
    @State private var path: [Destination] = []
    @State private var creating = false
    @State private var confirmingForget = false

    var body: some View {
        NavigationStack(path: $path) {
            List {
                if !home.sections.needsYou.isEmpty {
                    Section("Needs you") {
                        ForEach(home.sections.needsYou) { row in
                            switch row {
                            case .commission(let work): commissionLink(work)
                            case .errand(let session): errandLink(session)
                            }
                        }
                    }
                }
                if !home.sections.commissions.isEmpty {
                    Section("Commissions") { ForEach(home.sections.commissions, content: commissionLink) }
                }
                if !home.sections.errands.isEmpty {
                    Section("Errands") { ForEach(home.sections.errands, content: errandLink) }
                }
                if let error = home.error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .overlay {
                if !home.loaded {
                    ProgressView()
                } else if home.sections.isEmpty && home.error == nil {
                    ContentUnavailableView("Nothing running", systemImage: "tray",
                                           description: Text("Start a commission or an errand with New."))
                }
            }
            .safeAreaInset(edge: .top, spacing: 0) { ConnectionBanner(state: home.connection.state) }
            .refreshable { await home.reload() }
            .navigationTitle("Guild")
            .navigationDestination(for: Destination.self, destination: page)
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    Button("New", systemImage: "plus") { creating = true }
                }
                ToolbarItem(placement: .secondaryAction) {
                    Button("Forget this Mac", role: .destructive) { confirmingForget = true }
                }
                ToolbarItem(placement: .secondaryAction) {
                    Button("Sign out of GitHub") { app.signOut() }
                }
            }
            .confirmationDialog("Forget this Mac?", isPresented: $confirmingForget, titleVisibility: .visible) {
                Button("Forget this Mac", role: .destructive) { app.forgetMac() }
            } message: {
                Text("This phone stops following it. To use it again, pair again. Your Mac lists this phone until you revoke it there.")
            }
            .sheet(isPresented: $creating) {
                NewRequestView(connection: home.connection) { started in
                    creating = false
                    path.append(Destination(started))
                }
            }
            .task { await home.reload() }
        }
    }

    private func commissionLink(_ work: WorkItem) -> some View {
        NavigationLink(value: Destination.commission(work.id)) {
            VStack(alignment: .leading, spacing: 2) {
                Text(work.title).font(.body.weight(.medium))
                Text([work.repo, work.phaseWithPause].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(.footnote).foregroundStyle(.secondary)
            }
            .badge(work.isReadOnly ? 0 : work.needsYou)
        }
    }

    private func errandLink(_ session: MobileSession) -> some View {
        NavigationLink(value: Destination.errand(id: session.id, name: session.name, isChat: session.isChat)) {
            VStack(alignment: .leading, spacing: 2) {
                Text(session.name).font(.body.weight(.medium))
                Text([session.repo, session.statusText].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(.footnote).foregroundStyle(session.needsYou ? .orange : .secondary)
            }
        }
    }

    @ViewBuilder private func page(_ destination: Destination) -> some View {
        switch destination {
        case .commission(let id):
            CommissionView(id: id, connection: home.connection)
        case .errand(let id, let name, true):
            ChatView(sessionID: id, name: name, connection: home.connection)
        case .errand(_, let name, false):
            ContentUnavailableView(name, systemImage: "terminal",
                                   description: Text("This errand runs in a terminal. Open it in Guild on your Mac."))
        }
    }
}
