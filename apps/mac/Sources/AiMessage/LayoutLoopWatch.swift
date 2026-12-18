import AgentKit
import AppKit
import ObjectiveC
import os

/// Names the view behind a window layout loop.
///
/// The app has crashed several times with AppKit's "window marked as needing another Update Constraints in Window
/// pass" abort: some view keeps re-dirtying its constraints or layout until AppKit gives up. Neither the crash report
/// nor the system log says which view. This watches every view's `needsUpdateConstraints`, `needsLayout` and
/// `invalidateIntrinsicContentSize` calls and, when one view is marked far more often than any healthy view is, logs
/// its type and the views above it to the unified log (public, so it is not redacted). Read it after a crash with:
///
///     /usr/bin/log show --last 2h --predicate 'subsystem == "com.nickreck.aimessage" AND category == "layout-loop"'
///
/// The cost per call is one dictionary update on the main thread.
enum LayoutLoopWatch {
    enum Kind: String, Sendable { case constraints, layout, intrinsicSize = "intrinsic size" }

    struct Key: Hashable, Sendable {
        let view: ObjectIdentifier
        let kind: Kind
    }

    static let log = Logger(subsystem: "com.nickreck.aimessage", category: "layout-loop")

    // Only touched on the main thread (see `note`).
    nonisolated(unsafe) private static var burst = LayoutBurst<Key>()
    nonisolated(unsafe) private static var installed = false

    /// Swaps in the counting versions of the three NSView methods. Safe to call more than once.
    @MainActor static func install() {
        guard !installed else { return }
        installed = true
        swap(#selector(setter: NSView.needsUpdateConstraints), #selector(NSView.aim_setNeedsUpdateConstraints(_:)))
        swap(#selector(setter: NSView.needsLayout), #selector(NSView.aim_setNeedsLayout(_:)))
        swap(#selector(NSView.invalidateIntrinsicContentSize), #selector(NSView.aim_invalidateIntrinsicContentSize))
    }

    /// Starts the counts over (for tests or a fresh window).
    @MainActor static func reset() { burst = LayoutBurst<Key>() }

    private static func swap(_ original: Selector, _ replacement: Selector) {
        guard let a = class_getInstanceMethod(NSView.self, original),
              let b = class_getInstanceMethod(NSView.self, replacement) else {
            log.error("layout-loop watch: cannot hook \(NSStringFromSelector(original), privacy: .public)")
            return
        }
        method_exchangeImplementations(a, b)
    }

    nonisolated static func note(_ view: NSView, _ kind: Kind) {
        // AppKit views belong to the main thread; ignore anything else rather than touch shared state.
        guard Thread.isMainThread else { return }
        MainActor.assumeIsolated {
            let key = Key(view: ObjectIdentifier(view), kind: kind)
            guard let n = burst.note(key, at: ProcessInfo.processInfo.systemUptime) else { return }
            log.error("""
                Possible layout loop: \(describe(view), privacy: .public) was marked as needing \(kind.rawValue, privacy: .public) \
                \(n) times within a second. Window: \(windowSummary(view), privacy: .public). \
                Views above it: \(ancestry(view), privacy: .public)
                """)
        }
    }

    @MainActor private static func describe(_ view: NSView) -> String {
        var s = clipped(String(reflecting: type(of: view)), 600)
        if let id = view.identifier?.rawValue, !id.isEmpty { s += " id=\(id)" }
        let f = view.frame
        s += " frame=\(Int(f.minX)),\(Int(f.minY)) \(Int(f.width))x\(Int(f.height))"
        return s
    }

    @MainActor private static func ancestry(_ view: NSView) -> String {
        var names: [String] = []
        var v = view.superview
        while let current = v, names.count < 40 {
            var name = clipped(String(reflecting: type(of: current)), 200)
            if let id = current.identifier?.rawValue, !id.isEmpty { name += "#\(id)" }
            names.append(name)
            v = current.superview
        }
        return names.isEmpty ? "(none)" : names.joined(separator: " < ")
    }

    @MainActor private static func windowSummary(_ view: NSView) -> String {
        guard let w = view.window else { return "(not in a window)" }
        let f = w.frame
        return "\(clipped(String(reflecting: type(of: w)), 120)) \(Int(f.width))x\(Int(f.height))"
            + (w.styleMask.contains(.fullScreen) ? " full screen" : "") + (w.isZoomed ? " zoomed" : "")
    }

    private static func clipped(_ s: String, _ limit: Int) -> String {
        s.count <= limit ? s : String(s.prefix(limit)) + "…"
    }
}

extension NSView {
    // After `install`, each of these runs in place of the AppKit method, and calling itself calls the original.
    @objc nonisolated func aim_setNeedsUpdateConstraints(_ flag: Bool) {
        aim_setNeedsUpdateConstraints(flag)
        if flag { LayoutLoopWatch.note(self, .constraints) }
    }

    @objc nonisolated func aim_setNeedsLayout(_ flag: Bool) {
        aim_setNeedsLayout(flag)
        if flag { LayoutLoopWatch.note(self, .layout) }
    }

    @objc nonisolated func aim_invalidateIntrinsicContentSize() {
        aim_invalidateIntrinsicContentSize()
        LayoutLoopWatch.note(self, .intrinsicSize)
    }
}
