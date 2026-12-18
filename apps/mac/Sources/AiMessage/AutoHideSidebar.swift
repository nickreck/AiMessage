import AgentKit
import AppKit
import SwiftUI

/// The Factory view's auto-hidden sidebar: a thin hover strip on the window's left edge and, over the content, the
/// same `Rail` sliding in at a fixed width. It is an overlay, so showing it never changes the split view's layout.
struct AutoHideSidebar: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var reveal = SidebarReveal()
    @State private var timer: Task<Void, Never>?
    @State private var keyHold = false
    @State private var keyTimer: Task<Void, Never>?
    @State private var menuTracking = false
    @State private var popovers = 0

    private static let stripWidth: CGFloat = 6
    private static let keyHold: Duration = .seconds(1.6)

    var body: some View {
        let theme = model.theme
        let shown = reveal.visible && model.sidebarAutoHidden
        ZStack(alignment: .leading) {
            // Hidden panel stays mounted (so search focus and list state survive) but off screen, inert and silent.
            Rail()
                .frame(width: AppLayout.sidebarIdeal)
                .frame(maxHeight: .infinity)
                .background(theme.isSystem ? AnyShapeStyle(.regularMaterial) : AnyShapeStyle(theme.surface))
                .overlay(alignment: .trailing) { Rectangle().fill(theme.border).frame(width: 1) }
                .shadow(color: .black.opacity(shown ? 0.18 : 0), radius: 10, x: 2)
                .offset(x: shown || reduceMotion ? 0 : -(AppLayout.sidebarIdeal + 24))
                .opacity(shown ? 1 : 0)
                .allowsHitTesting(shown)
                .accessibilityHidden(!shown)
                .onHover { over in apply { $0.overPanel = over } }
                .animation(reduceMotion ? AppMotion.hover : AppMotion.expand, value: shown)
            Color.clear
                .frame(width: Self.stripWidth)
                .frame(maxHeight: .infinity)
                .contentShape(Rectangle())
                .allowsHitTesting(!model.sidebarRevealSuppressed)
                .onHover { over in apply { $0.overStrip = over } }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .leading)
        .allowsHitTesting(model.sidebarAutoHidden)
        .onChange(of: model.sidebarRevealSuppressed) { _, on in apply { $0.suppressed = on; if on { $0.overStrip = false } } }
        .onChange(of: model.sidebarAutoHidden) { _, on in
            if !on { timer?.cancel(); reveal = SidebarReveal(); reveal.suppressed = model.sidebarRevealSuppressed }
        }
        .onChange(of: model.sidebarKeyNudge) { _, _ in
            keyHold = true
            keyTimer?.cancel()
            keyTimer = Task { @MainActor in
                try? await Task.sleep(for: Self.keyHold)
                if !Task.isCancelled { keyHold = false; refreshHolding() }
            }
            refreshHolding()
        }
        .onChange(of: model.searchActive) { _, _ in refreshHolding() }
        .onChange(of: model.sidebarSnapshotReveal) { _, _ in refreshHolding() }
        .onChange(of: model.sheet?.id) { _, _ in refreshHolding() }
        .onReceive(NotificationCenter.default.publisher(for: NSMenu.didBeginTrackingNotification)) { _ in menuTracking = true; refreshHolding() }
        .onReceive(NotificationCenter.default.publisher(for: NSMenu.didEndTrackingNotification)) { _ in menuTracking = false; refreshHolding() }
        .onReceive(NotificationCenter.default.publisher(for: NSPopover.didShowNotification)) { _ in popovers += 1; refreshHolding() }
        .onReceive(NotificationCenter.default.publisher(for: NSPopover.didCloseNotification)) { _ in popovers = max(0, popovers - 1); refreshHolding() }
        .task(id: shown) {
            // While open, a held mouse button (a drag, a press on a row) keeps the panel.
            guard shown else { return }
            while !Task.isCancelled {
                try? await Task.sleep(for: .milliseconds(200))
                refreshHolding()
            }
        }
        .onAppear { reveal.suppressed = model.sidebarRevealSuppressed }
    }

    private func refreshHolding() {
        let hold = keyHold || menuTracking || popovers > 0 || model.searchActive || model.sidebarSnapshotReveal
            || (reveal.visible && NSEvent.pressedMouseButtons != 0)
        if reveal.holding != hold { apply { $0.holding = hold } }
    }

    private func apply(_ change: (inout SidebarReveal) -> Void) {
        change(&reveal)
        schedule()
    }

    /// One timer: any input restarts it, so a pointer that comes back cancels a pending hide.
    private func schedule() {
        timer?.cancel()
        guard let next = reveal.pending else { return }
        timer = Task { @MainActor in
            if next.delay > 0 { try? await Task.sleep(for: .seconds(next.delay)) }
            if Task.isCancelled { return }
            reveal.settle()
        }
    }
}
