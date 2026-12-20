import Foundation

/// What the new-job forms (the sheet and the Home box) remember between launches: how involved, the fine-tuned
/// dials, how much care the planner takes and the budget. Kind of job and the planner model are not remembered.
public enum JobFormMemory {
    public static let levelKey = "newRequest.level"
    /// How many slider positions `levelKey` was saved under; a level saved before this key (five positions) is converted once.
    public static let levelScaleKey = "newRequest.levelScale"
    public static let dialsKey = "newRequest.dials"
    public static let effortKey = "newRequest.effort"
    public static let budgetKey = "newRequest.budget"

    /// What was saved. Each field is nil when nothing (usable) was saved.
    public struct Saved: Equatable, Sendable {
        public var level: Int?
        public var dials: WorkDials?
        public var effort: String?
        public var budget: String?
    }

    /// Writes the form. `dials` is the custom dials only (nil when the job follows its preset): nil removes any saved dials.
    public static func save(level: Int, dials: WorkDials?, effort: String, budget: String, to d: UserDefaults) {
        d.set(level, forKey: levelKey)
        d.set(WorkPolicySet.maxLevel, forKey: levelScaleKey)
        if let dials { d.set(dials.json, forKey: dialsKey) } else { d.removeObject(forKey: dialsKey) }
        d.set(effort, forKey: effortKey)
        d.set(budget, forKey: budgetKey)
    }

    /// Reads what was saved. A level saved on the old five-position scale is converted; dials that are missing,
    /// partial or not numbers load as nil.
    public static func load(from d: UserDefaults) -> Saved {
        var out = Saved()
        if let stored = d.object(forKey: levelKey) as? Int {
            out.level = WorkPolicySet.migrated(stored, scale: d.object(forKey: levelScaleKey) as? Int)
        }
        if let raw = d.dictionary(forKey: dialsKey) { out.dials = WorkDials(raw) }
        out.effort = d.string(forKey: effortKey)
        out.budget = d.string(forKey: budgetKey)
        return out
    }

    /// Fills a fresh draft from what was saved, falling back to the Settings values. Both forms call this so they can't drift.
    /// Dials that now equal the preset collapse to nil.
    public static func restore(into draft: inout RequestDraft, from d: UserDefaults, policySet: WorkPolicySet, settings: JSON) {
        let saved = load(from: d)
        draft.level = policySet.resolve(saved.level ?? Int(settings.int("work_autonomy") ?? 0))
        draft.dials = policySet.customDials(draft.level, saved.dials)
        draft.plannerEffort = saved.effort ?? PlannerChoices.defaultEffort(settings: settings)
        draft.budgetText = saved.budget ?? ""
    }

    /// Remembers a draft that started a job.
    public static func remember(_ draft: RequestDraft, policySet: WorkPolicySet, to d: UserDefaults) {
        save(level: draft.level, dials: policySet.customDials(draft.level, draft.dials),
             effort: draft.plannerEffort, budget: draft.budgetText, to: d)
    }
}
