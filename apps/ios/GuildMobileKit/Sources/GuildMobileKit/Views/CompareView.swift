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
                modelSections(tool: .claude, title: "Which Claude model?", choice: $model.claude)
                modelSections(tool: .grok, title: "Which Grok model?", choice: $model.grok)
                Section {
                    TextField("Describe it in your own words", text: $model.text, axis: .vertical).lineLimit(3...10)
                } header: {
                    Text("What should they work on?")
                } footer: {
                    Text("Both agents get the same prompt, and both run in the background so you can follow them here.")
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

    /// The questions for one tool: its model, then its effort once a model is chosen.
    @ViewBuilder
    private func modelSections(tool: CloudTool, title: String, choice: Binding<CloudModelChoice>) -> some View {
        Section {
            Picker(title, selection: Binding(get: { choice.wrappedValue.model }, set: { model.pick(model: $0, of: tool) })) {
                Text("The Mac's default").tag("")
                ForEach(model.options.models(of: tool), id: \.id) { Text($0.name.isEmpty ? $0.id : $0.name).tag($0.id) }
            }
        } header: {
            Text(title)
        }
        let efforts = model.options.efforts(for: tool)
        if let chosen = model.options.model(choice.wrappedValue.model), !efforts.isEmpty {
            Section {
                Picker("Effort", selection: choice.effort) {
                    Text("Default").tag("")
                    ForEach(efforts, id: \.self) { Text(MachineOptionsModel.effortLabel($0)).tag($0) }
                }
            } header: {
                Text("\(chosen.name.isEmpty ? chosen.id : chosen.name): how much effort?")
            } footer: {
                Text("More effort means more thinking: better on hard work, slower, and it costs more.")
            }
        }
    }
}
