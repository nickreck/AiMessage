import AgentKit
import SwiftUI

/// The project picker of a commission or a quick errand: every project is a checkmark item, the first one ticked is the
/// main project, and the chip shows them all.
struct ProjectsMenu: View {
    @Binding var picked: [String]
    let names: [String]
    let titles: [String: String]
    /// Why only one project can be picked now (an errand's model that is not Claude); nil when several can.
    var unavailable: String?
    /// The "Add a project" items below the list; nil leaves them out.
    var onAddFolder: (() -> Void)?
    var onAddURL: (() -> Void)?

    private var several: Bool { unavailable == nil }

    private var label: String {
        picked.isEmpty ? "Choose a project" : ProjectNames.joined(picked, titles: titles)
    }

    var body: some View {
        PickerChip(text: label, symbol: "folder", help: unavailable ?? "Choose the projects this changes. The first one is the main project.") {
            ForEach(names, id: \.self) { name in
                Toggle(ProjectNames.title(name, titles: titles), isOn: binding(name))
            }
            if let onAddFolder, let onAddURL {
                if !names.isEmpty { Divider() }
                Button("Add a project…") { onAddFolder() }
                Button("Copy from a web address…") { onAddURL() }
            }
        }
        .onChange(of: several) { _, _ in picked = ProjectPicks.limited(picked, several: several) }
    }

    private func binding(_ name: String) -> Binding<Bool> {
        Binding(get: { picked.contains(name) }, set: { _ in picked = ProjectPicks.toggled(picked, name, several: several) })
    }
}
