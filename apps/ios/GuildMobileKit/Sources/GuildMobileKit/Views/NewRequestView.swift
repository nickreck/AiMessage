import AgentKit
import SwiftUI

/// Starting a commission or an errand on one of the person's own Macs.
struct NewRequestView: View {
    @State private var model: NewRequestModel
    let onSent: () -> Void
    @Environment(\.dismiss) private var dismiss

    init(kind: CloudWorkKind, home: HomeModel, onSent: @escaping () -> Void) {
        _model = State(initialValue: NewRequestModel(kind: kind, home: home))
        self.onSent = onSent
    }

    var body: some View {
        NavigationStack {
            Form {
                Section { Text(model.explanation).font(.footnote).foregroundStyle(.secondary) }
                Section {
                    MacChoicePickers(choice: model.choice)
                } footer: {
                    Text("Work starts on one of your own Macs that syncs the repo.")
                }
                Section(model.prompt) {
                    TextField("Describe it in your own words", text: $model.text, axis: .vertical).lineLimit(3...10)
                }
                if let error = model.error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle(model.title)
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

/// The New screen as a sheet: which kind it starts.
struct NewRequestSheet: Identifiable {
    let kind: CloudWorkKind
    var id: String { kind.rawValue }
}

/// The repo and Mac pickers of a MacChoice, for a Form section.
struct MacChoicePickers: View {
    @Bindable var choice: MacChoice

    var body: some View {
        Picker("Repo", selection: $choice.repo) {
            ForEach(choice.repos, id: \.self) { Text($0.slug).tag(Optional($0)) }
        }
        Picker("Mac", selection: $choice.machineID) {
            ForEach(choice.machines) { Text($0.name.isEmpty ? "Mac" : $0.name).tag($0.machineID) }
        }
    }
}
