import AgentKit
import SwiftUI

/// The Factory view's left column: a slim rail of icons. Home, Needs you, Projects and History on top, one ring per request
/// in progress in the middle, Analytics and Settings at the bottom. Its width is fixed, so nothing in it changes the layout.
struct IconRail: View {
    static let width: CGFloat = 60
    private static let button: CGFloat = 40

    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme

    var body: some View {
        VStack(spacing: 0) {
            VStack(spacing: AppSpacing.xs) {
                ForEach(ShellPage.allCases, id: \.self) { page in
                    RailButton(id: SidebarID.page(page), symbol: page.symbol, title: page.title,
                               badge: page == .needs ? RailItems.badge(model.needsYouCount) : nil)
                }
            }
            .padding(.top, AppSpacing.lg)
            .padding(.bottom, AppSpacing.md)
            RailDivider()
            ScrollView {
                VStack(spacing: AppSpacing.xs) {
                    ForEach(RailItems.items(groups: model.requestGroups)) { item in
                        RequestRingButton(item: item)
                    }
                }
                .padding(.vertical, AppSpacing.md)
                .frame(maxWidth: .infinity)
            }
            .scrollIndicators(.hidden)
            RailDivider()
            VStack(spacing: AppSpacing.xs) {
                RailButton(symbol: "chart.xyaxis.line", title: "Analytics", tip: model.tip("Analytics", "analytics")) { model.present(.analytics) }
                RailButton(symbol: "gearshape", title: "Settings", tip: model.tip("Settings", "settings")) { model.openSettings?() }
            }
            .padding(.top, AppSpacing.md)
            .padding(.bottom, AppSpacing.lg)
        }
        .frame(width: Self.width)
        .frame(maxHeight: .infinity)
        .background(theme.isSystem ? Color.clear : theme.surface)
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Navigation")
    }
}

private struct RailDivider: View {
    @Environment(\.appTheme) private var theme
    var body: some View {
        Rectangle().fill(theme.border).frame(height: 1).padding(.horizontal, AppSpacing.xl)
    }
}

/// The highlight behind a rail icon: the accent tint when selected, a wash when the pointer is over it.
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

/// A page (selected like a sidebar row) or an action (Analytics, Settings) as one icon.
private struct RailButton: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    var id: String?
    let symbol: String
    let title: String
    var badge: String?
    var tip: String?
    var action: (() -> Void)?
    @State private var hovering = false

    init(id: String, symbol: String, title: String, badge: String? = nil) {
        self.id = id
        self.symbol = symbol
        self.title = title
        self.badge = badge
    }

    init(symbol: String, title: String, tip: String, action: @escaping () -> Void) {
        self.symbol = symbol
        self.title = title
        self.tip = tip
        self.action = action
    }

    var body: some View {
        let selected = id.map { model.selectedID == $0 } ?? false
        Button {
            if let id { model.openItem(id) } else { action?() }
        } label: {
            Image(systemName: symbol)
                .font(.system(size: 16, weight: .regular))
                .foregroundStyle(selected ? theme.accent : Color.secondary)
                .frame(width: 40, height: 36)
                .background(RailHighlight(selected: selected, hovering: hovering))
                .overlay(alignment: .topTrailing) {
                    if let badge {
                        Text(badge)
                            .font(.system(size: 10, weight: .semibold).monospacedDigit())
                            .padding(.horizontal, 5).padding(.vertical, 1)
                            .foregroundStyle(theme.onAccent)
                            .background(theme.bad, in: Capsule())
                            .fixedSize()
                            .offset(x: 3, y: -1)
                            .accessibilityHidden(true)
                    }
                }
                .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .help(tip ?? title)
        .accessibilityLabel(badge == nil ? title : "\(title), \(model.needsYouCount) waiting for you")
        .accessibilityAddTraits(selected ? .isSelected : [])
    }
}

/// One request in progress: a progress ring with a letter or a bolt in the middle, and a red dot when it needs you.
private struct RequestRingButton: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let item: RailItem
    @State private var hovering = false

    var body: some View {
        let selected = model.selectedID == item.id || model.open?.workID.map { SidebarID.work($0) == item.id } == true
        Button { model.openItem(item.id) } label: {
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
            .background(RailHighlight(selected: selected, hovering: hovering).padding(-3))
            .overlay(alignment: .topTrailing) {
                if item.showsDot {
                    Circle().fill(theme.bad).frame(width: 9, height: 9)
                        .overlay(Circle().stroke(theme.isSystem ? Color(nsColor: .windowBackgroundColor) : theme.surface, lineWidth: 1.5))
                        .offset(x: 3, y: -2)
                        .accessibilityHidden(true)
                }
            }
            .frame(width: 44, height: 42)
            .contentShape(Rectangle())
        }
        .buttonStyle(.plain)
        .onHover { hovering = $0 }
        .help(tooltip)
        .contextMenu { menu }
        .accessibilityLabel(item.title)
        .accessibilityValue(item.needsYou > 0 ? "\(item.status), \(item.needsYou) waiting for you" : item.status)
        .accessibilityAddTraits(selected ? .isSelected : [])
    }

    private var tooltip: String {
        var lines = [item.title, item.status]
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
