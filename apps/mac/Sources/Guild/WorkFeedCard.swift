import AgentKit
import AppKit
import SwiftUI

// MARK: - Activity

/// What happened, newest first, in plain sentences, narrowed by kind. Decisions the planner made alone are hidden unless asked for.
struct FeedCard: View {
    @ObservedObject var controller: WorkController
    /// The heading, and which of the ledger's entries this card lists (all of them by default).
    var title = "Activity"
    var include: ([WorkEntry]) -> [WorkEntry] = { $0 }
    var emptyText = "Nothing yet. Findings, questions and plan versions appear here as the master looks into your commission."
    @State private var filters = WorkFeedFilter.all
    @State private var showQuiet = SnapshotFixture.openAll
    @State private var limit = 40

    var body: some View {
        let included = include(controller.feed.entries)
        let rows = WorkFeedView.visible(included, filters: filters, showQuiet: showQuiet)
        let answers = WorkConsult.answers(in: controller.feed.entries)
        WorkSection(title: title, trailing: { filterMenu }) {
            VStack(alignment: .leading, spacing: 0) {
                if !controller.loaded {
                    ProgressView().frame(maxWidth: .infinity).padding(AppSpacing.xl)
                } else if included.isEmpty {
                    Text(emptyText)
                        .font(AppFont.body).foregroundStyle(.secondary).padding(AppSpacing.xl)
                } else if rows.isEmpty {
                    Text("Nothing matches the filters.").font(AppFont.body).foregroundStyle(.secondary).padding(AppSpacing.xl)
                } else {
                    // Relative times tick over without any change from the daemon.
                    TimelineView(.periodic(from: .now, by: 30)) { context in
                        LazyVStack(alignment: .leading, spacing: 0) {
                            ForEach(Array(rows.prefix(limit).enumerated()), id: \.element.id) { i, e in
                                if i > 0 { Divider().padding(.leading, AppSpacing.xl) }
                                FeedRow(entry: e, answer: answers[e.id], now: context.date)
                            }
                        }
                    }
                    if rows.count > limit {
                        Button("Show \(min(40, rows.count - limit)) more") { limit += 40 }
                            .buttonStyle(.borderless).padding(AppSpacing.xl)
                    }
                }
            }
        }
    }

    private var filterMenu: some View {
        Menu {
            ForEach(WorkFeedFilter.allCases, id: \.self) { f in
                Toggle(f.label, isOn: Binding(
                    get: { filters.contains(f) },
                    set: { on in if on { filters.insert(f) } else { filters.remove(f) } }))
            }
            Divider()
            Toggle("Decisions the master made alone", isOn: $showQuiet)
        } label: {
            Label(filters.count == WorkFeedFilter.allCases.count && !showQuiet ? "All" : "Filtered", systemImage: "line.3.horizontal.decrease.circle")
        }
        .menuStyle(.borderlessButton).fixedSize()
        .font(AppFont.meta)
    }
}

struct FeedRow: View {
    let entry: WorkEntry
    /// The master's reply when the entry is a consult.
    let answer: WorkEntry?
    let now: Date
    @State private var expanded = SnapshotFixture.openAll

    var body: some View {
        let row = ActivityText.row(entry, answer: answer)
        HStack(alignment: .top, spacing: AppSpacing.lg) {
            Image(systemName: row.symbol).foregroundStyle(.secondary).frame(width: 18)
            VStack(alignment: .leading, spacing: 2) {
                HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
                    Text(row.headline).font(AppFont.body).fontWeight(row.quiet ? .regular : .medium)
                        .foregroundStyle(row.quiet ? Color.secondary : Color.primary)
                        .fixedSize(horizontal: false, vertical: true)
                    if !row.chip.isEmpty { TonePill(text: row.chip, tone: .quiet) }
                    if !row.state.isEmpty { TonePill(text: row.state, tone: row.state == "Answered" ? .good : .wait) }
                }
                if !row.detail.isEmpty {
                    Text(row.detail).font(AppFont.meta).foregroundStyle(.secondary)
                        .lineLimit(expanded ? nil : 3).fixedSize(horizontal: false, vertical: true)
                        .onTapGesture { expanded.toggle() }
                }
            }
            Spacer(minLength: 0)
            Text(SessionOrder.date(entry.at).map { RelativeTime.text(from: $0, now: now) } ?? "")
                .font(AppFont.meta).foregroundStyle(.tertiary).fixedSize()
        }
        .padding(.horizontal, AppSpacing.xl).padding(.vertical, AppSpacing.lg)
        .textSelection(.enabled)
    }
}
