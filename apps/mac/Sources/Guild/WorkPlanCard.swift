import AgentKit
import AppKit
import SwiftUI

// MARK: - Plan

/// The text of a diff: added lines green, removed lines red, the rest plain, in a scrolling box.
struct DiffText: View {
    let lines: [PlanDiffLine]
    @Environment(\.appTheme) private var theme

    var body: some View {
        ScrollView(.vertical) {
            VStack(alignment: .leading, spacing: 0) {
                ForEach(Array(lines.enumerated()), id: \.offset) { _, line in
                    HStack(alignment: .top, spacing: AppSpacing.sm) {
                        Text(line.kind == .added ? "+" : (line.kind == .removed ? "−" : " ")).foregroundStyle(color(line.kind))
                        Text(line.text.isEmpty ? " " : line.text).foregroundStyle(line.kind == .same ? Color.secondary : Color.primary)
                            .fixedSize(horizontal: false, vertical: true)
                    }
                    .font(AppFont.codeMeta)
                    .padding(.horizontal, AppSpacing.md).padding(.vertical, 1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .background(line.kind == .same ? Color.clear : color(line.kind).opacity(0.14))
                }
            }
            .textSelection(.enabled)
        }
        .frame(maxHeight: 280)
        .background(Color(nsColor: .textBackgroundColor), in: RoundedRectangle(cornerRadius: AppRadius.control))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.control).stroke(.separator))
    }

    private func color(_ kind: PlanDiffLine.Kind) -> Color {
        kind == .added ? theme.good : (kind == .removed ? theme.bad : Color.secondary)
    }
}

/// The plan as one collapsed row (version, age, reading time); the full text, other versions and the line diff open from it.
struct PlanCard: View {
    @EnvironmentObject var model: AppModel
    @ObservedObject var controller: WorkController
    let detail: WorkDetail
    let readOnly: Bool
    @State private var version: Int?
    @State private var diffBase: Int?
    @State private var starting = false
    @State private var showFull: Bool

    init(controller: WorkController, detail: WorkDetail, readOnly: Bool, startsOpen: Bool) {
        self.controller = controller
        self.detail = detail
        self.readOnly = readOnly
        _showFull = State(initialValue: startsOpen || SnapshotFixture.openAll)
    }

    private var shown: WorkPlan? {
        if let version, let p = controller.plan(version: version) { return p }
        return detail.plan ?? detail.proposed
    }

    private var versions: [WorkPlan] {
        controller.plans.isEmpty ? [detail.plan, detail.proposed].compactMap { $0 } : controller.plans
    }

    var body: some View {
        OverviewCard {
            if let plan = shown {
                DisclosureGroup(isExpanded: $showFull) {
                    VStack(alignment: .leading, spacing: AppSpacing.lg) {
                        if let proposed = detail.proposed, proposed.version != plan.version {
                            HStack {
                                TonePill(text: "change proposed", tone: .wait)
                                Text("Waiting for your approval above.").font(AppFont.meta).foregroundStyle(.secondary)
                                Spacer()
                                Button("Show it") { version = proposed.version }.controlSize(.small)
                            }
                        }
                        if !plan.changeNote.isEmpty {
                            Text("Latest change: " + plan.changeNote).font(AppFont.meta).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true)
                        }
                        controls
                        if let base = diffBase, let old = controller.plan(version: base), base != plan.version {
                            let diff = PlanDiff.diff(old: old.body, new: plan.body)
                            Text("Against version \(base): \(PlanDiff.summary(diff))").font(AppFont.meta).foregroundStyle(.secondary)
                            DiffText(lines: diff)
                        } else {
                            MarkdownText(text: plan.body).textSelection(.enabled)
                        }
                    }
                    .padding(.top, AppSpacing.lg)
                } label: {
                    HStack(spacing: AppSpacing.md) {
                        Text("Plan").font(AppFont.section)
                        Text("Version \(plan.version)").font(AppFont.meta).foregroundStyle(.secondary)
                        if plan.isProposed { TonePill(text: "proposed", tone: .wait) }
                        if let proposed = detail.proposed, proposed.version != plan.version { TonePill(text: "change proposed", tone: .wait) }
                        if !plan.createdAt.isEmpty { Text(RelativeTime.text(plan.createdAt)).font(AppFont.meta).foregroundStyle(.secondary) }
                        Text(PlanSummary(body: plan.body).lengthLine).font(AppFont.meta).foregroundStyle(.tertiary)
                        Spacer(minLength: 0)
                    }
                    .contentShape(Rectangle())
                    .onTapGesture { showFull.toggle() }
                }
                .padding(AppSpacing.xl)
            } else {
                HStack(spacing: AppSpacing.md) {
                    Text("Plan").font(AppFont.section)
                    Text("The master has not written a plan yet. It appears here as it takes shape.")
                        .font(AppFont.meta).foregroundStyle(.secondary)
                    Spacer(minLength: 0)
                }
                .padding(AppSpacing.xl)
            }
        }
    }

    @ViewBuilder
    private var controls: some View {
        if versions.count > 1 {
            HStack(spacing: AppSpacing.md) {
                Menu {
                    ForEach(versions.reversed()) { p in
                        Button("Version \(p.version)" + (p.state == "current" ? "" : " · " + p.state)) { version = p.version; if diffBase == p.version { diffBase = nil } }
                    }
                } label: { Text("Version \(shown?.version ?? 0)") }
                    .menuStyle(.borderlessButton).fixedSize()
                    .help("Show another version")
                Menu {
                    Button("No comparison") { diffBase = nil }
                    Divider()
                    ForEach(versions.reversed().filter { $0.version != shown?.version }) { p in
                        Button("Compare with version \(p.version)") { diffBase = p.version }
                    }
                } label: { Text(diffBase.map { "Compared with version \($0)" } ?? "Compare versions") }
                    .menuStyle(.borderlessButton).fixedSize()
                    .help("Show what changed against an earlier version")
                Spacer()
            }
            .font(AppFont.meta)
        }
    }
}
