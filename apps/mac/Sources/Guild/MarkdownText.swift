import SwiftUI
import AgentKit

/// Prose drawn block by block: headings, lists, quotes and paragraphs, with inline markdown inside.
struct MarkdownText: View {
    /// Parsed blocks of the texts drawn lately, so a redraw of an unchanged plan or report does not parse it again.
    static let blocks = MarkdownCache(limit: 128, make: MarkdownBlock.parse)
    /// Inline runs of the lines drawn lately. Their colours are dynamic (`Color.primary`), so a cached run stays right in light and dark.
    static let inline = MarkdownCache(limit: 1024, make: inlineMarkdown)

    let text: String
    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.xs) {
            ForEach(Array(Self.blocks[text].enumerated()), id: \.offset) { _, block in
                view(block)
            }
        }
        .frame(maxWidth: .infinity, alignment: .leading)
    }

    @ViewBuilder
    private func view(_ block: MarkdownBlock) -> some View {
        switch block {
        case .paragraph(let t):
            Text(Self.inline[t])
        case .heading(let level, let t):
            // Every heading gets the same space above it, so a section break reads the same wherever it is.
            Text(Self.inline[t]).font(level <= 1 ? AppFont.title : level == 2 ? AppFont.section : AppFont.style(.subheadline).bold())
                .padding(.top, AppSpacing.sm)
        case .item(let marker, let indent, let t):
            // The marker sits in a fixed column, so "1." and "10." line up and wrapped lines hang under the text.
            HStack(alignment: .firstTextBaseline, spacing: AppSpacing.sm) {
                Text(marker).monospacedDigit().frame(minWidth: 16, alignment: .trailing)
                Text(Self.inline[t])
            }
            .padding(.leading, CGFloat(indent) * 14)
        case .quote(let t):
            HStack(spacing: AppSpacing.md) {
                Rectangle().opacity(0.35).frame(width: 3)
                Text(Self.inline[t]).opacity(0.75)
            }
            .fixedSize(horizontal: false, vertical: true)
        case .rule:
            Divider()
        case .table(let header, let rows):
            ScrollView(.horizontal, showsIndicators: false) {
                Grid(alignment: .leading, horizontalSpacing: 14, verticalSpacing: 5) {
                    GridRow {
                        ForEach(Array(header.enumerated()), id: \.offset) { _, h in
                            Text(Self.inline[h]).bold()
                        }
                    }
                    Divider().gridCellUnsizedAxes(.horizontal)
                    ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
                        GridRow {
                            ForEach(Array(row.enumerated()), id: \.offset) { _, c in
                                Text(Self.inline[c])
                            }
                        }
                    }
                }
                .padding(.vertical, AppSpacing.hairline)
            }
            .copyCorner(([header] + rows).map { $0.joined(separator: "\t") }.joined(separator: "\n"))
        }
    }
}

/// Markdown with fenced code split out into boxes, for text that isn't in a chat bubble (PR comments).
struct FencedMarkdownText: View {
    let text: String
    var body: some View {
        VStack(alignment: .leading, spacing: AppSpacing.sm) {
            ForEach(Array(ChatText.segments(text).enumerated()), id: \.offset) { _, seg in
                if seg.code {
                    CodeBlock(text: seg.text, fill: Color.primary.opacity(0.08))
                } else {
                    MarkdownText(text: seg.text)
                }
            }
        }
    }
}

/// A fenced code block: monospaced, selectable, on its own box with a copy button in the corner.
/// Used by chat bubbles and by plain markdown alike, so code looks the same in both.
struct CodeBlock: View {
    let text: String
    let fill: Color

    var body: some View {
        Text(text)
            .font(AppFont.code)
            .textSelection(.enabled)
            .padding(ChatMetrics.inset)
            .frame(maxWidth: .infinity, alignment: .leading)
            .background(fill, in: RoundedRectangle(cornerRadius: ChatMetrics.inset, style: .continuous))
            .copyCorner(text)
    }
}
