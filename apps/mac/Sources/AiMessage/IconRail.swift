import AgentKit
import AppKit
import SwiftUI

/// The Factory view's left column: a slim rail of icons. Home, Needs you, Projects and History on top, one ring per request
/// in progress in the middle, Analytics and Settings at the bottom. Its width is fixed, so nothing in it changes the layout.
/// With `expanded` the same column is drawn 260pt wide with labels, as an overlay over the page (RootView): the icons keep
/// their places, so opening it covers the page behind it and moves nothing.
struct IconRail: View {
    static let width: CGFloat = 60
    static let expandedWidth: CGFloat = 260
    fileprivate static let rowWidth: CGFloat = expandedWidth - 20

    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    var expanded = false
    @FocusState private var focus: String?

    var body: some View {
        VStack(spacing: 0) {
            VStack(spacing: AppSpacing.xs) {
                ForEach(ShellPage.allCases, id: \.self) { page in
                    RailButton(id: SidebarID.page(page), symbol: page.symbol, title: page.title,
                               badge: page == .needs ? RailItems.badge(model.needsYouCount) : nil, expanded: expanded, focus: $focus)
                }
            }
            .padding(.top, AppSpacing.lg)
            .padding(.bottom, AppSpacing.md)
            RailDivider()
            ScrollView {
                VStack(spacing: AppSpacing.xs) {
                    ForEach(RailItems.items(groups: model.requestGroups)) { item in
                        RequestRingButton(item: item, expanded: expanded, focus: $focus)
                    }
                }
                .padding(.vertical, AppSpacing.md)
                .frame(maxWidth: .infinity)
            }
            .scrollIndicators(.hidden)
            RailDivider()
            VStack(spacing: AppSpacing.xs) {
                RailButton(symbol: "chart.xyaxis.line", title: "Analytics", tip: model.tip("Analytics", "analytics"), expanded: expanded, focus: $focus) { model.present(.analytics) }
                RailButton(symbol: "gearshape", title: "Settings", tip: model.tip("Settings", "settings"), expanded: expanded, focus: $focus) { model.openSettings?() }
            }
            .padding(.top, AppSpacing.md)
            .padding(.bottom, AppSpacing.lg)
        }
        .frame(width: expanded ? Self.expandedWidth : Self.width)
        .frame(maxHeight: .infinity)
        .background(background)
        .clipped()
        .overlay(alignment: .trailing) { Rectangle().fill(theme.border).frame(width: 1) }
        .shadow(color: .black.opacity(expanded ? 0.18 : 0), radius: 12, x: 2, y: 0)
        // One hover region for the rail and the panel: this is the same view at either width, so the pointer moving from the rail
        // onto the panel never leaves it.
        .onHover { model.railHover.pointer(inside: $0, who: "rail") }
        .onChange(of: focus) { _, id in model.railHover.focus(id != nil) }
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Navigation")
    }

    /// Opaque at every width, also while it slides, so nothing behind the panel shows through.
    private var background: some View {
        Rectangle().fill(theme.isSystem ? Color(nsColor: .windowBackgroundColor) : theme.surface)
    }
}

private struct RailDivider: View {
    @Environment(\.appTheme) private var theme
    var body: some View {
        Rectangle().fill(theme.border).frame(height: 1).padding(.horizontal, AppSpacing.xl)
    }
}

/// The highlight behind a rail icon (or, expanded, its whole row): the accent tint when selected, a wash when the pointer is over it.
private struct RailHighlight: View {
    @EnvironmentObject var model: AppModel
    let selected: Bool
    let hovering: Bool

    var body: some View {
        RoundedRectangle(cornerRadius: AppRadius.field, style: .continuous)
            .fill(selected ? model.theme.accent.opacity(0.28) : (hovering ? Color.primary.opacity(0.06) : Color.clear))
            .appAnimation(AppMotion.select, value: selected)
            .appAnimation(AppMotion.hover, value: hovering)
    }
}

/// The red count on Needs you.
private struct RailBadge: View {
    @Environment(\.appTheme) private var theme
    let text: String

    var body: some View {
        Text(text)
            .font(.system(size: 10, weight: .semibold).monospacedDigit())
            .padding(.horizontal, 5).padding(.vertical, 1)
            .foregroundStyle(theme.onAccent)
            .background(theme.bad, in: Capsule())
            .fixedSize()
            .accessibilityHidden(true)
    }
}

/// A page (selected like a sidebar row) or an action (Analytics, Settings) as one icon, with its name beside it when expanded.
private struct RailButton: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    var id: String?
    let symbol: String
    let title: String
    var badge: String?
    var tip: String?
    var action: (() -> Void)?
    let expanded: Bool
    var focus: FocusState<String?>.Binding
    @State private var hovering = false

    init(id: String, symbol: String, title: String, badge: String? = nil, expanded: Bool, focus: FocusState<String?>.Binding) {
        self.id = id
        self.symbol = symbol
        self.title = title
        self.badge = badge
        self.expanded = expanded
        self.focus = focus
    }

    init(symbol: String, title: String, tip: String, expanded: Bool, focus: FocusState<String?>.Binding, action: @escaping () -> Void) {
        self.symbol = symbol
        self.title = title
        self.tip = tip
        self.expanded = expanded
        self.focus = focus
        self.action = action
    }

    var body: some View {
        let selected = id.map { model.selectedID == $0 } ?? false
        Button {
            if let id { model.openItem(id) } else { action?() }
        } label: {
            HStack(spacing: 0) {
                Image(systemName: symbol)
                    .font(.system(size: 16, weight: .regular))
                    .foregroundStyle(selected ? theme.accent : Color.secondary)
                    .frame(width: 40, height: 36)
                    .overlay(alignment: .topTrailing) {
                        if let badge, !expanded { RailBadge(text: badge).offset(x: 3, y: -1) }
                    }
                if expanded {
                    Text(title).font(.system(size: 13, weight: selected ? .semibold : .regular)).lineLimit(1)
                        .foregroundStyle(selected ? theme.accent : Color.primary)
                    Spacer(minLength: AppSpacing.md)
                    if let badge { RailBadge(text: badge).padding(.trailing, AppSpacing.lg) }
                }
            }
            .frame(width: expanded ? IconRail.rowWidth : 40, height: 36, alignment: .leading)
            .background(RailHighlight(selected: selected, hovering: hovering))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .focused(focus, equals: id ?? title)
        .onHover { hovering = $0 }
        .help(tip ?? title)
        .accessibilityLabel(badge == nil ? title : "\(title), \(model.needsYouCount) waiting for you")
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

/// One request in progress: a progress ring with a letter or a bolt in the middle, and a red dot when it needs you.
/// Expanded, its title and where it stands sit beside the ring.
private struct RequestRingButton: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let item: RailItem
    let expanded: Bool
    var focus: FocusState<String?>.Binding
    @State private var hovering = false

    var body: some View {
        let selected = model.selectedID == item.id || model.open?.workID.map { SidebarID.work($0) == item.id } == true
        Button { model.openItem(item.id) } label: {
            HStack(spacing: 0) {
                ring(selected: selected)
                    .frame(width: 44, height: 42)
                if expanded {
                    VStack(alignment: .leading, spacing: 1) {
                        Text(item.title).font(.system(size: 13, weight: selected ? .semibold : .medium)).lineLimit(1)
                            .foregroundStyle(selected ? theme.accent : Color.primary)
                        if !item.status.isEmpty {
                            Text(item.status).font(AppFont.meta).foregroundStyle(.secondary).lineLimit(1).truncationMode(.tail)
                        }
                    }
                    Spacer(minLength: AppSpacing.md)
                    if item.needsYou > 0 { RailBadge(text: "\(item.needsYou)").padding(.trailing, AppSpacing.lg) }
                }
            }
            .frame(width: expanded ? IconRail.rowWidth : 44, height: 42, alignment: .leading)
            .background(RailHighlight(selected: selected, hovering: hovering).padding(expanded ? 0 : 3))
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .focused(focus, equals: item.id)
        .onHover { hovering = $0 }
        .help(tooltip)
        .contextMenu { menu }
        .accessibilityLabel(item.title)
        .accessibilityValue(item.needsYou > 0 ? "\(item.status), \(item.needsYou) waiting for you" : item.status)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private func ring(selected: Bool) -> some View {
        ZStack {
            Circle().stroke(Color.primary.opacity(0.14), lineWidth: 3)
            if let progress = item.progress {
                Circle().trim(from: 0, to: max(0.02, progress))
                    .stroke(theme.accent, style: StrokeStyle(lineWidth: 3, lineCap: .round))
                    .rotationEffect(.degrees(-90))
            }
            if item.isFast {
                Image(systemName: "bolt.fill").font(.system(size: 11, weight: .semibold)).foregroundStyle(theme.accent)
            } else {
                Text(item.monogram).font(.system(size: 13, weight: .semibold, design: .rounded))
                    .foregroundStyle(selected ? theme.accent : Color.primary)
            }
        }
        .padding(5)
        .frame(width: 38, height: 38)
        .overlay(alignment: .topTrailing) {
            if item.showsDot {
                Circle().fill(theme.bad).frame(width: 9, height: 9)
                    .overlay(Circle().stroke(theme.isSystem ? Color(nsColor: .windowBackgroundColor) : theme.surface, lineWidth: 1.5))
                    .offset(x: 3, y: -2)
                    .accessibilityHidden(true)
            }
        }
    }

    /// The project the request belongs to (its name; the tooltip shows its title).
    private var projectName: String? {
        let name: String
        if let id = SidebarID.workID(item.id), let work = model.workItem(id) { name = work.repo }
        else { name = model.fastLane.first(where: { $0.id == item.id })?.project ?? "" }
        return name.isEmpty ? nil : name
    }

    private var tooltip: String {
        var lines = [item.title, item.status]
        if let project = projectName { lines.append("Project: " + model.projectTitle(project)) }
        if let spend = model.requestSpend(id: item.id) { lines.append(Fmt.dollars(spend)) }
        return lines.filter { !$0.isEmpty }.joined(separator: "\n")
    }

    @ViewBuilder
    private var menu: some View {
        if let id = SidebarID.workID(item.id), let work = model.workItem(id) {
            WorkMenu(work: work)
        } else if let fast = model.fastLane.first(where: { $0.id == item.id }) {
            FastLaneMenu(item: fast)
        }
    }
}

extension AppModel {
    /// What a request has cost so far across its agents; nil when nothing was priced.
    func requestSpend(id: String) -> Double? {
        if let workID = SidebarID.workID(id) {
            let costs = sessions.filter { $0.workID == workID }.compactMap { stats[$0.id]?.costUSD }
            return costs.isEmpty ? nil : costs.reduce(0, +)
        }
        return stats[id]?.costUSD
    }
}

/// Actions for a fast lane request: it is a quick agent run, so closing it is the one real action.
struct FastLaneMenu: View {
    @EnvironmentObject var model: AppModel
    let item: FastLaneItem

    var body: some View {
        Button("Open") { model.openSession(item.id) }
        if let url = model.session(item.id).flatMap({ $0.prURL.isEmpty ? nil : URL(string: $0.prURL) }) {
            Button("Open Deliverable") { NSWorkspace.shared.open(url) }
        }
        Divider()
        Button("Close") { model.close(item.id) }
    }
}

/// The rail, over the page: the narrow column, widening into the labelled panel while it is open. A view of its own so it redraws when the hover state changes.
struct RailOverlay: View {
    @ObservedObject var hover: RailHoverController

    var body: some View {
        // One view that widens: an opaque panel sliding out over the page, never a second view fading in over the rail.
        IconRail(expanded: hover.expanded)
            .appAnimation(AppMotion.expand, value: hover.expanded)
    }
}

/// Opens the rail's wide panel when the pointer rests on the rail and closes it a moment after the pointer leaves
/// (the timing is `RailHover` in AgentKit). It stays open while the keyboard focus is in the rail and while a menu or popover
/// is showing: the rail's right-click menus and any popover send the app-wide tracking notifications observed here.
@MainActor
final class RailHoverController: ObservableObject {
    @Published private(set) var expanded = false
    private var state = RailHover()
    private var wake: Task<Void, Never>?

    init() {
        let center = NotificationCenter.default
        let watch: [(Notification.Name, Bool)] = [(NSMenu.didBeginTrackingNotification, true), (NSMenu.didEndTrackingNotification, false),
                                                   (NSPopover.willShowNotification, true), (NSPopover.didCloseNotification, false)]
        for (name, on) in watch {
            // The controller lives as long as the app, so the observers are never removed.
            _ = center.addObserver(forName: name, object: nil, queue: .main) { [weak self] _ in
                MainActor.assumeIsolated { self?.hold(on) }
            }
        }
    }

    func pointer(inside: Bool, who: String = "rail") {
        RailDebug.log("hover \(inside ? "enter" : "exit") \(who)")
        state.pointer(inside: inside, at: now, region: who); sync()
    }
    func focus(_ on: Bool) { state.focus(on, at: now); sync() }
    func hold(_ on: Bool) { state.hold(on, at: now); sync() }

    private var now: Double { ProcessInfo.processInfo.systemUptime }

    /// Publishes the state and sets one wake-up for the next delay that runs out.
    private func sync() {
        if expanded != state.expanded { expanded = state.expanded; RailDebug.log(expanded ? "PANEL OPEN" : "PANEL CLOSE") }
        wake?.cancel()
        guard let deadline = state.deadline else { return }
        let wait = max(0, deadline - now)
        wake = Task { @MainActor [weak self] in
            try? await Task.sleep(for: .seconds(wait))
            guard !Task.isCancelled, let self else { return }
            self.state.tick(at: self.now)
            self.sync()
        }
    }
}
