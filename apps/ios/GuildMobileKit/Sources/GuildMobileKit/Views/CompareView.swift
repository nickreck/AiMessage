import AgentKit
import SwiftUI

/// Compare Claude and Grok, in the Mac's words: one prompt for both agents, in a repo and on a Mac, from a branch.
struct CompareView: View {
    @State private var model: CompareModel
    /// Called with the Claude errand to open once both started, or nil when the sheet is only dismissed.
    let onDone: (Destination?) -> Void

    init(home: HomeModel, onDone: @escaping (Destination?) -> Void) {
        _model = State(initialValue: CompareModel(home: home))
        self.onDone = onDone
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Text("Claude and Grok each work on the same prompt, on a branch of their own, so you can compare what they did.")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                Section {
                    MacChoicePickers(choice: model.choice)
                } footer: {
                    Text("Both start on one of your own Macs that syncs the repo.")
                }
                Section {
                    OptionsStatus(options: model.options)
                    if model.options.branches.isEmpty {
                        TextField("Branch (the repo's default)", text: $model.branch)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    } else {
                        Picker("Branch", selection: $model.branch) {
                            Text("The repo's default").tag("")
                            ForEach(model.options.branches, id: \.self) { Text($0).tag($0) }
                        }
                    }
                } header: {
                    Text("Which branch should they start from?")
                }
                Section {
                    TextField("Describe it in your own words", text: $model.text, axis: .vertical).lineLimit(3...10)
                } header: {
                    Text("What should they work on?")
                } footer: {
                    Text("Both agents get the same prompt. Each agent uses its default model, and both run in the background so you can follow them here.")
                }
                Section("What should the pair be called?") {
                    TextField("Optional", text: $model.name)
                }
                if let error = model.error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle("Compare Claude and Grok")
            .navigationBarTitleDisplayMode(.inline)
            .task(id: MacAsk(machineID: model.choice.machineID, repo: model.choice.repo)) { await model.loadOptions() }
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { onDone(nil) } }
                ToolbarItem(placement: .confirmationAction) {
                    if model.busy {
                        ProgressView()
                    } else {
                        Button("Start") { Task { if let destination = await model.start() { onDone(destination) } } }
                            .disabled(!model.canStart)
                    }
                }
            }
        }
    }
}
