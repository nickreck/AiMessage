import AgentKit
import SwiftUI

/// Memory, as the Mac's search shows it: each record's name and kind, its summary, and who
/// recorded it when. Read-only.
struct MemoryView: View {
    @State private var model: MemoryModel
    @Environment(\.dismiss) private var dismiss

    init(home: HomeModel) { _model = State(initialValue: MemoryModel(home: home)) }

    var body: some View {
        NavigationStack {
            let entries = model.entries
            List(entries) { entry in
                VStack(alignment: .leading, spacing: 2) {
                    HStack(alignment: .firstTextBaseline) {
                        Text(entry.memory.name).font(.body.weight(.semibold))
                        Spacer()
                        Text(entry.memory.label).font(.caption).foregroundStyle(.secondary)
                    }
                    if !entry.memory.summary.isEmpty { Text(entry.memory.summary).font(.subheadline) }
                    Text(model.subtitle(entry)).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                }
                .textSelection(.enabled)
            }
            .overlay {
                if entries.isEmpty {
                    if model.query.trimmingCharacters(in: .whitespaces).isEmpty {
                        ContentUnavailableView("No memory yet", systemImage: "brain",
                                               description: Text("Decisions, lessons and preferences your Macs share for these repos show here."))
                    } else {
                        ContentUnavailableView("No matches.", systemImage: "magnifyingglass")
                    }
                }
            }
            .searchable(text: $model.query, prompt: "Search memory")
            .navigationTitle("Memory")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar { ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } } }
        }
    }
}
