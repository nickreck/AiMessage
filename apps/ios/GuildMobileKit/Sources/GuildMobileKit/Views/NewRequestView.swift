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
                if model.kind == .errand { errandChoices }
                Section {
                    TextField("Describe it in your own words", text: $model.text, axis: .vertical).lineLimit(3...10)
                } header: {
                    Text(model.prompt)
                } footer: {
                    if model.kind == .errand { Text("Required: what it should work on in the background.") }
                }
                if model.kind == .errand {
                    Section {
                        TextField("Optional", text: $model.name)
                    } header: {
                        Text("What should the errand be called?")
                    } footer: {
                        Text("Leave it empty and Guild names it from the prompt.")
                    }
                }
                if let error = model.error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle(model.title)
            .navigationBarTitleDisplayMode(.inline)
            .task(id: MacAsk(machineID: model.choice.machineID, repo: model.choice.repo)) { await model.loadOptions() }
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

/// The Mac and repo whose choices are asked for, so a change of either asks again.
struct MacAsk: Equatable {
    let machineID: String
    let repo: CloudRepo?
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

extension NewRequestView {
    /// The Mac's wizard for an errand: branch, model, effort and how it runs.
    @ViewBuilder fileprivate var errandChoices: some View {
        Section {
            OptionsStatus(options: model.options)
            if model.typesBranch {
                TextField(model.newBranch ? "Name of the new branch" : "Branch (the repo's default)", text: $model.branch)
                    .textInputAutocapitalization(.never)
                    .autocorrectionDisabled()
            } else {
                Picker("Branch", selection: $model.branch) {
                    Text("The repo's default").tag("")
                    ForEach(model.options.branches, id: \.self) { Text($0).tag($0) }
                }
            }
            Toggle("Start from scratch on a new branch", isOn: $model.newBranch)
        } header: {
            Text("Which branch should it work on?")
        } footer: {
            Text("A new branch starts off the repo's default branch.")
        }
        Section {
            ModelPicker(options: model.options, selection: Binding(get: { model.model }, set: { model.pick(model: $0) }))
        } header: {
            Text("Which model should it use?")
        }
        let efforts = model.options.efforts(of: model.model)
        if !efforts.isEmpty {
            Section {
                Picker("Effort", selection: $model.effort) {
                    Text("Default").tag("")
                    ForEach(efforts, id: \.self) { Text(MachineOptionsModel.effortLabel($0)).tag($0) }
                }
            } header: {
                Text("\(model.options.model(model.model).map(MachineOptionsModel.label) ?? "The default model"): how much effort?")
            } footer: {
                Text("More effort means more thinking: better on hard work, slower, and it costs more.")
            }
        }
        Section {
            Picker("How should it run?", selection: $model.inChat) {
                Text("Run in the background").tag(true)
                Text("Open it in a terminal on the Mac").tag(false)
            }
        } footer: {
            Text(model.inChat ? "It works on your prompt without opening a terminal, and you can follow it here."
                              : "It opens on the Mac. This phone shows its status only.")
        }
    }
}

/// Says that the Mac's choices are being read, or that the Mac's defaults are used because it gave none.
struct OptionsStatus: View {
    let options: MachineOptionsModel

    var body: some View {
        switch options.state {
        case .loading:
            HStack {
                ProgressView()
                Text("Asking your Mac for its choices…").foregroundStyle(.secondary)
            }
        case .failed(let why):
            Text("\(why) The Mac's defaults are used.").font(.footnote).foregroundStyle(.secondary)
        case .idle, .loaded:
            EmptyView()
        }
    }
}

/// The Mac's models, with its default first.
struct ModelPicker: View {
    let options: MachineOptionsModel
    @Binding var selection: String

    var body: some View {
        Picker("Model", selection: $selection) {
            Text("The Mac's default").tag("")
            ForEach(options.models) { Text(MachineOptionsModel.label($0)).tag($0.id) }
        }
    }
}
