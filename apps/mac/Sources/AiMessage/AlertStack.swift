import AgentKit
import SwiftUI

/// In-app notices, top right under the toolbar: what needs you, and what finished. A click opens it; they fade on their own.
struct AlertStack: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        VStack(alignment: .trailing, spacing: AppSpacing.md) {
            ForEach(model.alerts) { alert in
                AlertCard(alert: alert)
                    .transition(reduceMotion ? .opacity : .move(edge: .trailing).combined(with: .opacity))
            }
        }
        .padding(.top, AppSpacing.xl).padding(.trailing, AppSpacing.xl)
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topTrailing)
        .allowsHitTesting(!model.alerts.isEmpty)
    }
}

private struct AlertCard: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    let alert: AppAlert
    @State private var hover = false

    private var tint: Color { alert.kind == .needsMe ? theme.wait : theme.good }
    private var symbol: String { alert.kind == .needsMe ? "bell.badge.fill" : "checkmark.circle.fill" }

    var body: some View {
        HStack(alignment: .top, spacing: AppSpacing.lg) {
            Image(systemName: symbol).font(AppFont.system(size: 18)).foregroundStyle(tint).frame(width: 24)
            VStack(alignment: .leading, spacing: 2) {
                Text(alert.title).font(AppFont.system(size: 13, weight: .semibold)).lineLimit(2)
                Text(alert.body).font(AppFont.system(size: 12)).foregroundStyle(.secondary).lineLimit(2)
            }
            Spacer(minLength: AppSpacing.md)
            Button { model.dismissAlert(alert.id) } label: {
                Image(systemName: "xmark").font(AppFont.system(size: 10, weight: .semibold)).padding(AppSpacing.xs)
            }
            .buttonStyle(.plain).foregroundStyle(.secondary).opacity(hover ? 1 : 0.5)
            .help("Dismiss").accessibilityLabel("Dismiss")
        }
        .padding(AppSpacing.xl)
        .zoomedFrame(width: 320, alignment: .leading)
        .background(.regularMaterial, in: RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        .overlay(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous).strokeBorder(theme.border, lineWidth: 1))
        .shadow(color: .black.opacity(0.25), radius: 10, y: 3)
        .contentShape(RoundedRectangle(cornerRadius: AppRadius.card, style: .continuous))
        .onHover { hover = $0 }
        .onTapGesture { model.openAlert(alert) }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("\(alert.title), \(alert.body)")
        .accessibilityAddTraits(.isButton)
        .accessibilityHint("Opens it")
    }
}
