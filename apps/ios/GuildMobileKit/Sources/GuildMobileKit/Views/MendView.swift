import AgentKit
import SwiftUI

/// Mend a PR, in the Mac's words: a repo and Mac, one of the repo's open pull requests, what to
/// fix and a note.
struct MendView: View {
    @State private var model: MendModel
    let onSent: () -> Void
    @Environment(\.dismiss) private var dismiss

    init(home: HomeModel, pulls: any GitHubPulls, audience: UserAudience, onSent: @escaping () -> Void) {
        _model = State(initialValue: MendModel(home: home, pulls: pulls, audience: audience))
        self.onSent = onSent
    }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    Text("An agent fixes failing checks or review comments on the pull request's own branch.")
                        .font(.footnote).foregroundStyle(.secondary)
                }
                Section {
                    MacChoicePickers(choice: model.choice)
                } footer: {
                    Text("It runs in the background on one of your own Macs that syncs the repo.")
                }
                pullRequests
                if model.picked != nil {
                    Section {
                        Picker("Fix", selection: $model.fix) {
                            ForEach(MendFix.allCases) { Text($0.label).tag($0) }
                        }
                        ModelPicker(options: model.options, selection: $model.model)
                        TextField("Anything it should know", text: $model.note, axis: .vertical).lineLimit(1...4)
                    }
                }
                if let error = model.error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle("Mend a PR")
            .navigationBarTitleDisplayMode(.inline)
            .task(id: model.choice.repo) { await model.load() }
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

    @ViewBuilder private var pullRequests: some View {
        Section("Pull request") {
            if let repo = model.choice.repo {
                if model.loading {
                    HStack {
                        ProgressView()
                        Text("Reading pull requests…").foregroundStyle(.secondary)
                    }
                } else if let error = model.loadError {
                    Text(error).foregroundStyle(.red)
                } else if model.prs.isEmpty {
                    Text("No open pull requests in \(repo.slug)").foregroundStyle(.secondary)
                } else {
                    TextField("Search pull requests", text: $model.query)
                    ForEach(model.shown, content: row)
                    if model.shown.isEmpty { Text("No pull request matches").foregroundStyle(.secondary) }
                }
            } else {
                Text("Pick a repo to see its pull requests").foregroundStyle(.secondary)
            }
        }
    }

    private func row(_ pr: MendPR) -> some View {
        let selected = model.picked?.number == pr.number
        return Button { model.pick(pr) } label: {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text("#\(pr.number) \(pr.title)").lineLimit(2)
                    Text(MendStatus.status(ci: pr.ci, review: pr.review, draft: pr.draft))
                        .font(.footnote).foregroundStyle(.secondary)
                    if model.showsBranch {
                        Text(pr.head).font(.caption).foregroundStyle(.secondary).lineLimit(1).truncationMode(.middle)
                    }
                }
                Spacer()
                if selected { Image(systemName: "checkmark").foregroundStyle(.tint) }
            }
        }
        .foregroundStyle(.primary)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}
