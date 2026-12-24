import AgentKit
import SwiftUI

/// The scrolling part of every chat: a session's thread and the master's drawer both draw their rows in it, so
/// they scroll, follow the newest message and jump back to it the same way.
///
/// The rows sit in a plain stack, not a lazy one. A thread holds at most `ChatState.windowCap` rows, and a lazy
/// stack guesses the height of the rows it has not drawn: with one huge message among short tool rows the guess
/// is wrong, and a row changing height left a gap or a blank screen.
struct ChatThread<Rows: View>: View {
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Binding var position: ScrollPosition
    /// Changes whenever a row is added or removed, to animate it.
    let rowsKey: [String]
    /// The typing dots under the last row.
    var typing = false
    /// Off while the thread first loads, so an old conversation does not animate in all at once.
    var animated = true
    /// A thread paged from the daemon says so; one that holds everything leaves these alone.
    var hasOlder = false
    var hasNewer = false
    var paging = false
    var loadOlder: () async -> Void = {}
    var loadNewer: () async -> Void = {}
    let jumpToLatest: () -> Void
    @ViewBuilder let rows: () -> Rows

    /// True when the reader has scrolled well above the newest message.
    @State private var awayFromBottom = false
    /// The scroll offset and sizes, and whether the reader's own scrolling (a drag, a trackpad swipe, its momentum)
    /// is moving the thread. They change every frame of a scroll, so they sit in a box SwiftUI does not watch:
    /// held in `@State`, they would run this body and rebuild every row on each frame.
    @State private var scroll = ScrollBox()

    private final class ScrollBox {
        var offsetY = 0.0
        var contentHeight = 0.0
        var containerHeight = 0.0
        var userScrolling = false
    }

    private struct Metrics: Equatable {
        var offsetY = 0.0
        var contentHeight = 0.0
        var containerHeight = 0.0
    }

    private var motion: Animation? { animated && !paging ? ChatMotion.play(ChatMotion.pop, reduceMotion) : nil }

    var body: some View {
        ScrollView {
            VStack(spacing: 0) {
                rows()
                if typing {
                    // The typing bubble opens from its corner, and closes back into it.
                    TypingBubble().padding(.top, AppSpacing.lg)
                        .transition(PopTransition(anchor: .bottomLeading, scale: 0.2))
                        .accessibilityElement()
                        .accessibilityLabel("Working")
                }
            }
            .scrollTargetLayout()
            .animation(motion, value: rowsKey)
            .animation(motion, value: typing)
            .padding(.horizontal, 18)
            .padding(.vertical, AppSpacing.xl)
        }
        // Start at the newest message and keep following it while it grows, but only for a
        // reader who is already at the bottom: scrolling up to read is never undone.
        .defaultScrollAnchor(.bottom)
        .scrollPosition($position)
        // A real scroll bar, and no rubber-banding when the thread is shorter than the pane.
        .scrollIndicators(.visible)
        .scrollBounceBehavior(.basedOnSize)
        .onScrollGeometryChange(for: Metrics.self) { g in
            Metrics(offsetY: g.contentOffset.y, contentHeight: g.contentSize.height, containerHeight: g.containerSize.height)
        } action: { _, next in
            scroll.offsetY = next.offsetY
            scroll.contentHeight = next.contentHeight
            scroll.containerHeight = next.containerHeight
            let away = ChatScroll.isAway(contentHeight: next.contentHeight, offsetY: next.offsetY, containerHeight: next.containerHeight)
            if away != awayFromBottom { withAnimation(ChatMotion.play(ChatMotion.quick, reduceMotion)) { awayFromBottom = away } }
            loadPageIfNeeded()
        }
        .onScrollPhaseChange { _, phase in
            scroll.userScrolling = phase == .interacting || phase == .decelerating
            loadPageIfNeeded()
        }
        .overlay(alignment: .bottomTrailing) {
            if awayFromBottom || hasNewer {
                Button(action: jumpToLatest) {
                    Image(systemName: "arrow.down")
                        .font(AppFont.system(size: 13, weight: .semibold))
                        .frame(width: 32, height: 32)
                        .glassEffect(.regular.interactive(), in: .circle)
                }
                .buttonStyle(.plain)
                .padding(AppSpacing.page)
                .help("Jump to the latest message")
                .accessibilityLabel("Jump to the latest message")
                .transition(.scale(scale: 0.6).combined(with: .opacity))
            }
        }
    }

    /// Loads the page before or after the rows, but only when the reader's own scrolling has come near that end.
    private func loadPageIfNeeded() {
        let edge = ChatScroll.edgeToLoad(offsetY: scroll.offsetY, contentHeight: scroll.contentHeight,
                                         containerHeight: scroll.containerHeight, userScrolling: scroll.userScrolling,
                                         hasOlder: hasOlder, hasNewer: hasNewer, paging: paging)
        switch edge {
        case .older: Task { await loadOlder() }
        case .newer: Task { await loadNewer() }
        case nil: break
        }
    }
}
