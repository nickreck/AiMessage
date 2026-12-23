import AgentKit
import SwiftUI

/// History, as the Mac's: the closed errands, newest first; each opens read-only, with Reopen.
struct HistoryView: View {
    /// Opens a closed errand on Home.
    let open: (Destination) -> Void
    @State private var model: HistoryModel
    /// The errand being asked about forgetting.
    @State private var forgetting: HistoryEntry?
    @Environment(\.dismiss) private var dismiss

    init(home: HomeModel, audience: UserAudience, open: @escaping (Destination) -> Void) {
        self.open = open
        _model = State(initialValue: HistoryModel(home: home, audience: audience))
    }

    var body: some View {
        NavigationStack {
            let entries = model.entries
            let refusals = model.forgetRefusals()
            List(entries) { entry in
                Button { open(entry.destination) } label: {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(entry.name).font(.body.weight(.medium)).lineLimit(1)
                        Text(model.subtitle(entry)).font(.footnote).foregroundStyle(.secondary).lineLimit(1)
                        if let refusal = refusals[entry.id] { Text(refusal).font(.footnote).foregroundStyle(.red) }
                    }
                }
                .foregroundStyle(.primary)
                .swipeActions {
                    Button("Forget", role: .destructive) { forgetting = entry }
                }
            }
            .safeAreaInset(edge: .bottom) {
                if let error = model.error { Text(error).font(.footnote).foregroundStyle(.red).padding(8) }
            }
            .confirmationDialog(forgetting.map(model.forgetQuestion) ?? "", isPresented: Binding(
                get: { forgetting != nil }, set: { if !$0 { forgetting = nil } }), titleVisibility: .visible) {
                Button("Forget", role: .destructive) {
                    if let entry = forgetting { Task { await model.forget(entry) } }
                    forgetting = nil
                }
                Button("Cancel", role: .cancel) { forgetting = nil }
            } message: {
                Text(HistoryModel.forgetWarning)
            }
            .overlay {
                if entries.isEmpty {
                    if model.query.trimmingCharacters(in: .whitespaces).isEmpty {
                        ContentUnavailableView("No past errands.", systemImage: "clock.arrow.circlepath")
                    } else {
                        ContentUnavailableView.search(text: model.query)
                    }
                }
            }
            .searchable(text: $model.query, prompt: "Search past errands")
            .navigationTitle("History")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
    }
}
