import AppKit

/// Agent glyphs drawn as template images so the header can tint them. Claude has no glyph here:
/// its header falls back to the generic session icon and the model's initial. Grok keeps its mark.
enum AgentLogo {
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
        guard let svg = svg(for: tool), let img = NSImage(data: Data(svg.utf8)) else { return nil }
        img.isTemplate = true
        return img
    }
}
