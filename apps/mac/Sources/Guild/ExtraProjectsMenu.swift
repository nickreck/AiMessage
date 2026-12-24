import AgentKit
import SwiftUI

/// "Also change": the menu that adds more projects to a request or an errand, after the main one. It reads as a quiet chip;
/// each project is a checkmark item, and a picked project shows in the chip's text.
struct ExtraProjectsMenu: View {
    @Binding var picked: [String]
    let main: String
    let names: [String]
    let titles: [String: String]
    /// Why more projects cannot be picked now (an errand's model that is not Claude); nil when they can.
    var unavailable: String?

    private var choices: [String] { ProjectNames.addable(names, main: main, picked: []) }

    private var label: String {
        picked.isEmpty ? "Also change" : "Also change: " + ProjectNames.joined(picked, titles: titles)
    }

    var body: some View {
        if !choices.isEmpty {
            PickerChip(text: label, symbol: "plus.square.on.square", help: unavailable ?? "Change more than one project in the same request") {
                ForEach(choices, id: \.self) { name in
                    Toggle(ProjectNames.title(name, titles: titles), isOn: binding(name))
                }
            }
            .disabled(unavailable != nil)
        }
    }

    private func binding(_ name: String) -> Binding<Bool> {
        Binding(get: { picked.contains(name) },
                set: { on in picked = on ? picked + [name] : picked.filter { $0 != name } })
    }
}
