import SwiftUI
import AgentKit

/// Prose drawn block by block: headings, lists, quotes and paragraphs, with inline markdown inside.
struct MarkdownText: View {
    let text: String
    /// Text color for blocks AppKit draws (tables); nil follows the system label color.
    var color: Color? = nil
    var body: some View {
        VStack(alignment: .leading, spacing: 4) {
            ForEach(Array(MarkdownBlock.parse(text).enumerated()), id: \.offset) { _, block in
                view(block)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func view(_ block: MarkdownBlock) -> some View {
        switch block {
        case .paragraph(let t):
            Text(inlineMarkdown(t))
        case .heading(let level, let t):
            Text(inlineMarkdown(t)).font(level <= 1 ? .title3.bold() : level == 2 ? .headline : .subheadline.bold())
                .padding(.top, 2)
        case .item(let marker, let indent, let t):
            HStack(alignment: .firstTextBaseline, spacing: 6) {
                Text(marker).monospacedDigit()
                Text(inlineMarkdown(t))
            }
            .padding(.leading, CGFloat(indent) * 14)
        case .quote(let t):
            HStack(spacing: 8) {
                Rectangle().opacity(0.35).frame(width: 3)
                Text(inlineMarkdown(t)).opacity(0.75)
            }
            .fixedSize(horizontal: false, vertical: true)
        case .rule:
            Divider()
        case .table(let header, let rows):
            ScrollView(.horizontal, showsIndicators: false) {
                SelectableText(
                    text: tableText(header: header, rows: rows, font: .preferredFont(forTextStyle: .body),
                                    color: color.map(NSColor.init) ?? .labelColor),
                    wraps: false)
                    .padding(.vertical, 2)
            }
        }
    }
}
