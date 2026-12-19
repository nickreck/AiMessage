import Foundation

/// One labelled value of a tool call, ready to draw.
public struct ToolField: Equatable, Sendable {
    public var label: String
    public var value: String
    /// Code-like (commands, paths, file contents): drawn in a monospaced box instead of plain text.
    public var mono: Bool
}

/// Turns the raw JSON a tool call carries into labelled fields, and tidies its result.
public enum ToolDetail {
    private static let known: [(key: String, label: String, mono: Bool)] = [
        ("description", "Description", false),
        ("command", "Command", true),
        ("file_path", "File", true),
        ("path", "Path", true),
        ("notebook_path", "Notebook", true),
        ("pattern", "Pattern", true),
        ("glob", "Glob", true),
        ("query", "Query", false),
        ("url", "URL", true),
        ("prompt", "Prompt", false),
        ("subagent_type", "Agent", false),
        ("old_string", "Replace", true),
        ("new_string", "With", true),
        ("content", "Content", true),
        ("offset", "From line", false),
        ("limit", "Lines", false),
    ]

    /// The fields of a tool's input, known ones first in reading order, the rest by name. Nil when
    /// the input is not a JSON object (it can be cut short when large), so the caller shows it raw.
    public static func fields(_ input: String) -> [ToolField]? {
        guard let data = input.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any], !obj.isEmpty else { return nil }
        var out: [ToolField] = []
        for k in known {
            if let v = obj[k.key] { out.append(ToolField(label: k.label, value: text(v), mono: k.mono)) }
        }
        let used = Set(known.map(\.key))
        for key in obj.keys.sorted() where !used.contains(key) {
            let v = text(obj[key]!)
            out.append(ToolField(label: title(key), value: v, mono: v.contains("\n") || obj[key] is [Any] || obj[key] is [String: Any]))
        }
        return out.filter { !$0.value.isEmpty }
    }

    /// The one line a collapsed tool row shows: the call's own plain description when it has one,
    /// else the daemon's summary (command, path, pattern), which is code-like and drawn monospaced.
    public static func headline(input: String, summary: String) -> (text: String, mono: Bool) {
        if let data = input.data(using: .utf8),
           let obj = try? JSONSerialization.jsonObject(with: data) as? [String: Any],
           let d = obj["description"] as? String {
            let line = d.split(whereSeparator: \.isWhitespace).joined(separator: " ")
            if !line.isEmpty { return (line, false) }
        }
        return (summary, true)
    }

    /// A result as readable text: JSON is indented, anything else is trimmed.
    public static func result(_ text: String) -> String {
        let t = text.trimmingCharacters(in: .whitespacesAndNewlines)
        guard t.hasPrefix("{") || t.hasPrefix("["), let data = t.data(using: .utf8),
              let obj = try? JSONSerialization.jsonObject(with: data),
              let pretty = try? JSONSerialization.data(withJSONObject: obj, options: [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]),
              let s = String(data: pretty, encoding: .utf8) else { return t }
        return s
    }

    /// "file_path" becomes "File path".
    static func title(_ key: String) -> String {
        let words = key.replacingOccurrences(of: "_", with: " ")
        return words.prefix(1).uppercased() + words.dropFirst()
    }

    private static func text(_ v: Any) -> String {
        switch v {
        case let s as String: return s
        case let n as NSNumber:
            return CFGetTypeID(n) == CFBooleanGetTypeID() ? (n.boolValue ? "yes" : "no") : n.stringValue
        case is NSNull: return ""
        default:
            guard JSONSerialization.isValidJSONObject(v),
                  let d = try? JSONSerialization.data(withJSONObject: v, options: [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes]),
                  let s = String(data: d, encoding: .utf8) else { return "\(v)" }
            return s
        }
    }
}
