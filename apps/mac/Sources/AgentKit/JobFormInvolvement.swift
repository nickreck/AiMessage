import Foundation

/// The "How involved" control of the New commission form, as pure rules: which layout an audience sees, which
/// choice a restored draft opens on, and what the level and dials become after each action. The views call these.
///
/// The form stores the same two values as the rest of the app: `level` (the preset) and `dials` (nil while the
/// job follows its preset). A level outside 1…9 resolves to the policy's default, as the daemon does.
public enum JobFormInvolvement {
    /// What the form shows: an engineer gets the six dials; a domain expert picks a preset or fine-tunes.
    public enum Layout: Equatable, Sendable {
        case dialsOnly
        case presetOrFineTune
    }

    /// The domain expert's two ways of choosing how involved the job is.
    public enum Choice: Equatable, Sendable {
        case preset
        case fineTune
    }

    /// The level and dials a draft holds after an action.
    public struct Involvement: Equatable, Sendable {
        public var level: Int
        public var dials: WorkDials?

        public init(level: Int, dials: WorkDials?) {
            self.level = level
            self.dials = dials
        }
    }

    /// Engineers see the dials only; domain experts see the preset-or-fine-tune choice. An empty or unknown
    /// `audience` setting is an engineer, as everywhere else.
    public static func layout(for audience: UserAudience) -> Layout {
        audience == .domainExpert ? .presetOrFineTune : .dialsOnly
    }

    /// The choice a domain expert's form opens on: Fine-tune when the restored dials differ from the preset, else Preset.
    public static func initialChoice(_ policy: WorkPolicySet, level: Int, dials: WorkDials?) -> Choice {
        policy.isCustom(policy.resolve(level), dials) ? .fineTune : .preset
    }

    /// The dials in force, for the rows to show: the job's own dials, else the preset's, else the middle when the
    /// presets have not loaded.
    public static func effectiveDials(_ policy: WorkPolicySet, level: Int, dials: WorkDials?) -> WorkDials {
        policy.dials(policy.resolve(level), fineTuned: dials) ?? WorkDials()
    }

    /// Choosing a preset (by name, from the picker or the Preset choice): the preset applies as it is, so any
    /// fine-tuned dials are dropped.
    public static func choosePreset(_ policy: WorkPolicySet, level: Int) -> Involvement {
        Involvement(level: policy.resolve(level), dials: nil)
    }

    /// Switching from Fine-tune back to Preset drops the fine-tuning and keeps the level it started from.
    public static func switchToPreset(_ policy: WorkPolicySet, _ state: Involvement) -> Involvement {
        choosePreset(policy, level: state.level)
    }

    /// Switching to Fine-tune changes nothing: the dials stay nil until a dial moves, so the rows show the preset.
    public static func switchToFineTune(_ state: Involvement) -> Involvement {
        state
    }

    /// Reset: back to the preset as it is. Offered only while the dials are custom.
    public static func reset(_ policy: WorkPolicySet, _ state: Involvement) -> Involvement {
        choosePreset(policy, level: state.level)
    }

    /// What a live job stores after an action: nil when the action left the level and dials as they were (nothing to
    /// send), else the new state.
    public static func liveChange(from old: Involvement, to new: Involvement) -> Involvement? {
        new == old ? nil : new
    }
}
