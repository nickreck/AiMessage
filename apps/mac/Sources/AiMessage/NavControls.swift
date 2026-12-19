import AgentKit
import SwiftUI

/// The filter and group controls of the page, the switcher list and the quick switcher: what you are looking at, what is
/// narrowing it, and how it is grouped, all in view. Show (with counts), then the project chips, then a line that says what is
/// filtered and clears it.
struct NavControls: View {
    enum Style { case page, compact }

    @EnvironmentObject var model: AppModel
    var style = Style.page
    /// The cards and list toggle belongs to the page only.
    var showsLayout = true

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            HStack(spacing: AppSpacing.xl) {
                ShowSegments(compact: style == .compact)
                Spacer(minLength: 0)
                if style == .compact { ProjectMenu() }
                GroupMenu()
                if showsLayout && style == .page { LayoutToggle() }
            }
            if style == .page { ProjectChips() }
            ActiveFilters()
        }
    }
}

// MARK: Show

/// All, Needs me, Working, Done: one segmented control, each with how many it would list.
private struct ShowSegments: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let compact: Bool

    var body: some View {
        let counts = model.stateCounts
        HStack(spacing: 2) {
            ForEach(NavStateFilter.allCases, id: \.self) { f in
                let on = model.stateFilter == f
                Button { model.stateFilter = f } label: {
                    HStack(spacing: AppSpacing.xs) {
                        Text(f.title).font(AppFont.system(size: 12, weight: on ? .semibold : .regular))
                        if let n = counts[f] {
                            Text("\(n)").font(AppFont.system(size: 11).monospacedDigit())
                                .foregroundStyle(on ? theme.onAccent.opacity(0.85) : (f == .needsYou && n > 0 ? theme.accent : Color.secondary))
                        }
                    }
                    .padding(.horizontal, compact ? AppSpacing.md : AppSpacing.lg).padding(.vertical, 4)
                    .foregroundStyle(on ? theme.onAccent : Color.primary)
                    .background(Capsule().fill(on ? theme.accent : Color.clear))
                    .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(f.title), \(counts[f] ?? 0)")
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
        .padding(2)
        .background(Capsule().fill(Color.primary.opacity(0.07)))
        .appAnimation(AppMotion.select, value: model.stateFilter)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Show")
    }
}

// MARK: Project

/// One chip per project (repo in Developer) with its count, one line that scrolls; none when there is only one to choose.
private struct ProjectChips: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        let projects = model.projectCounts
        if projects.count > 1 || !model.projectFilter.isEmpty {
            ScrollView(.horizontal) {
                HStack(spacing: AppSpacing.md) {
                    NavChip(title: "All \(model.developerView ? "repos" : "projects")", count: nil, selected: model.projectFilter.isEmpty) {
                        model.projectFilter = ""
                    }
                    ForEach(projects, id: \.repo) { p in
                        NavChip(title: model.projectTitle(p.repo), count: p.count, selected: model.projectFilter == p.repo) {
                            model.projectFilter = model.projectFilter == p.repo ? "" : p.repo
                        }
                    }
                }
                .padding(.vertical, 2).padding(.horizontal, 4)
            }
            .scrollIndicators(.hidden)
        }
    }
}

struct NavChip: View {
    @Environment(\.appTheme) private var theme
    let title: String
    let count: Int?
    let selected: Bool
    let action: () -> Void
    @State private var hover = false

    var body: some View {
        Button(action: action) {
            HStack(spacing: AppSpacing.xs) {
                Text(title).font(AppFont.system(size: 12, weight: selected ? .semibold : .regular)).lineLimit(1)
                if let count { Text("\(count)").font(AppFont.system(size: 11).monospacedDigit()).foregroundStyle(.secondary) }
            }
            .padding(.horizontal, AppSpacing.lg).padding(.vertical, 4)
            .background(Capsule().fill(selected ? theme.accent.opacity(0.2) : Color.primary.opacity(hover ? 0.09 : 0.05)))
            .overlay(Capsule().strokeBorder(selected ? theme.accent.opacity(0.7) : Color.clear, lineWidth: 1))
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .onHover { hover = $0 }
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

/// The project as a menu, for the narrow popover.
private struct ProjectMenu: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        let projects = model.projectCounts
        if projects.count > 1 || !model.projectFilter.isEmpty {
            Menu {
                Button { model.projectFilter = "" } label: {
                    if model.projectFilter.isEmpty { Label("All", systemImage: "checkmark") } else { Text("All") }
                }
                ForEach(projects, id: \.repo) { p in
                    Button { model.projectFilter = p.repo } label: {
                        let t = "\(model.projectTitle(p.repo)) (\(p.count))"
                        if model.projectFilter == p.repo { Label(t, systemImage: "checkmark") } else { Text(t) }
                    }
                }
            } label: {
                Label(model.projectFilter.isEmpty ? NavGrouping.project.title(developer: model.developerView) : model.projectTitle(model.projectFilter),
                      systemImage: "folder")
                    .font(AppFont.system(size: 12)).lineLimit(1)
            }
            .menuStyle(.borderlessButton).fixedSize()
            .help("Show one \(model.developerView ? "repo" : "project")")
        }
    }
}

// MARK: Group and layout

private struct GroupMenu: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        Menu {
            Picker("Group by", selection: $model.grouping) {
                ForEach(NavGrouping.allCases, id: \.self) { Text($0.title(developer: model.developerView)).tag($0) }
            }
            .pickerStyle(.inline)
        } label: {
            Label("Group: \(model.grouping.title(developer: model.developerView))", systemImage: "rectangle.3.group")
                .font(AppFont.system(size: 12))
        }
        .menuStyle(.borderlessButton).fixedSize()
        .help("Group the list. Needs me always comes first.")
        .accessibilityLabel("Group by")
        .accessibilityValue(model.grouping.title(developer: model.developerView))
    }
}

private struct LayoutToggle: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme

    var body: some View {
        HStack(spacing: 2) {
            ForEach([(NavPageLayout.cards, "square.grid.2x2", "Cards"), (NavPageLayout.list, "list.bullet", "List")], id: \.0) { layout, symbol, name in
                let on = model.pageLayout == layout
                Button { model.pageLayout = layout } label: {
                    Image(systemName: symbol).font(AppFont.system(size: 12, weight: .medium))
                        .frame(width: 28, height: 22)
                        .foregroundStyle(on ? theme.onAccent : Color.primary)
                        .background(Capsule().fill(on ? theme.accent : Color.clear))
                        .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .help(name)
                .accessibilityLabel(name)
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
        .padding(2)
        .background(Capsule().fill(Color.primary.opacity(0.07)))
    }
}

// MARK: What is filtered

/// "Showing 4 of 12", a removable chip for each filter that is on, and Clear all. Nothing when nothing is filtered.
private struct ActiveFilters: View {
    @EnvironmentObject var model: AppModel

    private var shown: Int {
        let layout = model.navLayout
        return layout.ids.count + layout.hidden
    }

    var body: some View {
        if model.filtersActive || !model.query.trimmingCharacters(in: .whitespaces).isEmpty {
            HStack(spacing: AppSpacing.md) {
                Text("Showing \(shown) of \(model.unfilteredCount)")
                    .font(AppFont.system(size: 12)).foregroundStyle(.secondary)
                if model.stateFilter != .all {
                    removable(model.stateFilter.title) { model.stateFilter = .all }
                }
                if !model.projectFilter.isEmpty {
                    removable(model.projectTitle(model.projectFilter)) { model.projectFilter = "" }
                }
                Button("Clear all") { model.clearFilters(); model.query = "" }
                    .buttonStyle(.link).font(AppFont.system(size: 12))
                Spacer(minLength: 0)
            }
        }
    }

    private func removable(_ title: String, remove: @escaping () -> Void) -> some View {
        Button(action: remove) {
            HStack(spacing: AppSpacing.xs) {
                Text(title).font(AppFont.system(size: 12))
                Image(systemName: "xmark").font(AppFont.system(size: 9, weight: .bold))
            }
            .padding(.horizontal, AppSpacing.md).padding(.vertical, 3)
            .background(Capsule().fill(Color.primary.opacity(0.08)))
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .help("Remove this filter")
        .accessibilityLabel("Remove filter \(title)")
    }
}
