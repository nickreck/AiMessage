import AgentKit
import SwiftUI

/// The master choices the New commission sheet offers in its card. The Home box leaves this out: its model chip picks the master.
struct PlannerRowConfig {
    /// The planner choices (from GET /v1/models).
    let models: [JSON]
    /// Set when the planner is chosen here, so the app's default stops replacing it.
    let picked: Binding<Bool>
}

/// How involved, kind of job, who plans (when `planner` is given) and the budget, as rows of one card in the style of
/// System Settings. Used by both the New job sheet and the Home box.
struct JobOptionsCard: View {
    @EnvironmentObject var model: AppModel
    @Binding var draft: RequestDraft
    var planner: PlannerRowConfig?

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                RequestOptionLabel(title: "How involved", hint: "Change it any time while it works.",
                                   help: "You can change this at any time while it works. Questions already waiting stay open.")
                JobFormInvolvementControl(level: $draft.level, dials: $draft.dials)
                    .padding(.horizontal, AppSpacing.xs)
            }
            .padding(AppSpacing.xl)
            Divider()
            JobKindRow(shape: $draft.shape)
            Divider()
            if let planner {
                PlannerRow(draft: $draft, models: PlannerChoices.models(planner.models), picked: planner.picked)
                Divider()
            }
            HStack(alignment: .center, spacing: AppSpacing.xl) {
                RequestOptionLabel(title: "Budget", hint: "Asks before spending more.",
                                   help: "The commission pauses and asks you before it spends more. You get a warning at 80%. Leave empty to use the default from Settings.")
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

/// "Planner": which model plans and how much care it takes.
private struct PlannerRow: View {
    @Binding var draft: RequestDraft
    let models: [JSON]
    let picked: Binding<Bool>

    var body: some View {
        HStack(alignment: .center, spacing: AppSpacing.xl) {
            VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                RequestOptionLabel(title: "Master", hint: "Reads your project and writes the plan.",
                                   help: "The master reads your project, writes the plan and splits the work. It cannot change anything until you approve.")
                let hint = ModelNames.costHint(draft.plannerModel)
                if !hint.isEmpty { Text(hint).font(AppFont.meta).foregroundStyle(.secondary) }
            }
            Spacer(minLength: AppSpacing.lg)
            Picker("Master", selection: pickedBinding) {
                if draft.plannerModel.isEmpty { Text("Default").tag("") }
                if !draft.plannerModel.isEmpty && !models.contains(where: { $0.str("id") == draft.plannerModel }) {
                    Text(ModelNames.friendly(draft.plannerModel)).tag(draft.plannerModel)
                }
                ForEach(Array(models.enumerated()), id: \.offset) { _, m in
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
            .help("How much care the master takes")
        }
        .padding(AppSpacing.xl)
    }

    /// Choosing a planner here stops the app's default from replacing it when settings load later.
    private var pickedBinding: Binding<String> {
        Binding(get: { draft.plannerModel }, set: { draft.plannerModel = $0; picked.wrappedValue = true })
    }
}

/// "Kind of commission": how the planner should approach the job. The line under the label explains the chosen kind.
struct JobKindRow: View {
    @Binding var shape: String

    var body: some View {
        HStack(alignment: .center, spacing: AppSpacing.xl) {
            VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                RequestOptionLabel(title: "Kind of commission", hint: "",
                                   help: "Tells the master how to approach the commission. Leave it on Let the master decide when unsure.")
                Text(JobKind.choice(shape).help).font(AppFont.meta).foregroundStyle(.secondary)
            }
            Spacer(minLength: AppSpacing.lg)
            Picker("Kind of commission", selection: $shape) {
                ForEach(JobKind.choices) { c in Text(c.label).tag(c.id) }
            }
            .labelsHidden().fixedSize()
        }
        .padding(AppSpacing.xl)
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
            if !hint.isEmpty { Text(hint).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1) }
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
