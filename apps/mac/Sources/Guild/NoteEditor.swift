import AppKit
import SwiftUI

/// A multi-line text box for forms. Unlike SwiftUI's TextEditor, Tab and Shift-Tab move
/// to the next and previous field instead of typing a tab, and the text is inset from the border.
struct NoteEditor: View {
    @Binding var text: String
    var minHeight: CGFloat = 90
    var monospaced = false
    var autofocus = false
    @Environment(\.appZoom) private var zoom

    var body: some View {
        NoteTextView(text: $text, monospaced: monospaced, autofocus: autofocus, zoom: zoom)
            .frame(minHeight: minHeight)
            .background(RoundedRectangle(cornerRadius: AppRadius.control).fill(Color(nsColor: .textBackgroundColor)))
            .overlay(RoundedRectangle(cornerRadius: AppRadius.control).stroke(Color.secondary.opacity(0.35)))
    }
}

private final class TabbingTextView: NSTextView {
    override func insertTab(_ sender: Any?) { window?.selectNextKeyView(sender) }
    override func insertBacktab(_ sender: Any?) { window?.selectPreviousKeyView(sender) }
}

private struct NoteTextView: NSViewRepresentable {
    @Binding var text: String
    let monospaced: Bool
    let autofocus: Bool
    let zoom: Double

    private var fontSize: CGFloat { (NSFont.systemFontSize * CGFloat(zoom)).rounded() }

    func makeNSView(context: Context) -> NSScrollView {
        let scroll = NSScrollView()
        scroll.hasVerticalScroller = true
        scroll.drawsBackground = false
        scroll.borderType = .noBorder
        let view = TabbingTextView()
        view.isRichText = false
        view.allowsUndo = true
        view.drawsBackground = false
        view.isAutomaticQuoteSubstitutionEnabled = false
        view.isAutomaticDashSubstitutionEnabled = false
        view.font = monospaced ? .monospacedSystemFont(ofSize: fontSize, weight: .regular) : .systemFont(ofSize: fontSize)
        view.textContainerInset = NSSize(width: 6, height: 8)
        view.isVerticallyResizable = true
        view.isHorizontallyResizable = false
        view.autoresizingMask = [.width]
        view.textContainer?.widthTracksTextView = true
        view.delegate = context.coordinator
        view.string = text
        scroll.documentView = view
        if autofocus { DispatchQueue.main.async { view.window?.makeFirstResponder(view) } }
        return scroll
    }

    func updateNSView(_ scroll: NSScrollView, context: Context) {
        guard let view = scroll.documentView as? NSTextView else { return }
        if view.font?.pointSize != fontSize {
            view.font = monospaced ? .monospacedSystemFont(ofSize: fontSize, weight: .regular) : .systemFont(ofSize: fontSize)
        }
        if view.string != text { view.string = text }
    }

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    final class Coordinator: NSObject, NSTextViewDelegate {
        let parent: NoteTextView
        init(_ parent: NoteTextView) { self.parent = parent }
        func textDidChange(_ notification: Notification) {
            guard let view = notification.object as? NSTextView else { return }
            parent.text = view.string
        }
    }
}
