import AgentKit
import SwiftUI

/// How involved, who plans and the budget, as rows of one card, in the style of System Settings.
/// Used by the New request sheet; the Home box shows `PlanOptionsCard` instead.
struct RequestOptionsCard: View {
    @EnvironmentObject var model: AppModel
    @Binding var draft: RequestDraft
    /// The planner choices (from GET /v1/models).
    let models: [JSON]
    /// Set when the planner is chosen here, so the app's default stops replacing it.
    @Binding var pickedPlanner: Bool

    private var planners: [JSON] { PlannerChoices.models(models) }

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                optionLabel("How involved", "Change it any time while it works.",
                            help: "You can change this at any time while it works. Questions already waiting stay open.")
                AutonomySlider(level: $draft.level, policy: model.policySet, showSummary: false, showKeyHint: false, showExamples: true)
                    .padding(.horizontal, AppSpacing.xs)
            }
            .padding(AppSpacing.xl)
            Divider()
            JobKindRow(shape: $draft.shape)
            Divider()
            ReviewStrictnessRow(reviewRounds: $draft.reviewRounds, consultLimit: $draft.consultLimit, settings: model.settings)
            Divider()
            HStack(alignment: .center, spacing: AppSpacing.xl) {
                VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                    optionLabel("Planner", "Reads your project and writes the plan.",
                                help: "The planner reads your project, writes the plan and splits the work. It cannot change anything until you approve.")
                    let hint = ModelNames.costHint(draft.plannerModel)
                    if !hint.isEmpty { Text(hint).font(AppFont.meta).foregroundStyle(.secondary) }
                }
                Spacer(minLength: AppSpacing.lg)
                Picker("Planner", selection: pickedPlannerBinding) {
                    if draft.plannerModel.isEmpty { Text("Default").tag("") }
                    if !draft.plannerModel.isEmpty && !planners.contains(where: { $0.str("id") == draft.plannerModel }) {
                        Text(ModelNames.friendly(draft.plannerModel)).tag(draft.plannerModel)
                    }
                    ForEach(Array(planners.enumerated()), id: \.offset) { _, m in
                        Text(ModelNames.friendly(m.str("id"))).tag(m.str("id"))
                    }
                }
                .labelsHidden().fixedSize()
                Picker("Care", selection: $draft.plannerEffort) {
                    ForEach(ModelChoice.efforts(tool: "claude"), id: \.id) { e in
                        Text(e.label).tag(e.id == ModelChoice.defaultEffort ? "" : e.id)
                    }
                }
                .labelsHidden().fixedSize()
                .help("How much care the planner takes")
            }
            .padding(AppSpacing.xl)
            Divider()
            HStack(alignment: .center, spacing: AppSpacing.xl) {
                optionLabel("Budget", "Asks before spending more.",
                            help: "The job pauses and asks you before it spends more. You get a warning at 80%. Leave empty to use the default from Settings.")
                Spacer(minLength: AppSpacing.lg)
                Text("$").foregroundStyle(.secondary)
                TextField("", text: $draft.budgetText, prompt: Text(defaultBudgetPrompt))
                    .textFieldStyle(.roundedBorder).zoomedFrame(width: 110).multilineTextAlignment(.trailing)
                    .accessibilityLabel("Budget in dollars")
            }
            .padding(AppSpacing.xl)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .overviewCardBackground()
    }

    private func optionLabel(_ title: String, _ hint: String, help: String) -> some View {
        RequestOptionLabel(title: title, hint: hint, help: help)
    }

    /// Choosing a planner here stops the app's default from replacing it when settings load later.
    private var pickedPlannerBinding: Binding<String> {
        Binding(get: { draft.plannerModel }, set: { draft.plannerModel = $0; pickedPlanner = true })
    }

    private var defaultBudgetPrompt: String { RequestBudget.prompt(model.settings) }
}

/// How involved and the budget, in a card that sits under the Home box while "Plan first" is chosen. The planner model
/// is picked in the chip next to the mode, so it is not here.
struct PlanOptionsCard: View {
    @EnvironmentObject var model: AppModel
    @Binding var draft: RequestDraft

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                RequestOptionLabel(title: "How involved", hint: "Change it any time while it works.",
                                   help: "You can change this at any time while it works. Questions already waiting stay open.")
                AutonomySlider(level: $draft.level, policy: model.policySet, showSummary: false, showKeyHint: false, showExamples: true)
                    .padding(.horizontal, AppSpacing.xs)
            }
            .padding(AppSpacing.xl)
            Divider()
            JobKindRow(shape: $draft.shape)
            Divider()
            ReviewStrictnessRow(reviewRounds: $draft.reviewRounds, consultLimit: $draft.consultLimit, settings: model.settings)
            Divider()
            HStack(alignment: .center, spacing: AppSpacing.xl) {
                RequestOptionLabel(title: "Budget", hint: "Asks before spending more.",
                                   help: "The job pauses and asks you before it spends more. You get a warning at 80%. Leave empty to use the default from Settings.")
                Spacer(minLength: AppSpacing.lg)
                Text("$").foregroundStyle(.secondary)
                TextField("", text: $draft.budgetText, prompt: Text(RequestBudget.prompt(model.settings)))
                    .textFieldStyle(.roundedBorder).zoomedFrame(width: 110).multilineTextAlignment(.trailing)
                    .accessibilityLabel("Budget in dollars")
            }
            .padding(AppSpacing.xl)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .overviewCardBackground()
    }
}

/// "Kind of job": how the planner should approach the job. Its one-line explanation sits under the label.
struct JobKindRow: View {
    @Binding var shape: String

    var body: some View {
        HStack(alignment: .center, spacing: AppSpacing.xl) {
            VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                RequestOptionLabel(title: "Kind of job", hint: "Tells the planner how to approach it.",
                                   help: "Tells the planner how to approach the job. Leave it on Let the planner decide when unsure.")
                Text(JobKind.choice(shape).help).font(AppFont.meta).foregroundStyle(.secondary)
            }
            Spacer(minLength: AppSpacing.lg)
            Picker("Kind of job", selection: $shape) {
                ForEach(JobKind.choices) { c in Text(c.label).tag(c.id) }
            }
            .labelsHidden().fixedSize()
        }
        .padding(AppSpacing.xl)
    }
}

/// "Review strictness": the two per-job limits, each a stepper. A value left alone shows the Settings default.
struct ReviewStrictnessRow: View {
    @Binding var reviewRounds: Int
    @Binding var consultLimit: Int
    /// GET /v1/settings, for the value shown while a stepper is left alone.
    let settings: JSON

    var body: some View {
        HStack(alignment: .center, spacing: AppSpacing.xl) {
            RequestOptionLabel(title: "Review strictness", hint: "When a stronger builder takes over.",
                               help: "A part that is sent back this many times after review, or whose builder asks this many questions, moves to a stronger builder.")
            Spacer(minLength: AppSpacing.lg)
            VStack(alignment: .trailing, spacing: AppSpacing.md) {
                stepper("Send-backs", value: $reviewRounds, range: ReviewStrictness.roundsRange,
                        fallback: ReviewStrictness.effectiveRounds(settings))
                stepper("Questions", value: $consultLimit, range: ReviewStrictness.consultRange,
                        fallback: ReviewStrictness.effectiveConsultLimit(settings))
            }
        }
        .padding(AppSpacing.xl)
    }

    /// One limit: its name, its value (marked as the default while the draft is 0), and a stepper that sets the draft.
    private func stepper(_ name: String, value: Binding<Int>, range: ClosedRange<Int>, fallback: Int) -> some View {
        let isDefault = value.wrappedValue == 0
        let shown = isDefault ? fallback : value.wrappedValue
        return HStack(spacing: AppSpacing.md) {
            Text(name).font(AppFont.meta).foregroundStyle(.secondary)
            Text(isDefault ? "\(shown) (default)" : "\(shown)").font(AppFont.label).monospacedDigit()
            Stepper(name, value: Binding(get: { shown }, set: { value.wrappedValue = $0 }), in: range)
                .labelsHidden()
        }
    }
}

/// A row's name with its one-line hint.
struct RequestOptionLabel: View {
    let title: String
    let hint: String
    let help: String

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
            Text(title).font(AppFont.label)
            Text(hint).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
        }
        .help(help)
    }
}

enum RequestBudget {
    /// The budget box's grey text: the default from Settings, or "No limit".
    static func prompt(_ settings: JSON) -> String {
        let d = settings.double("work_cost_cap_usd") ?? 0
        return d > 0 ? WorkCostCap.raiseText(d) : "No limit"
    }
}
