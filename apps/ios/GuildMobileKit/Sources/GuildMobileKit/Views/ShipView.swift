import AgentKit
import SwiftUI

/// The Ship sheet: commit message, pull request title and body, the switches, and Draft with AI.
/// It shows no diff: the changes stay on the Mac.
struct ShipView: View {
    @State private var model: ShipModel
    /// Set by Draft with AI; the drafting runs while the sheet is open, and stops when it closes.
    @State private var draftAsked: UUID?
    @Environment(\.dismiss) private var dismiss

    init(model: ShipModel) { _model = State(initialValue: model) }

    var body: some View {
        NavigationStack {
            Form {
                Section {
                    TextField("Commit message", text: $model.message, axis: .vertical)
                    TextField("Pull request title", text: $model.title)
                    TextField("Pull request body", text: $model.body, axis: .vertical).lineLimit(4...12)
                    Button {
                        draftAsked = UUID()
                    } label: {
                        if model.drafting {
                            HStack { ProgressView(); Text("Drafting…") }
                        } else {
                            Label("Draft with AI", systemImage: "sparkles")
                        }
                    }
                    .disabled(model.drafting || model.shipping)
                } footer: {
                    Text(ShipModel.changesNote)
                }
                Section {
                    Toggle("Commit", isOn: $model.commit)
                    Toggle("Push", isOn: $model.push)
                    Toggle("Open pull request", isOn: $model.openPR)
                    Toggle("As a draft", isOn: $model.draft).disabled(!model.openPR)
                } footer: {
                    if let reason = model.blockedReason { Text(reason) }
                }
                if let error = model.error {
                    Section { Text(error).foregroundStyle(.red) }
                }
            }
            .navigationTitle("Ship")
            .navigationSubtitle(model.name)
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .cancellationAction) { Button("Cancel") { dismiss() } }
                ToolbarItem(placement: .confirmationAction) {
                    Button("Ship") {
                        Task { if await model.ship() { dismiss() } }
                    }
                    .disabled(!model.canShip)
                }
            }
            .task(id: draftAsked) {
                guard draftAsked != nil else { return }
                await model.draftWithAI()
            }
        }
    }
}
