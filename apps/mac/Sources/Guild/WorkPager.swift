import AgentKit
import AppKit
import SwiftUI

/// The strip of pages under a commission's header: one button per page, arrows to step, and a sideways
/// swipe on the trackpad. The keys that go with it show only through `model.tip`.
struct WorkPagerStrip: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Namespace private var selection
    @State private var hovered: WorkPage?
    let pages: [WorkPage]
    let board: PieceBoard?
    /// The page on show (already resolved against `pages`) and what to call when another is picked.
    let selected: WorkPage
    let select: (WorkPage) -> Void

    var body: some View {
        HStack(spacing: AppSpacing.sm) {
            arrow("chevron.left", -1, help: "Previous page")
            ScrollViewReader { proxy in
                ScrollView(.horizontal, showsIndicators: false) {
                    HStack(spacing: 2) {
                        ForEach(WorkPages.tabs(pages, board: board), id: \.page) { tab in
                            tabButton(tab).id(tab.page)
                        }
                    }
                    .padding(2)
                    .background(theme.text.opacity(0.06), in: Capsule())
                    .padding(.vertical, 2)
                }
                .onAppear { proxy.scrollTo(selected) }
                .onChange(of: selected) { _, new in
                    withAnimation(AppMotion.play(AppMotion.tabSwitch, reduce: reduceMotion)) { proxy.scrollTo(new) }
                }
            }
            arrow("chevron.right", 1, help: "Next page")
        }
        .animation(AppMotion.play(AppMotion.tabSwitch, reduce: reduceMotion), value: selected)
    }

    private func tabButton(_ tab: WorkPageTab) -> some View {
        let isSelected = tab.page == selected
        return Button { select(tab.page) } label: {
            HStack(spacing: 5) {
                Image(systemName: tab.symbol)
                    .frame(width: isSelected ? nil : 28, height: 24)
                if let badge = tab.badge {
                    Text(badge).font(.system(size: 9, weight: .semibold)).monospacedDigit()
                }
                if isSelected {
                    Text(tab.title)
                        .font(AppFont.meta.weight(.medium))
                        .lineLimit(1).truncationMode(.tail)
                        .frame(maxWidth: 260, alignment: .leading)
                        .fixedSize(horizontal: true, vertical: false)
                        .transition(.opacity.combined(with: .scale(scale: 0.8, anchor: .leading)))
                }
            }
            .padding(.horizontal, isSelected ? AppSpacing.lg : 0)
            .frame(minWidth: 28, minHeight: 24)
            .foregroundStyle(isSelected ? Color.white : theme.text.opacity(hovered == tab.page ? 0.95 : 0.7))
            .background {
                if isSelected {
                    Capsule().fill(theme.accent).matchedGeometryEffect(id: "selection", in: selection)
                } else if hovered == tab.page {
                    Capsule().fill(theme.text.opacity(0.08))
                }
            }
            .contentShape(Capsule())
        }
        .buttonStyle(.plain)
        .onHover { inside in
            withAnimation(AppMotion.play(AppMotion.hover, reduce: reduceMotion)) {
                if inside { hovered = tab.page } else if hovered == tab.page { hovered = nil }
            }
        }
        .help(tab.help)
        .accessibilityLabel(tab.help)
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }

    private func arrow(_ symbol: String, _ delta: Int, help: String) -> some View {
        Button { select(WorkPages.step(from: selected, by: delta, in: pages)) } label: {
            Image(systemName: symbol).frame(width: 22, height: 22)
        }
        .buttonStyle(.borderless)
        .disabled(WorkPages.step(from: selected, by: delta, in: pages) == selected)
        .help(help)
        .accessibilityLabel(help)
    }
}

/// Reports a sideways trackpad swipe over the view it is placed behind: +1 for the next page, -1 for the previous.
struct PageSwipeCatcher: NSViewRepresentable {
    let onSwipe: (Int) -> Void

    func makeCoordinator() -> Coordinator { Coordinator() }

    func makeNSView(context: Context) -> NSView {
        let view = NSView()
        context.coordinator.view = view
        context.coordinator.onSwipe = onSwipe
        context.coordinator.start()
        return view
    }

    func updateNSView(_ view: NSView, context: Context) { context.coordinator.onSwipe = onSwipe }

    static func dismantleNSView(_ view: NSView, coordinator: Coordinator) { coordinator.stop() }

    @MainActor
    final class Coordinator {
        weak var view: NSView?
        var onSwipe: (Int) -> Void = { _ in }
        private var monitor: Any?
        private var swipe = PageSwipe()

        func start() {
            monitor = NSEvent.addLocalMonitorForEvents(matching: .scrollWheel) { [weak self] event in
                self?.handle(event)
                return event
            }
        }

        func stop() {
            if let monitor { NSEvent.removeMonitor(monitor) }
            monitor = nil
        }

        private func handle(_ event: NSEvent) {
            guard let view, let window = view.window, event.window === window,
                  view.bounds.contains(view.convert(event.locationInWindow, from: nil)),
                  event.phase != [] else { return }
            let began = event.phase.contains(.began) || event.phase.contains(.mayBegin)
            let ended = event.phase.contains(.ended) || event.phase.contains(.cancelled)
            if let delta = swipe.feed(dx: Double(event.scrollingDeltaX), dy: Double(event.scrollingDeltaY), began: began, ended: ended) {
                onSwipe(delta)
            }
        }
    }
}
