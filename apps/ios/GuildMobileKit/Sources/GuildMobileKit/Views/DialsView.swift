import AgentKit
import SwiftUI

/// "How involved do you want to be?", with the Mac's words. An engineer sees the dials; a domain expert picks a preset or
/// fine-tunes. Without the commission's dials or the Mac's wording it shows where the commission stands and changes nothing.
struct DialsView: View {
    let model: CommissionModel
    /// A domain expert's choice between the preset and the dials; the Mac's rule decides where it opens.
    @State private var choice: JobFormInvolvement.Choice?

    var body: some View {
        if !model.dialsEditable {
            standing
        } else if model.involvementLayout == .dialsOnly {
            dials
        } else {
            Picker("How involved", selection: Binding(get: { choice ?? model.involvementChoice }, set: { choice = $0 })) {
                Text("Preset").tag(JobFormInvolvement.Choice.preset)
                Text("Fine-tune").tag(JobFormInvolvement.Choice.fineTune)
            }
            .pickerStyle(.segmented)
            if (choice ?? model.involvementChoice) == .preset { preset } else { dials }
        }
    }

    private var standing: some View {
        Group {
            LabeledContent("Level", value: model.policy?.name(model.level) ?? "\(model.level) of \(WorkPolicySet.maxLevel)")
            Text(AutonomyExamples.summary(model.level)).font(.footnote).foregroundStyle(.secondary)
        }
    }

    private var preset: some View {
        Group {
            Picker("Preset", selection: Binding(get: { model.level }, set: { level in Task { await model.setInvolvement(level) } })) {
                ForEach(WorkPolicySet.minLevel...WorkPolicySet.maxLevel, id: \.self) { Text(model.policy?.name($0) ?? "") .tag($0) }
            }
            Text(AutonomyExamples.summary(model.level)).font(.footnote).foregroundStyle(.secondary)
        }
        .disabled(model.acting)
    }

    private var dials: some View {
        Group {
            HStack {
                Text(model.dialsCaption).font(.footnote).foregroundStyle(.secondary)
                Spacer()
                if model.dialsAreFineTuned { Button("Reset") { Task { await model.resetDials() } }.font(.footnote) }
            }
            ForEach(model.dialDefinitions) { dial in
                if let value = model.dials?[dial.id] { row(dial, value) }
            }
        }
        .disabled(model.acting)
    }

    private func row(_ dial: WorkDial, _ value: Int) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Stepper(dial.label, value: Binding(get: { value }, set: { new in Task { await model.setDial(dial.id, to: new) } }),
                    in: WorkDials.minValue...WorkDials.maxValue)
            if let position = dial.position(value) {
                Text(position.label).font(.footnote.weight(.semibold))
                Text(position.description).font(.footnote).foregroundStyle(.secondary)
            }
            Text(dial.description).font(.footnote).foregroundStyle(.tertiary)
        }
    }
}
