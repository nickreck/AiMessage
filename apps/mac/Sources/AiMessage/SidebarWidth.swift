import AppKit
import SwiftUI

/// Makes the window's sidebar open at its ideal width the first time, and remember the width the user drags it to.
/// SwiftUI's split view opens at the minimum when it has no saved width, and the ideal is only a hint. This runs once when
/// the sidebar is first on screen: it names the split view so AppKit saves its divider position, and when nothing was saved
/// yet it places the divider at the ideal width. It reads no sizes afterwards, so it cannot feed back into the layout.
struct SidebarWidthSetter: NSViewRepresentable {
    static let saveName = "AiMessageMainSplit"
    let ideal: CGFloat

    /// True when AppKit already holds a saved position for the split view.
    static func hasSavedWidth(_ defaults: UserDefaults = .standard) -> Bool {
        defaults.object(forKey: "NSSplitView Subview Frames \(saveName)") != nil
    }

    func makeNSView(context: Context) -> NSView { Anchor(ideal: ideal) }
    func updateNSView(_ view: NSView, context: Context) {}

    final class Anchor: NSView {
        let ideal: CGFloat
        private var done = false
        init(ideal: CGFloat) { self.ideal = ideal; super.init(frame: .zero) }
        required init?(coder: NSCoder) { nil }

        override func viewDidMoveToWindow() {
            super.viewDidMoveToWindow()
            guard !done, window != nil else { return }
            done = true
            // After the first layout pass, so the split view has its columns.
            DispatchQueue.main.async { [weak self] in self?.apply() }
        }

        private func apply() {
            var v: NSView? = superview
            while let cur = v, !(cur is NSSplitView) { v = cur.superview }
            guard let split = v as? NSSplitView, split.subviews.count > 1 else { return }
            let hadSaved = SidebarWidthSetter.hasSavedWidth()
            if split.autosaveName == nil { split.autosaveName = SidebarWidthSetter.saveName }
            if !hadSaved, split.subviews[0].frame.width > 0 { split.setPosition(ideal, ofDividerAt: 0) }
        }
    }
}
