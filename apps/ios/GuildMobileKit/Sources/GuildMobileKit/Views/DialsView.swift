import AgentKit
import SwiftUI

/// The words for one fine-tuning dial: its name, what it controls and what its two ends mean.
struct DialWords: Equatable {
    let title: String
    let help: String
    let loosest: String
    let strictest: String

    /// The words of each dial the person can fine-tune.
    static let all: [String: DialWords] = [
        "discovery": DialWords(title: "Looking into it", help: "How much the master investigates before it plans.",
                               loosest: "A quick look", strictest: "Thorough"),
        "requirements": DialWords(title: "Questions for you", help: "How much the master asks you about what you want.",
                                  loosest: "Rarely", strictest: "Often"),
        "planner_freedom": DialWords(title: "Deciding alone", help: "What the master decides without asking you.",
                                     loosest: "Most things", strictest: "Very little"),
        "plan_detail": DialWords(title: "Plan detail", help: "How much detail the plan gives the builders.",
                                 loosest: "Brief", strictest: "Detailed"),
        "supervision": DialWords(title: "Watching the builders", help: "How closely the master follows the builders' work.",
                                 loosest: "Hands off", strictest: "Close"),
        "consult_rights": DialWords(title: "Builders' questions", help: "What the master may answer alone when a builder or reviewer asks.",
                                    loosest: "Answers alone", strictest: "Asks you first"),
    ]
}

/// "How involved do you want to be?": the preset level, and the fine-tuning dials. As on the Mac, an engineer sees the
/// dials with the preset they start from; a domain expert picks the preset or fine-tunes.
struct DialsView: View {
    let model: CommissionModel
    /// A domain expert's choice between the preset and the dials.
    @State private var fineTuning: Bool?

    var body: some View {
        switch model.involvementLayout {
        case .dialsOnly:
            preset
            dials
        case .presetOrFineTune:
            Picker("How involved", selection: Binding(get: { fineTuning ?? model.dialsAreFineTuned }, set: { fineTuning = $0 })) {
                Text("Preset").tag(false)
                Text("Fine-tune").tag(true)
            }
            .pickerStyle(.segmented)
            if fineTuning ?? model.dialsAreFineTuned { dials } else { preset }
        }
    }

    private var preset: some View {
        Group {
            Stepper("Level \(model.involvement) of 9", value: Binding(get: { model.involvement },
                                                                         set: { level in Task { await model.setInvolvement(level) } }),
                    in: WorkPolicySet.minLevel...WorkPolicySet.maxLevel)
            Text(AutonomyExamples.summary(model.involvement)).font(.footnote).foregroundStyle(.secondary)
        }
        .disabled(model.acting)
    }

    private var dials: some View {
        Group {
            ForEach(model.dialIDs, id: \.self) { id in
                if let words = DialWords.all[id] { dial(id, words) }
            }
            if model.dialsAreFineTuned {
                Button("Reset to the preset") { Task { await model.resetDials() } }
            }
        }
        .disabled(model.acting)
    }

    private func dial(_ id: String, _ words: DialWords) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Stepper(words.title, value: Binding(get: { model.dials[id] }, set: { value in Task { await model.setDial(id, to: value) } }),
                    in: WorkDials.minValue...WorkDials.maxValue)
            Text("\(model.dials[id]) of \(WorkDials.maxValue): \(position(model.dials[id], words))").font(.footnote)
            Text(words.help).font(.footnote).foregroundStyle(.secondary)
        }
    }

    private func position(_ value: Int, _ words: DialWords) -> String {
        switch value {
        case WorkDials.minValue: return words.loosest
        case WorkDials.maxValue: return words.strictest
        default: return "Between \(words.loosest.lowercased()) and \(words.strictest.lowercased())"
        }
    }
}
