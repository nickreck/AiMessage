import AgentKit
import SwiftUI

/// Starting a commission or an errand on one of the person's own Macs.
struct NewRequestView: View {
    @State private var model: NewRequestModel
    let onSent: () -> Void
    @Environment(\.dismiss) private var dismiss

    init(home: HomeModel, onSent: @escaping () -> Void) {
        _model = State(initialValue: NewRequestModel(home: home))
        self.onSent = onSent
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker("Kind", selection: $model.kind) {
                        Text("Commission").tag(CloudWorkKind.commission)
                        Text("Errand").tag(CloudWorkKind.errand)
                    }
                    .pickerStyle(.segmented)
                    Text(model.kind == .commission ? "A master plans it with you, then builders build it."
                                                   : "One agent starts on it straight away.")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                Section {
                    Picker("Repo", selection: $model.repo) {
                        ForEach(model.repos, id: \.self) { Text($0.slug).tag(Optional($0)) }
                    }
                    Picker("Mac", selection: $model.machineID) {
                        ForEach(model.machines) { Text($0.name.isEmpty ? "Mac" : $0.name).tag($0.machineID) }
                    }
                } footer: {
                    Text("Work starts on one of your own Macs that syncs the repo.")
                }
                Section(model.kind == .commission ? "What should be done?" : "What should the agent do?") {
                    TextField("Describe it in your own words", text: $model.text, axis: .vertical).lineLimit(3...10)
                }
                if let error = model.error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle("New")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Start") { Task { if await model.start() != nil { onSent() } } }
                        .disabled(!model.canStart)
                }
            }
        }
    }
}
