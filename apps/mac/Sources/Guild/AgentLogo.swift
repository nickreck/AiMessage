import AppKit

/// Agent glyphs drawn as template images so the header can tint them.
/// Claude's mark is the official Claude tray icon from the Claude app (72px, a template PNG),
/// embedded so the header shows the real logo. Grok keeps its drawn slashed circle.
enum AgentLogo {
    /// TrayIconTemplate@3x.png from /Applications/Claude.app/Contents/Resources.
    private static let claudeMarkPNG = "iVBORw0KGgoAAAANSUhEUgAAAEgAAABICAYAAABV7bNHAAAEsWlUWHRYTUw6Y29tLmFkb2JlLnhtcAAAAAAAPD94cGFja2V0IGJlZ2luPSLvu78iIGlkPSJXNU0wTXBDZWhpSHpyZVN6TlRjemtjOWQiPz4KPHg6eG1wbWV0YSB4bWxuczp4PSJhZG9iZTpuczptZXRhLyIgeDp4bXB0az0iWE1QIENvcmUgNS41LjAiPgogPHJkZjpSREYgeG1sbnM6cmRmPSJodHRwOi8vd3d3LnczLm9yZy8xOTk5LzAyLzIyLXJkZi1zeW50YXgtbnMjIj4KICA8cmRmOkRlc2NyaXB0aW9uIHJkZjphYm91dD0iIgogICAgeG1sbnM6dGlmZj0iaHR0cDovL25zLmFkb2JlLmNvbS90aWZmLzEuMC8iCiAgICB4bWxuczpleGlmPSJodHRwOi8vbnMuYWRvYmUuY29tL2V4aWYvMS4wLyIKICAgIHhtbG5zOnBob3Rvc2hvcD0iaHR0cDovL25zLmFkb2JlLmNvbS9waG90b3Nob3AvMS4wLyIKICAgIHhtbG5zOnhtcD0iaHR0cDovL25zLmFkb2JlLmNvbS94YXAvMS4wLyIKICAgIHhtbG5zOnhtcE1NPSJodHRwOi8vbnMuYWRvYmUuY29tL3hhcC8xLjAvbW0vIgogICAgeG1sbnM6c3RFdnQ9Imh0dHA6Ly9ucy5hZG9iZS5jb20veGFwLzEuMC9zVHlwZS9SZXNvdXJjZUV2ZW50IyIKICAgdGlmZjpJbWFnZUxlbmd0aD0iNzIiCiAgIHRpZmY6SW1hZ2VXaWR0aD0iNzIiCiAgIHRpZmY6UmVzb2x1dGlvblVuaXQ9IjIiCiAgIHRpZmY6WFJlc29sdXRpb249IjcyLzEiCiAgIHRpZmY6WVJlc29sdXRpb249IjcyLzEiCiAgIGV4aWY6UGl4ZWxYRGltZW5zaW9uPSI3MiIKICAgZXhpZjpQaXhlbFlEaW1lbnNpb249IjcyIgogICBleGlmOkNvbG9yU3BhY2U9IjEiCiAgIHBob3Rvc2hvcDpDb2xvck1vZGU9IjMiCiAgIHBob3Rvc2hvcDpJQ0NQcm9maWxlPSJzUkdCIElFQzYxOTY2LTIuMSIKICAgeG1wOk1vZGlmeURhdGU9IjIwMjQtMTAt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"

    /// The SVG for a tool's glyph, or nil for a tool without one (the header then uses the generic icon or initial).
    private static func svg(for tool: String) -> String? {
        switch tool {
        case "grok":
            return """
            <svg xmlns="http://www.w3.org/2000/svg" viewBox="-10 -10 20 20" width="20" height="20"><g fill="none" stroke="#000" stroke-width="1.8" stroke-linecap="round"><circle r="6"/><path d="M-8 8 L8 -8"/></g></svg>
            """
        default:
            return nil
        }
    }

    /// The glyph for a tool as a template image, or nil when the tool has none.
    static func image(for tool: String) -> NSImage? {
        let img: NSImage?
        if tool == "claude" {
            img = Data(base64Encoded: claudeMarkPNG).flatMap { NSImage(data: $0) }
        } else if let svg = svg(for: tool) {
            img = NSImage(data: Data(svg.utf8))
        } else {
            img = nil
        }
        guard let img else { return nil }
        img.isTemplate = true
        return img
    }
}
