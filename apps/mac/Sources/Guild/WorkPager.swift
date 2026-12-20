import AgentKit
import AppKit
import SwiftUI

/// The strip of pages under a commission's header: one button per page, arrows to step, and a sideways
/// swipe on the trackpad. The keys that go with it show only through `model.tip`.
struct WorkPagerStrip: View {
    @EnvironmentObject var model: AppModel
    @Environment(\.appTheme) private var theme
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
                    HStack(spacing: AppSpacing.sm) {
                        ForEach(pages, id: \.self) { p in
                            Button { select(p) } label: {
                                Label(p.title(board: board), systemImage: p.symbol)
                                    .font(AppFont.meta.weight(.medium)).lineLimit(1)
                                    .padding(.horizontal, AppSpacing.lg).padding(.vertical, 4)
                                    .foregroundStyle(p == selected ? Color.white : theme.text.opacity(0.75))
                                    .background(p == selected ? theme.accent : theme.text.opacity(0.08), in: Capsule())
                            }
                            .buttonStyle(.plain)
                            .accessibilityAddTraits(p == selected ? .isSelected : [])
                            .id(p)
                        }
                    }
                    .padding(.vertical, 2)
                }
                .onAppear { proxy.scrollTo(selected) }
                .onChange(of: selected) { _, new in proxy.scrollTo(new) }
            }
            arrow("chevron.right", 1, help: "Next page")
        }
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
