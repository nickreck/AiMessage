import AgentKit
import SwiftUI

/// The home of the app: the Jobs page in Factory, the Sessions page in Developer. Everything in one place, with the filters
/// and the grouping in view. Needs me is always the first group. Opening something leaves the page; a button on the bar (or ⌘\)
/// comes back.
struct JobsPage: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @FocusState private var searchFocused: Bool

    private let columns = [GridItem(.adaptive(minimum: 250, maximum: 380), spacing: AppSpacing.xl, alignment: .top)]

    private var summary: String {
        let c = model.overallCounts
        let parts = [(c[.needsYou] ?? 0, "need you"), (c[.working] ?? 0, "working"), (c[.finished] ?? 0, "done")]
            .filter { $0.0 > 0 }.map { "\($0.0) \($0.1)" }
        return parts.isEmpty ? "Nothing yet" : parts.joined(separator: " · ")
    }

    var body: some View {
        let layout = model.navLayout
        ScrollViewReader { proxy in
            ScrollView {
                VStack(alignment: .leading, spacing: AppSpacing.xl) {
                    header
                    ListSearchField(text: $model.query, focus: $searchFocused) {
                        if let id = model.selectedID.flatMap({ layout.ids.contains($0) ? $0 : nil }) ?? layout.ids.first { model.openItem(id) }
                    }
                    .frame(maxWidth: 420)
                    NavControls(style: .page)
                    if layout.isEmpty {
                        empty
                    } else {
                        VStack(alignment: .leading, spacing: AppSpacing.section) {
                            ForEach(layout.groups) { group in section(group, hiddenEarlier: layout.hiddenEarlier) }
                        }
                    }
                    if model.developerView {
                        Button("Past sessions…") { model.present(.history) }.buttonStyle(.plain).font(AppFont.meta).foregroundStyle(.secondary)
                    }
                }
                .padding(AppSpacing.wide)
                .frame(maxWidth: 1100, alignment: .topLeading)
                .frame(maxWidth: .infinity)
            }
            .onChange(of: model.selectedID) { _, id in if let id { proxy.scrollTo(id) } }
        }
        .onChange(of: model.focusSearch) { _, on in
            if on {
                searchFocused = true
                model.focusSearch = false
            }
        }
        .onChange(of: searchFocused) { _, on in model.searchActive = on }
        .accessibilityLabel(model.navNoun)
    }

    // MARK: Header

    private var header: some View {
        HStack(alignment: .firstTextBaseline) {
            VStack(alignment: .leading, spacing: 2) {
                Text(model.navNoun).font(.title.weight(.bold))
                Text(summary).font(AppFont.body).foregroundStyle(.secondary)
            }
            Spacer(minLength: 0)
            if model.developerView {
                StartBar()
            } else {
                Button { model.newRequest() } label: {
                    Label("New job", systemImage: "square.and.pencil")
                        .font(.system(size: 13, weight: .semibold))
                        .foregroundStyle(theme.onAccent)
                        .padding(.horizontal, AppSpacing.xl).padding(.vertical, 6)
                        .background(Capsule().fill(theme.accent))
                }
                .buttonStyle(.plain)
                .help(model.tip("New job", "new"))
            }
        }
    }

    // MARK: Groups

    private func section(_ group: NavGroup, hiddenEarlier: Int) -> some View {
        let folded = group.kind == .repo && model.collapsedGroups.contains(group.id)
        return VStack(alignment: .leading, spacing: AppSpacing.lg) {
            if !group.title.isEmpty {
                if group.kind == .repo {
                    Button { model.groupExpanded(group).wrappedValue.toggle() } label: { groupTitle(group, folded: folded) }
                        .buttonStyle(.plain)
                        .appAnimation(AppMotion.expand, value: folded)
                } else {
                    groupTitle(group, folded: false)
                }
            }
            if !folded {
                if model.pageLayout == .cards {
                    LazyVGrid(columns: columns, alignment: .leading, spacing: AppSpacing.xl) {
                        ForEach(group.entries) { e in JobCard(entry: e, selected: model.selectedID == e.id).id(e.id) }
                    }
                } else {
                    VStack(spacing: 2) {
                        ForEach(group.entries) { e in JobRow(entry: e, selected: model.selectedID == e.id).id(e.id) }
                    }
                }
                if group.kind == .earlier, hiddenEarlier > 0 {
                    Button("Show more (\(hiddenEarlier))") { model.earlierShown += RequestList.earlierPage }
                        .buttonStyle(.plain).font(AppFont.meta).foregroundStyle(.secondary)
                }
            }
        }
    }

    private func groupTitle(_ group: NavGroup, folded: Bool) -> some View {
        HStack(spacing: AppSpacing.sm) {
            if group.kind == .repo {
                Image(systemName: "chevron.right").font(.system(size: 9, weight: .bold)).foregroundStyle(.secondary)
                    .rotationEffect(.degrees(folded ? 0 : 90))
            }
            NavGroupTitle(group: group)
            if group.kind != .needsMe {
                Text("\(group.entries.count)").font(.system(size: 11).monospacedDigit()).foregroundStyle(.tertiary)
            }
        }
        .contentShape(Rectangle())
    }

    @ViewBuilder
    private var empty: some View {
        if model.unfilteredCount == 0 {
            EmptyState(symbol: model.developerView ? "terminal" : "list.bullet.clipboard",
                       title: model.developerView ? "No sessions yet" : "No jobs yet",
                       message: model.developerView ? "Start one and it shows up here." : "Describe what you want built and it shows up here.") {
                Button(model.developerView ? "New session" : "New job") { model.startNew() }.buttonStyle(.borderedProminent)
            }
            .frame(maxWidth: .infinity)
            .padding(.vertical, AppSpacing.section)
        } else {
            NavNoMatch().frame(maxWidth: .infinity)
        }
    }
}

// MARK: Cards and rows

private struct JobCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let entry: NavEntry
    let selected: Bool
    @State private var hover = false

    var body: some View {
        Button { model.openItem(entry.id) } label: {
            VStack(alignment: .leading, spacing: AppSpacing.md) {
                HStack {
                    NavMark(entry: entry, size: 34)
                    Spacer(minLength: 0)
                    if entry.needsAttention { NeedsYouDot() }
                }
                Text(entry.title).font(.system(size: 14, weight: .semibold)).lineLimit(2).multilineTextAlignment(.leading)
                if !entry.subtitle.isEmpty {
                    Text(entry.subtitle).font(.system(size: 12)).foregroundStyle(.secondary).lineLimit(1)
                }
                HStack(spacing: AppSpacing.md) {
                    Text(entry.statusLine).font(.system(size: 12))
                        .foregroundStyle(entry.needsMe ? Color.primary : Color.secondary).lineLimit(1)
                    Spacer(minLength: 0)
                    if let spend = model.requestSpend(id: entry.id) {
                        Text(Fmt.dollars(spend)).font(.system(size: 11).monospacedDigit()).foregroundStyle(.secondary)
                    }
                }
            }
            .padding(AppSpacing.xl)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous).fill(Color.primary.opacity(hover ? 0.08 : 0.05)))
            .overlay(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous)
                .strokeBorder(selected ? theme.accent.opacity(0.7) : theme.border, lineWidth: selected ? 2 : 1))
            .opacity(entry.isFinished && !entry.unseenResult ? 0.6 : 1)
            .contentShape(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .contextMenu { NavMenu(entry: entry) }
        .accessibilityLabel(entry.title + ", " + navLine(entry) + (entry.needsAttention ? ", needs you" : ""))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

/// The list layout: one line per item, with the columns lined up.
private struct JobRow: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let entry: NavEntry
    let selected: Bool
    @State private var hover = false

    var body: some View {
        Button { model.openItem(entry.id) } label: {
            HStack(spacing: AppSpacing.xl) {
                NavMark(entry: entry, size: 28)
                Text(entry.title).font(.system(size: 13, weight: .semibold)).lineLimit(1)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Text(entry.subtitle).font(.system(size: 12)).foregroundStyle(.secondary).lineLimit(1)
                    .frame(width: 150, alignment: .leading)
                Text(entry.statusLine).font(.system(size: 12))
                    .foregroundStyle(entry.needsMe ? Color.primary : Color.secondary).lineLimit(1)
                    .frame(width: 200, alignment: .leading)
                Text(RequestList.relativeTime(entry.request?.updatedAt)).font(.system(size: 11)).foregroundStyle(.secondary)
                    .frame(width: 70, alignment: .trailing)
                Text(model.requestSpend(id: entry.id).map(Fmt.dollars) ?? "").font(.system(size: 11).monospacedDigit()).foregroundStyle(.secondary)
                    .frame(width: 60, alignment: .trailing)
                Group { if entry.needsAttention { NeedsYouDot() } else { Color.clear } }.frame(width: 10)
            }
            .padding(.horizontal, AppSpacing.lg).padding(.vertical, 6)
            .background(RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
                .fill(selected ? theme.accent.opacity(0.2) : (hover ? Color.primary.opacity(0.06) : Color.clear)))
            .opacity(entry.isFinished && !entry.unseenResult ? 0.6 : 1)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .contextMenu { NavMenu(entry: entry) }
        .accessibilityLabel(entry.title + ", " + navLine(entry) + (entry.needsAttention ? ", needs you" : ""))
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}
