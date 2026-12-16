import AppKit

/// The agent glyphs from the app icon, drawn as template images so the header can tint them.
/// Claude is the starburst and Grok the slashed circle, the same marks the icon shows.
enum AgentLogo {
    /// The SVG for a tool's glyph, or nil for a tool without one (the header then shows its initial).
    private static func svg(for tool: String) -> String? {
        switch tool {
        case "claude":
            return """
            <svg xmlns="http://www.w3.org/2000/svg" viewBox="-10 -10 20 20" width="20" height="20"><g fill="none" stroke="#000" stroke-width="1.8" stroke-linecap="round"><path d="M3.20 0.00 L8.50 0.00"/><path d="M2.77 1.60 L7.36 4.25"/><path d="M1.60 2.77 L4.25 7.36"/><path d="M0.00 3.20 L0.00 8.50"/><path d="M-1.60 2.77 L-4.25 7.36"/><path d="M-2.77 1.60 L-7.36 4.25"/><path d="M-3.20 0.00 L-8.50 0.00"/><path d="M-2.77 -1.60 L-7.36 -4.25"/><path d="M-1.60 -2.77 L-4.25 -7.36"/><path d="M-0.00 -3.20 L-0.00 -8.50"/><path d="M1.60 -2.77 L4.25 -7.36"/><path d="M2.77 -1.60 L7.36 -4.25"/></g></svg>
            """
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
        guard let svg = svg(for: tool), let img = NSImage(data: Data(svg.utf8)) else { return nil }
        img.isTemplate = true
        return img
    }
}
