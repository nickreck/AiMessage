import SwiftUI
import AppKit

/// A read-only text view where a double-click selects the whole block (a code block, a table), not
/// one word, so copying a block is one gesture. Triple-click and drag keep their usual meaning.
final class BlockTextView: NSTextView {
    override func mouseDown(with event: NSEvent) {
        if event.clickCount == 2 {
            window?.makeFirstResponder(self)
            setSelectedRange(NSRange(location: 0, length: (string as NSString).length))
            return
        }
        super.mouseDown(with: event)
    }

    /// Wheel and trackpad scrolls belong to the chat list, not this view.
    override func scrollWheel(with event: NSEvent) {
        nextResponder?.scrollWheel(with: event)
    }
}

/// Draws an attributed string in a `BlockTextView`. With `wraps` the text fits the width it is
/// offered; without it the block keeps its natural width (for tables inside a horizontal scroll view).
struct SelectableText: NSViewRepresentable {
    let text: NSAttributedString
    var wraps = true

    func makeNSView(context: Context) -> BlockTextView {
        let view = BlockTextView(frame: .zero)
        view.isEditable = false
        view.isSelectable = true
        view.drawsBackground = false
        view.textContainerInset = .zero
        view.textContainer?.lineFragmentPadding = 0
        view.isVerticallyResizable = false
        view.isHorizontallyResizable = false
        view.setContentHuggingPriority(.defaultLow, for: .horizontal)
        view.setContentCompressionResistancePriority(.defaultLow, for: .horizontal)
        return view
    }

    func updateNSView(_ view: BlockTextView, context: Context) {
        view.textContainer?.widthTracksTextView = wraps
        if !view.attributedString().isEqual(to: text) {
            view.textStorage?.setAttributedString(text)
        }
    }

    func sizeThatFits(_ proposal: ProposedViewSize, nsView view: BlockTextView, context: Context) -> CGSize? {
        guard let container = view.textContainer, let layout = view.layoutManager else { return nil }
        if view.attributedString().length == 0 && text.length > 0 { view.textStorage?.setAttributedString(text) }
        let offered = wraps ? (proposal.width ?? 100_000) : 100_000
        container.containerSize = NSSize(width: max(offered, 1), height: 100_000)
        layout.ensureLayout(for: container)
        let used = layout.usedRect(for: container)
        return CGSize(width: ceil(used.width), height: ceil(used.height))
    }
}

/// Converts parsed inline markdown into AppKit text: bold, italics and code become font changes,
/// links keep their address. `base` is the body font, `color` the text color.
func nsInlineMarkdown(_ source: String, font base: NSFont, color: NSColor, bold: Bool = false) -> NSAttributedString {
    let out = NSMutableAttributedString()
    let parsed = inlineMarkdown(source)
    for run in parsed.runs {
        let piece = String(parsed[run.range].characters)
        var font = bold ? NSFontManager.shared.convert(base, toHaveTrait: .boldFontMask) : base
        var attrs: [NSAttributedString.Key: Any] = [.foregroundColor: color]
        if let intent = run.inlinePresentationIntent {
            if intent.contains(.code) {
                font = NSFont.monospacedSystemFont(ofSize: base.pointSize * 0.92, weight: bold ? .semibold : .regular)
            }
            if intent.contains(.stronglyEmphasized) { font = NSFontManager.shared.convert(font, toHaveTrait: .boldFontMask) }
            if intent.contains(.emphasized) { font = NSFontManager.shared.convert(font, toHaveTrait: .italicFontMask) }
            if intent.contains(.strikethrough) { attrs[.strikethroughStyle] = NSUnderlineStyle.single.rawValue }
        }
        if let link = run.link { attrs[.link] = link }
        attrs[.font] = font
        out.append(NSAttributedString(string: piece, attributes: attrs))
    }
    return out
}

/// A markdown table as tab-aligned text, so the whole grid is one selection.
func tableText(header: [String], rows: [[String]], font: NSFont, color: NSColor) -> NSAttributedString {
    let all = [header] + rows
    let columns = all.map(\.count).max() ?? 0
    var cells: [[NSAttributedString]] = []
    for (r, row) in all.enumerated() {
        cells.append((0..<columns).map { c in
            nsInlineMarkdown(c < row.count ? row[c] : "", font: font, color: color, bold: r == 0)
        })
    }
    var widths = [CGFloat](repeating: 0, count: columns)
    for row in cells { for (c, cell) in row.enumerated() { widths[c] = max(widths[c], ceil(cell.size().width)) } }
    let gap: CGFloat = 16
    var stops: [NSTextTab] = []
    var x: CGFloat = 0
    for c in 0..<max(columns - 1, 0) {
        x += widths[c] + gap
        stops.append(NSTextTab(textAlignment: .left, location: x))
    }
    let style = NSMutableParagraphStyle()
    style.tabStops = stops
    style.defaultTabInterval = 0
    style.paragraphSpacing = 4

    let out = NSMutableAttributedString()
    for (r, row) in cells.enumerated() {
        for (c, cell) in row.enumerated() {
            out.append(cell)
            if c < row.count - 1 { out.append(NSAttributedString(string: "\t", attributes: [.font: font])) }
        }
        if r < cells.count - 1 { out.append(NSAttributedString(string: "\n", attributes: [.font: font])) }
    }
    out.addAttribute(.paragraphStyle, value: style, range: NSRange(location: 0, length: out.length))
    return out
}
