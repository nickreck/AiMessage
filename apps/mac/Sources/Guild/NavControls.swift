import AgentKit
import SwiftUI

/// The filter and group controls of the page, the bar's filter panel and the quick switcher: what you are looking at, what is
/// narrowing it, and how it is grouped or sorted, all in view. Kind and Show (with counts), then the project chips, then a line
/// that says what is filtered and clears it.
struct NavControls: View {
    /// The page and the quick switcher group; the panel lists flat, in a sort, so it has a sort menu and no grouping.
    enum Style { case page, panel }

    @EnvironmentObject var model: AppModel
    var style = Style.page
    /// The cards and list toggle belongs to the page only.
    var showsLayout = true

    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.lg) {
            if style == .panel {
                VStack(alignment: .leading, spacing: AppSpacing.md) {
                    KindSegments()
                    WhoseSegments()
                    ShowSegments(compact: true)
                    PeopleChips()
                    HStack(spacing: AppSpacing.xl) {
                        ProjectMenu()
                        SortMenu()
                        Spacer(minLength: 0)
                    }
                }
            } else {
                HStack(spacing: AppSpacing.xl) {
                    KindSegments()
                    WhoseSegments()
                    ShowSegments(compact: false)
                    Spacer(minLength: 0)
                    GroupMenu()
                    if showsLayout { LayoutToggle() }
                }
                ProjectChips()
                PeopleChips()
            }
            ActiveFilters()
        }
    }
}

// MARK: Show

/// One segmented capsule: a title and a count for each choice, the chosen one filled.
private struct Segments<Value: Hashable>: View {
    @Environment(\.appTheme) private var theme
    let label: String
    let items: [(value: Value, title: String, count: Int?, highlight: Bool)]
    @Binding var selection: Value
    var compact = false

    var body: some View {
        HStack(spacing: 2) {
            ForEach(items, id: \.value) { item in
                let on = selection == item.value
                Button { selection = item.value } label: {
                    HStack(spacing: AppSpacing.xs) {
                        Text(item.title).font(AppFont.system(size: 12, weight: on ? .semibold : .regular))
                        if let n = item.count {
                            Text("\(n)").font(AppFont.system(size: 11).monospacedDigit())
                                .foregroundStyle(on ? theme.onAccent.opacity(0.85) : (item.highlight && n > 0 ? theme.accent : Color.secondary))
                        }
                    }
                    .padding(.horizontal, compact ? AppSpacing.md : AppSpacing.lg).padding(.vertical, 4)
                    .foregroundStyle(on ? theme.onAccent : Color.primary)
                    .background(Capsule().fill(on ? theme.accent : Color.clear))
                    .contentShape(Capsule())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(item.title), \(item.count ?? 0)")
                .accessibilityAddTraits(on ? .isSelected : [])
            }
        }
        .padding(2)
        .background(Capsule().fill(Color.primary.opacity(0.07)))
        .appAnimation(AppMotion.select, value: selection)
        .accessibilityElement(children: .contain)
        .accessibilityLabel(label)
    }
}

/// All, Needs me, Working, Done: each with how many it would list.
private struct ShowSegments: View {
    @EnvironmentObject var model: AppModel
    let compact: Bool

    var body: some View {
        let counts = model.stateCounts
        Segments(label: "Show", items: NavStateFilter.allCases.map { ($0, $0.title, counts[$0], $0 == .needsYou) },
                 selection: $model.stateFilter, compact: compact)
    }
}

/// All, Jobs, Tasks: each with how many it would list.
private struct KindSegments: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        let counts = model.kindCounts
        Segments(label: "Kind", items: NavKindFilter.allCases.map { ($0, $0.title, counts[$0], false) },
                 selection: $model.kindFilter, compact: true)
    }
}

/// All, Mine, Others: each with how many it would list. Only when teammates' items are listed, or the filter is set.
private struct WhoseSegments: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        let counts = model.ownerCounts
        if !model.teammates.isEmpty || model.ownerFilter != .all {
            Segments(label: "Whose", items: NavOwnerFilter.allCases.map { ($0, $0.title, counts[$0], false) },
                     selection: $model.ownerFilter, compact: true)
        }
    }
}

/// How the bar and its panel order the pills.
private struct SortMenu: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        Menu {
            Picker("Sort by", selection: $model.barSort) {
                ForEach(NavSort.allCases, id: \.self) { Text($0.title).tag($0) }
            }
            .pickerStyle(.inline)
        } label: {
            Label("Sort: \(model.barSort.title)", systemImage: "arrow.up.arrow.down").font(AppFont.system(size: 12)).lineLimit(1)
        }
        .menuStyle(.borderlessButton).fixedSize()
        .help("Sort the pills and this list")
        .accessibilityLabel("Sort by")
        .accessibilityValue(model.barSort.title)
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
                    NavChip(title: "All projects", count: nil, selected: model.projectFilter.isEmpty) {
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

/// One chip per other person with their count, one line that scrolls; none until there are two to choose from.
private struct PeopleChips: View {
    @EnvironmentObject var model: AppModel

    private func selected(_ login: String) -> Bool { model.personFilter.caseInsensitiveCompare(login) == .orderedSame }

    var body: some View {
        let people = model.people
        if people.count > 1 || !model.personFilter.isEmpty {
            ScrollView(.horizontal) {
                HStack(spacing: AppSpacing.md) {
                    NavChip(title: "Everyone", count: nil, selected: model.personFilter.isEmpty) {
                        model.personFilter = ""
                    }
                    ForEach(people, id: \.login) { p in
                        NavChip(title: p.login, count: p.count, selected: selected(p.login)) {
                            model.personFilter = selected(p.login) ? "" : p.login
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
                Label(model.projectFilter.isEmpty ? NavGrouping.project.title : model.projectTitle(model.projectFilter),
                      systemImage: "folder")
                    .font(AppFont.system(size: 12)).lineLimit(1)
            }
            .menuStyle(.borderlessButton).fixedSize()
            .help("Show one project")
        }
    }
}

// MARK: Group and layout

private struct GroupMenu: View {
    @EnvironmentObject var model: AppModel

    var body: some View {
        Menu {
            Picker("Group by", selection: $model.grouping) {
                ForEach(NavGrouping.allCases, id: \.self) { Text($0.title).tag($0) }
            }
            .pickerStyle(.inline)
        } label: {
            Label("Group: \(model.grouping.title)", systemImage: "rectangle.3.group")
                .font(AppFont.system(size: 12))
        }
        .menuStyle(.borderlessButton).fixedSize()
        .help("Group the list. Needs me always comes first.")
        .accessibilityLabel("Group by")
        .accessibilityValue(model.grouping.title)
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

    private var shown: Int { model.navSnapshot.matches.count }

    var body: some View {
        if model.filtersActive || !model.query.trimmingCharacters(in: .whitespaces).isEmpty {
            HStack(spacing: AppSpacing.md) {
                Text("Showing \(shown) of \(model.unfilteredCount)")
                    .font(AppFont.system(size: 12)).foregroundStyle(.secondary)
                if model.kindFilter != .all {
                    removable(model.kindFilter.title) { model.kindFilter = .all }
                }
                if !model.personFilter.isEmpty {
                    removable(model.personFilter) { model.ownerFilter = .all }
                } else if model.ownerFilter != .all {
                    removable(model.ownerFilter.title) { model.ownerFilter = .all }
                }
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
