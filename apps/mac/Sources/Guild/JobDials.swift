import AgentKit
import SwiftUI

/// How involved the job is: the preset slider, with a "Fine-tune" disclosure of six dials under it (collapsed unless the dials are custom).
/// Moving the slider resets the dials to that preset. Moving a dial makes the title read "Custom (from <preset>)".
/// Used by the new-job cards (`draft` bindings) and the live job (`onCommit` sends each settled change).
struct JobDialsControl: View {
    @EnvironmentObject var model: AppModel
    @Binding var level: Int
    /// The fine-tuned dials; nil while the job follows its preset.
    @Binding var dials: WorkDials?
    var enabled = true
    /// The three-group summary under the slider (the live job shows it).
    var showSummary = false
    /// The arrow-key hint under the slider, through the shared helpers.
    var showKeyHint = false
    /// Called when a change is settled on a live job, with the level and the dials to store (nil = the preset).
    var onCommit: ((Int, WorkDials?) -> Void)?

    @State private var expanded = false

    var body: some View {
        let policy = model.policySet
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            AutonomySlider(level: presetLevel, policy: policy, enabled: enabled, showSummary: showSummary, showKeyHint: showKeyHint,
                           showExamples: true, customName: isCustom ? policy.name(level) : nil) { new in
                onCommit?(new, nil)
            }
            if !policy.dialDefinitions.isEmpty {
                DisclosureGroup(isExpanded: $expanded) {
                    PolicyDials(definitions: policy.dialDefinitions, values: effective, enabled: enabled) {
                        onCommit?(level, policy.customDials(level, dials))
                    }
                    .padding(.top, AppSpacing.md)
                } label: {
                    HStack {
                        Text("Fine-tune").font(AppFont.label)
                        Spacer()
                        if isCustom {
                            Button("Reset", action: reset)
                                .buttonStyle(.borderless).foregroundStyle(.secondary).font(AppFont.meta)
                                .disabled(!enabled)
                                .help("Go back to the preset")
                        }
                    }
                }
                .help(model.tip("Adjust each part of how the commission runs"))
            }
        }
        .opacity(enabled ? 1 : 0.5)
        // Open on the dials when they differ from the preset, so the "Custom" title is explained. The dials can
        // arrive after the control (remembered ones load with the form).
        .onAppear { if isCustom { expanded = true } }
        .onChange(of: isCustom) { _, custom in if custom { expanded = true } }
    }

    private var isCustom: Bool { model.policySet.isCustom(level, dials) }

    /// Back to the preset as it is; a live job stores that too.
    private func reset() {
        dials = nil
        onCommit?(level, nil)
    }

    /// Moving the preset slider drops any fine-tuned dials: the job takes the new preset as it is.
    private var presetLevel: Binding<Int> {
        Binding(get: { level }, set: { level = $0; dials = nil })
    }

    /// The dials in force, shown in the rows. A dial that matches the preset is stored as nil, so this stays in step.
    private var effective: Binding<WorkDials> {
        Binding(get: { model.policySet.dials(level, fineTuned: dials) ?? WorkDials() },
                set: { dials = model.policySet.customDials(level, $0) })
    }
}

/// "How involved" on the New commission form. An engineer gets the six dials directly. A domain expert picks
/// Preset (a named menu, with what it means) or Fine-tune (the dials only). The rules are in `JobFormInvolvement`.
/// The live job keeps `JobDialsControl`.
struct JobFormInvolvementControl: View {
    @EnvironmentObject var model: AppModel
    @Binding var level: Int
    /// The fine-tuned dials; nil while the job follows its preset.
    @Binding var dials: WorkDials?

    /// The domain expert's choice. Opens on Fine-tune only when the restored dials are custom.
    @State private var choice = JobFormInvolvement.Choice.preset

    var body: some View {
        let policy = model.policySet
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            switch JobFormInvolvement.layout(for: model.audience) {
            case .dialsOnly:
                dialsSection(policy)
            case .presetOrFineTune:
                Picker("How involved", selection: choiceBinding) {
                    Text("Preset").tag(JobFormInvolvement.Choice.preset)
                    Text("Fine-tune").tag(JobFormInvolvement.Choice.fineTune)
                }
                .pickerStyle(.segmented).labelsHidden()
                if choice == .preset {
                    presetSection(policy)
                } else {
                    dialsSection(policy)
                }
            }
        }
        // The dials can arrive after the form (remembered values load with it), so react as well as open on the restored state.
        .onAppear { choice = JobFormInvolvement.initialChoice(policy, level: level, dials: dials) }
        .onChange(of: isCustom) { _, custom in if custom { choice = .fineTune } }
    }

    private var current: JobFormInvolvement.Involvement { .init(level: level, dials: dials) }

    private var isCustom: Bool { model.policySet.isCustom(level, dials) }

    private func apply(_ state: JobFormInvolvement.Involvement) {
        level = state.level
        dials = state.dials
    }

    // MARK: Preset (domain expert)

    private func presetSection(_ policy: WorkPolicySet) -> some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            HStack {
                Text("Preset").font(AppFont.label)
                Spacer()
                Picker("Preset", selection: presetBinding(policy)) {
                    ForEach(WorkPolicySet.minLevel...WorkPolicySet.maxLevel, id: \.self) { l in
                        Text(policy.name(l)).tag(l)
                    }
                }
                .labelsHidden().fixedSize()
            }
            AutonomyExamplesView(level: policy.resolve(level), policy: policy)
        }
    }

    private func presetBinding(_ policy: WorkPolicySet) -> Binding<Int> {
        Binding(get: { policy.resolve(level) }, set: { apply(JobFormInvolvement.choosePreset(policy, level: $0)) })
    }

    // MARK: Fine-tune (engineer, and the domain expert's Fine-tune choice)

    @ViewBuilder
    private func dialsSection(_ policy: WorkPolicySet) -> some View {
        if !policy.dialDefinitions.isEmpty {
            VStack(alignment: .leading, spacing: AppSpacing.lg) {
                HStack(alignment: .firstTextBaseline) {
                    Text(caption(policy)).font(AppFont.meta).foregroundStyle(.secondary)
                    Spacer()
                    if isCustom {
                        Button("Reset") { apply(JobFormInvolvement.reset(policy, current)) }
                            .buttonStyle(.borderless).foregroundStyle(.secondary).font(AppFont.meta)
                            .help("Go back to the preset")
                    }
                }
                PolicyDials(definitions: policy.dialDefinitions, values: effective(policy))
            }
        }
    }

    /// "Custom (from Balanced)" once the dials differ, else "Starting from Balanced".
    private func caption(_ policy: WorkPolicySet) -> String {
        isCustom ? policy.title(level, dials) : "Starting from \(policy.name(level))"
    }

    /// The dials in force, for the rows. Moving one stores it as custom, or as nil when it matches the preset.
    private func effective(_ policy: WorkPolicySet) -> Binding<WorkDials> {
        Binding(get: { JobFormInvolvement.effectiveDials(policy, level: level, dials: dials) },
                set: { dials = policy.customDials(policy.resolve(level), $0) })
    }

    private var choiceBinding: Binding<JobFormInvolvement.Choice> {
        Binding(get: { choice }, set: { new in
            if new == .preset { apply(JobFormInvolvement.switchToPreset(model.policySet, current)) }
            choice = new
        })
    }
}

/// The dials the daemon offers (six) as rows: each has the daemon's label, a five-position slider and the sentence for the position it is at.
struct PolicyDials: View {
    let definitions: [WorkDial]
    @Binding var values: WorkDials
    var enabled = true
    /// Runs when a dial is settled (the end of a drag, or a key press), so a live job sends it once.
    var onCommit: (() -> Void)?

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            ForEach(definitions) { dial in
                DialRow(dial: dial, value: Binding(
                    get: { values[dial.id] },
                    set: { new in
                        var next = values
                        next[dial.id] = new
                        values = next
                    }), enabled: enabled, onCommit: onCommit)
            }
        }
    }
}

/// One dial: its label and current position on the first line, the slider, and the position's sentence under it.
private struct DialRow: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let dial: WorkDial
    @Binding var value: Int
    let enabled: Bool
    var onCommit: (() -> Void)?

    @FocusState private var focused: Bool
    @State private var dragStart: Int?

    private let inset: CGFloat = 10
    private let positions = Array(WorkDials.minValue...WorkDials.maxValue)

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            HStack(alignment: .firstTextBaseline) {
                Text(dial.label).font(AppFont.meta.weight(.semibold))
                Spacer()
                Text(dial.position(value)?.label ?? "").font(AppFont.meta).foregroundStyle(.secondary)
            }
            track
                .frame(height: 20)
                .focusable(enabled)
                .focused($focused)
                .focusEffectDisabled()
                .overlay(RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
                    .strokeBorder(theme.accent.opacity(focused ? 0.7 : 0), lineWidth: 2).padding(-AppSpacing.xs))
                .onKeyPress(phases: .down) { press in
                    guard enabled else { return .ignored }
                    switch (press.key, press.characters) {
                    case (.leftArrow, _), (_, "h"): nudge(-1)
                    case (.rightArrow, _), (_, "l"): nudge(1)
                    default: return .ignored
                    }
                    return .handled
                }
                .accessibilityElement()
                .accessibilityLabel(dial.label)
                .accessibilityValue("\(value) of \(WorkDials.maxValue), \(dial.position(value)?.label ?? "")")
                .accessibilityAdjustableAction { direction in
                    guard enabled else { return }
                    nudge(direction == .increment ? 1 : -1)
                }
            Text(dial.position(value)?.description ?? "")
                .font(AppFont.meta).foregroundStyle(.secondary)
                .fixedSize(horizontal: false, vertical: true)
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .help(model.tip(dial.description))
    }

    private var track: some View {
        GeometryReader { geo in
            let width = max(1, geo.size.width - inset * 2)
            let span = CGFloat(WorkDials.maxValue - WorkDials.minValue)
            let x = { (v: Int) -> CGFloat in inset + width * CGFloat(v - WorkDials.minValue) / span }
            ZStack(alignment: .leading) {
                Capsule().fill(Color.primary.opacity(0.14)).frame(height: 3).padding(.horizontal, inset)
                Capsule().fill(theme.accent).frame(width: x(value) - inset, height: 3).padding(.leading, inset)
                ForEach(positions, id: \.self) { p in
                    Circle()
                        .fill(p <= value ? theme.accent : Color(nsColor: .controlBackgroundColor))
                        .overlay(Circle().strokeBorder(p <= value ? theme.accent : Color.primary.opacity(0.3), lineWidth: 1.2))
                        .frame(width: 6, height: 6)
                        .position(x: x(p), y: geo.size.height / 2)
                }
                Circle()
                    .fill(Color.white)
                    .overlay(Circle().strokeBorder(theme.accent, lineWidth: 1.5))
                    .shadow(color: .black.opacity(0.2), radius: 1, y: 1)
                    .frame(width: 16, height: 16)
                    .position(x: x(value), y: geo.size.height / 2)
            }
            .contentShape(Rectangle())
            .gesture(DragGesture(minimumDistance: 0)
                .onChanged { drag in
                    guard enabled else { return }
                    if dragStart == nil { dragStart = value; focused = true }
                    let raw = (drag.location.x - inset) / width * span
                    let next = WorkDials.clamp(WorkDials.minValue + Int(raw.rounded()))
                    if next != value { value = next }
                }
                .onEnded { _ in
                    defer { dragStart = nil }
                    if let start = dragStart, start != value { onCommit?() }
                })
        }
    }

    private func nudge(_ delta: Int) {
        let next = WorkDials.clamp(value + delta)
        guard next != value else { return }
        value = next
        onCommit?()
    }
}
