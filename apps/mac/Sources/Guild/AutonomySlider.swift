import AgentKit
import SwiftUI

/// How much the manager may decide alone: nine detents from Loose to Strict, with a live summary of
/// what the chosen level means in three groups. Drag, click a detent, or use the arrow keys (or h and l)
/// while it has the keyboard. The presets come from the daemon, so the summary never repeats the matrix.
///
/// `onCommit` runs when the owner settles on a level (the end of a drag, or a key press), so a live
/// slider can send it without sending every position the thumb passes.
struct AutonomySlider: View {
    @Binding var level: Int
    let policy: WorkPolicySet
    var enabled = true
    var showSummary = true
    var showKeyHint = true
    /// A short sentence and example lines for the current position, from the daemon's gates.
    var showExamples = false
    /// Set when the job's dials were fine-tuned: the title reads "Custom (from <this name>)" instead of the level.
    var customName: String?
    var onCommit: ((Int) -> Void)?

    @Environment(\.appTheme) private var theme
    @FocusState private var focused: Bool
    @State private var dragStart: Int?

    private let inset: CGFloat = 12
    private let levels = Array(WorkPolicySet.minLevel...WorkPolicySet.maxLevel)

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            HStack(alignment: .firstTextBaseline) {
                Text("Loose").font(AppFont.meta).foregroundStyle(.secondary)
                Spacer()
                Text(title).font(AppFont.label)
                Spacer()
                Text("Strict").font(AppFont.meta).foregroundStyle(.secondary)
            }
            track
                .frame(height: 28)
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
                .accessibilityLabel("Autonomy")
                .accessibilityValue(customName.map { "Custom, from \($0)" } ?? "\(level) of \(WorkPolicySet.maxLevel), \(policy.name(level))")
                .accessibilityAdjustableAction { direction in
                    guard enabled else { return }
                    nudge(direction == .increment ? 1 : -1)
                }
            if enabled && showKeyHint {
                Text("Arrow keys or h and l change it when the slider has focus").font(AppFont.note).foregroundStyle(.tertiary)
            }
            if showSummary { summary }
            if showExamples { AutonomyExamplesView(level: level, policy: policy) }
        }
        .opacity(enabled ? 1 : 0.5)
    }

    private var title: String {
        customName.map { "Custom (from \($0))" } ?? "\(level) · \(policy.name(level))"
    }

    // MARK: Track

    private var track: some View {
        GeometryReader { geo in
            let width = max(1, geo.size.width - inset * 2)
            let x = { (l: Int) -> CGFloat in inset + width * CGFloat(l - WorkPolicySet.minLevel) / CGFloat(WorkPolicySet.maxLevel - WorkPolicySet.minLevel) }
            ZStack(alignment: .leading) {
                Capsule().fill(Color.primary.opacity(0.14)).frame(height: 4).padding(.horizontal, inset)
                Capsule().fill(theme.accent).frame(width: x(level) - inset, height: 4).padding(.leading, inset)
                ForEach(levels, id: \.self) { l in
                    Circle()
                        .fill(l <= level ? theme.accent : Color(nsColor: .controlBackgroundColor))
                        .overlay(Circle().strokeBorder(l <= level ? theme.accent : Color.primary.opacity(0.3), lineWidth: 1.5))
                        .frame(width: 7, height: 7)
                        .position(x: x(l), y: geo.size.height / 2)
                }
                Circle()
                    .fill(Color.white)
                    .overlay(Circle().strokeBorder(theme.accent, lineWidth: 2))
                    .shadow(color: .black.opacity(0.2), radius: 1.5, y: 1)
                    .frame(width: 20, height: 20)
                    .position(x: x(level), y: geo.size.height / 2)
                    .appAnimation(AppMotion.select, value: level)
            }
            .contentShape(Rectangle())
            .gesture(DragGesture(minimumDistance: 0)
                .onChanged { value in
                    guard enabled else { return }
                    if dragStart == nil { dragStart = level; focused = true }
                    let raw = (value.location.x - inset) / width * CGFloat(WorkPolicySet.maxLevel - WorkPolicySet.minLevel)
                    let next = WorkPolicySet.clamp(WorkPolicySet.minLevel + Int(raw.rounded()))
                    if next != level { level = next }
                }
                .onEnded { _ in
                    defer { dragStart = nil }
                    if let start = dragStart, start != level { onCommit?(level) }
                })
        }
    }

    private func nudge(_ delta: Int) {
        let next = WorkPolicySet.step(level, by: delta)
        guard next != level else { return }
        level = next
        onCommit?(next)
    }

    // MARK: Summary

    private var summary: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            ForEach(Array(policy.groups(level).enumerated()), id: \.offset) { _, group in
                VStack(alignment: .leading, spacing: AppSpacing.hairline) {
                    Text(group.title).font(AppFont.meta.weight(.semibold)).foregroundStyle(theme.accent)
                    if group.items.isEmpty {
                        Text("Nothing").font(AppFont.meta).foregroundStyle(.tertiary)
                    } else {
                        ForEach(group.items, id: \.self) { item in
                            HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
                                Text("•").foregroundStyle(.tertiary)
                                Text(item).fixedSize(horizontal: false, vertical: true)
                            }
                            .font(AppFont.body).foregroundStyle(.secondary)
                        }
                    }
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .appAnimation(AppMotion.select, value: level)
    }
}

/// What one preset level means in plain words: its one-sentence summary and an icon line per kind of decision.
/// Shared by the live job's slider and the New commission form's Preset choice.
struct AutonomyExamplesView: View {
    let level: Int
    let policy: WorkPolicySet

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.md) {
            Text(AutonomyExamples.summary(level)).font(AppFont.body).fixedSize(horizontal: false, vertical: true)
            VStack(alignment: .leading, spacing: AppSpacing.sm) {
                ForEach(Array(AutonomyExamples.lines(policy.preset(level)?.gates ?? [:]).enumerated()), id: \.offset) { _, row in
                    HStack(alignment: .firstTextBaseline, spacing: AppSpacing.md) {
                        Image(systemName: row.icon).frame(width: 16)
                        Text(row.text).fixedSize(horizontal: false, vertical: true)
                    }
                    .font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .appAnimation(AppMotion.select, value: level)
    }
}
