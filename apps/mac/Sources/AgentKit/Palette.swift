import Foundation

/// Colour parsing and WCAG contrast maths for colour schemes. No AppKit, so it is testable.

public enum Palette {
    /// "#RRGGBB" (uppercase) from "#abc", "abc", "aabbcc", "#AABBCC" or 8 digits (#RRGGBBAA). Nil when invalid or fully transparent.
    public static func normalizedHex(_ text: String) -> String? {
        var s = text.trimmingCharacters(in: .whitespacesAndNewlines)
        if s.hasPrefix("#") { s.removeFirst() }
        guard s.allSatisfy({ $0.isHexDigit && $0.isASCII }) else { return nil }
        s = s.uppercased()
        switch s.count {
        case 3: s = s.map { "\($0)\($0)" }.joined()
        case 6: break
        case 8:
            if s.suffix(2) == "00" { return nil }
            s = String(s.prefix(6))
        default: return nil
        }
        return "#" + s
    }

    private static func rgb(_ hex: String) -> (Double, Double, Double)? {
        guard let h = normalizedHex(hex), let n = UInt32(h.dropFirst(), radix: 16) else { return nil }
        return (Double((n >> 16) & 0xff) / 255, Double((n >> 8) & 0xff) / 255, Double(n & 0xff) / 255)
    }

    /// WCAG relative luminance, 0 for unparseable input.
    public static func luminance(_ hex: String) -> Double {
        guard let (r, g, b) = rgb(hex) else { return 0 }
        func ch(_ c: Double) -> Double { c <= 0.03928 ? c / 12.92 : pow((c + 0.055) / 1.055, 2.4) }
        return 0.2126 * ch(r) + 0.7152 * ch(g) + 0.0722 * ch(b)
    }

    public static func contrast(_ a: String, _ b: String) -> Double {
        let la = luminance(a), lb = luminance(b)
        return (max(la, lb) + 0.05) / (min(la, lb) + 0.05)
    }

    /// The colour for a label drawn on the accent colour: white when it reads (4.5:1),
    /// else the scheme background when that does, else whichever of white or black contrasts more.
    public static func labelHex(onAccent accent: String, background: String) -> String {
        let white = "#FFFFFF"
        if contrast(white, accent) >= 4.5 { return white }
        if let bg = normalizedHex(background), contrast(bg, accent) >= 4.5 { return bg }
        return contrast("#000000", accent) > contrast(white, accent) ? "#000000" : white
    }

    public static func grade(_ ratio: Double) -> String {
        if ratio >= 7 { return "AAA" }
        if ratio >= 4.5 { return "AA" }
        if ratio >= 3 { return "Large text" }
        return "Low"
    }

    /// Display title of a scheme id.
    public static func title(forScheme name: String) -> String {
        switch name {
        case "falcons": return "Atlanta Falcons"
        case "": return ""
        default: return name.prefix(1).uppercased() + name.dropFirst()
        }
    }
}
