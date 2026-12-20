import AgentKit
import SwiftUI

/// Every bug of every project, grouped by where it was found: linked to nothing, to a commission or to an errand. It
/// reloads whenever a bug changes, so a bug the assistant is still placing moves to its group by itself.
struct BugsSheet: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.dismiss) private var dismiss
    @StateObject private var catalog = ModelCatalog()
    @State private var bugs = BugList()
    @State private var modelID = ""
    @State private var loading = true
    @State private var error = ""

    private var groups: [BugGroup] {
        bugs.groups(commissions: Dictionary(model.works.map { ($0.id, $0.title) }, uniquingKeysWith: { a, _ in a }),
                    errands: Dictionary(model.sessions.map { ($0.id, $0.name) }, uniquingKeysWith: { a, _ in a }))
    }

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            SheetHeader(title: "Bugs", subtitle: bugs.summary)
            ErrorLine(text: error)
            ErrorLine(text: catalog.error)
            if loading {
                ProgressView()
            } else if bugs.isEmpty && error.isEmpty {
                Text("No bug has been attached yet. Use Attach bug on the work page.").foregroundStyle(.secondary)
            }
            ScrollView {
                LazyVStack(alignment: .leading, spacing: AppSpacing.section) {
                    ForEach(groups) { group in section(group) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            HStack {
                Spacer()
                Button("Close") { dismiss() }.keyboardShortcut(.cancelAction)
            }
        }
        .padding(AppSpacing.section)
        .zoomedFrame(width: 680, height: 560)
        .task { await catalog.load(from: model) }
        .task(id: model.bugsRevision) { await load() }
    }

    private func section(_ group: BugGroup) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            HStack(spacing: AppSpacing.md) {
                Text(group.title).font(AppFont.section).lineLimit(1)
                Spacer(minLength: 0)
                switch group.home {
                case .unlinked: EmptyView()
                case .commission(let id):
                    if model.works.contains(where: { $0.id == id }) {
                        Button("Open commission") { dismiss(); model.openWork(id) }.buttonStyle(.borderless)
                    }
                case .errand(let id):
                    if model.session(id) != nil {
                        Button("Open errand") { dismiss(); model.openSession(id) }.buttonStyle(.borderless)
                    }
                }
            }
            ForEach(group.bugs) { bug in
                BugCard(bug: bug, all: bugs, modelID: $modelID, models: catalog.models) { Task { await load() } }
            }
        }
    }

    private func load() async {
        do {
            bugs = BugList(try await model.getJSON(BugRequests.all))
            error = ""
        } catch {
            if !(error is CancellationError) { self.error = "Couldn't read the bugs: " + errorText(error) }
        }
        loading = false
    }
}
