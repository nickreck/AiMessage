import AgentKit
import SwiftUI

/// How involved, who plans and the budget, as rows of one card, in the style of System Settings.
/// Shared by the Home composer's Options and the New request sheet.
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
                            help: "The request pauses and asks you before it spends more. You get a warning at 80%. Leave empty to use the default from Settings.")
                Spacer(minLength: AppSpacing.lg)
                Text("$").foregroundStyle(.secondary)
                TextField("", text: $draft.budgetText, prompt: Text(defaultBudgetPrompt))
                    .textFieldStyle(.roundedBorder).frame(width: 110).multilineTextAlignment(.trailing)
                    .accessibilityLabel("Budget in dollars")
            }
            .padding(AppSpacing.xl)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .overviewCardBackground()
    }

    private func optionLabel(_ title: String, _ hint: String, help: String) -> some View {
        HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
            Text(title).font(AppFont.label)
            Text(hint).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1)
        }
        .help(help)
    }

    /// Choosing a planner here stops the app's default from replacing it when settings load later.
    private var pickedPlannerBinding: Binding<String> {
        Binding(get: { draft.plannerModel }, set: { draft.plannerModel = $0; pickedPlanner = true })
    }

    private var defaultBudgetPrompt: String {
        let d = model.settings.double("work_cost_cap_usd") ?? 0
        return d > 0 ? WorkCostCap.raiseText(d) : "No limit"
    }
}
