import Foundation

/// Plain-words examples of what a slider position means for the planner, under the slider.
/// The one-line summaries are written per level; the example lines are derived from the gates the
/// daemon resolved for that level, so they always match the real policy.
public enum AutonomyExamples {
    /// One plain sentence for each of the nine positions.
    public static func summary(_ level: Int) -> String {
        switch WorkPolicySet.clamp(level) {
        case 1: return "Gets on with it. You hear from it only when it is stuck or wants to change what you asked for."
        case 2: return "Works on its own and tells you when the plan is ready. It asks before changing what you asked for."
        case 3: return "Makes the usual calls itself and tells you about them. It asks before changing what you asked for."
        case 4: return "Makes small calls itself and tells you about them, but waits for your approval before building starts."
        case 5: return "Handles small decisions and tells you. It asks you about important assumptions and waits for your approval of the plan."
        case 6: return "Asks you about every assumption and waits for your approval of the plan. It still picks how to build things and tells you."
        case 7: return "Checks with you before each decision, from how to build it to what the plan says."
        case 8: return "Checks every decision with you and has you sign off the finish line before building starts."
        default: return "Checks everything with you: you confirm its assumptions, sign off the plan and the finish line, and hear from it at every milestone."
        }
    }

    /// The decision kinds in the order the lines are shown.
    public static let classes = ["approach", "assumption", "handoff", "plan_revision", "scope", "risky"]

    /// One line for a kind of decision and what the policy lets the planner do about it.
    public static func line(_ cls: String, _ gate: WorkGate) -> String {
        switch cls {
        case "approach":
            return "Two ways to build it: " + pick(gate, decide: "it picks one and carries on", inform: "it picks one and tells you which", ask: "it asks you which")
        case "assumption":
            if let important = gate.ifImportant, important != gate.disposition {
                return "Something you did not say: small ones it decides and tells you; important ones it asks you"
            }
            return "Something you did not say: " + pick(gate, decide: "it assumes and carries on", inform: "it assumes and tells you", ask: "it asks you first")
        case "handoff":
            return "The plan is ready: " + pick(gate, decide: "building starts right away", inform: "building starts right away and you are told", ask: "it waits for your approval")
        case "plan_revision":
            return "The plan needs a change while building: " + pick(gate, decide: "it changes it and carries on", inform: "it changes it and tells you", ask: "it asks you first")
        case "scope":
            return "It thinks the commission should change: " + pick(gate, decide: "it changes course and carries on", inform: "it changes course and tells you", ask: "it asks you first")
        default:
            return "Something risky or hard to undo, like deleting data or spending money: it asks you first"
        }
    }

    private static func pick(_ gate: WorkGate, decide: String, inform: String, ask: String) -> String {
        switch gate.disposition {
        case .decide: return decide
        case .inform: return inform
        case .ask: return ask
        }
    }

    /// The icon name and meaning for how a line ends: it decides, it tells you, or it asks you.
    public static func effective(_ cls: String, _ gate: WorkGate) -> WorkGate.Disposition {
        if cls == "risky" { return .ask }
        if let important = gate.ifImportant, important != gate.disposition { return .inform }
        return gate.disposition
    }

    /// One (icon, line) per decision kind present in the gates; empty before the presets load.
    public static func lines(_ gates: [String: WorkGate]) -> [(icon: String, text: String)] {
        classes.compactMap { cls in
            guard let gate = gates[cls] else { return nil }
            let icon: String
            switch effective(cls, gate) {
            case .decide: icon = "checkmark.circle"
            case .inform: icon = "bell"
            case .ask: icon = "hand.raised"
            }
            return (icon, line(cls, gate))
        }
    }
}
