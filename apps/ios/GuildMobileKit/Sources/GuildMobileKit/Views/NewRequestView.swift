import SwiftUI

/// Starting a commission or an errand from the phone.
struct NewRequestView: View {
    @State private var model: NewRequestModel
    let onStarted: (NewRequestModel.Started) -> Void
    @Environment(\.dismiss) private var dismiss

    init(connection: MacConnection, onStarted: @escaping (NewRequestModel.Started) -> Void) {
        _model = State(initialValue: NewRequestModel(connection: connection))
        self.onStarted = onStarted
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Picker("Kind", selection: $model.kind) {
                        ForEach(NewRequestModel.Kind.allCases) { Text($0.title).tag($0) }
                    }
                    .pickerStyle(.segmented)
                    Text(model.kind == .commission ? "A master plans it with you, then builders build it."
                                                   : "One agent starts on it straight away.")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                Section("Project") {
                    Picker("Project", selection: $model.project) {
                        if model.kind == .errand { Text("No project").tag("") }
                        ForEach(model.projects) { Text($0.title).tag($0.name) }
                    }
                }
                Section(model.kind == .commission ? "What should be done?" : "What should the agent do?") {
                    TextField("Describe it in your own words", text: $model.text, axis: .vertical).lineLimit(3...10)
                }
                if let warning = model.warning {
                    Section {
                        Text(warning)
                        Button("Start anyway") { start(confirmed: true) }
                    }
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
                    Button("Start") { start(confirmed: false) }.disabled(!model.canStart)
                }
            }
            .task { await model.load() }
        }
    }

    private func start(confirmed: Bool) {
        Task {
            if let started = await model.start(confirmed: confirmed) { onStarted(started) }
        }
    }
}
