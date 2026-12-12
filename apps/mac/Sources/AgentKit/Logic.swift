import Foundation

/// Pure helpers that the app and its tests share.

/// Reads a keymap setting (decoded by JSONSerialization, so values are NSArray) into [String: [String]].
public func parseKeymap(_ raw: Any?) -> [String: [String]] {
    guard let dict = raw as? [String: Any] else { return [:] }
    var out: [String: [String]] = [:]
    for (action, value) in dict {
        if let list = value as? [Any] {
            let keys = list.compactMap { $0 as? String }.filter { !$0.isEmpty }
            if !keys.isEmpty { out[action] = keys }
        } else if let one = value as? String, !one.isEmpty {
            out[action] = [one]
        }
    }
    return out
}

/// Defaults overlaid with the user's bindings.
public func mergeKeymap(_ defaults: [String: [String]], _ custom: [String: [String]]) -> [String: [String]] {
    var map = defaults
    for (k, v) in custom { map[k] = v }
    return map
}

/// Splits "n, cmd+n" into ["n", "cmd+n"].
public func splitBindings(_ text: String) -> [String] {
    text.split(separator: ",").map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty }
}

/// Compare mode: one session per tool, with a model that fits the tool.
public enum Compare {
    public static let tools = ["claude", "grok"]

    /// The tool a model name belongs to, or "" when it doesn't say (mirrors the CLI).
    public static func modelTool(_ model: String) -> String {
        let m = model.lowercased()
        if m.contains("claude") || m == "opus" || m == "sonnet" || m == "haiku"
            || m.hasPrefix("opus") || m.hasPrefix("sonnet") || m.hasPrefix("haiku") {
            return "claude"
        }
        if m.contains("grok") { return "grok" }
        return ""
    }

    /// The model to send for a tool: cleared when it belongs to the other tool.
    public static func model(_ model: String, for tool: String) -> String {
        let owner = modelTool(model)
        return !owner.isEmpty && owner != tool ? "" : model
    }

    /// "fix bug" becomes "fix bug (claude)". An empty name stays empty so the daemon names it.
    public static func name(_ name: String, tool: String) -> String {
        name.isEmpty ? "" : "\(name) (\(tool))"
    }
}

/// Number text for a settings field: whole numbers without ".0", nil when unset.
public func numberText(_ n: NSNumber?) -> String {
    guard let n else { return "" }
    let d = n.doubleValue
    return d == d.rounded() && abs(d) < 1e15 ? String(n.int64Value) : String(d)
}

/// Parses a non-negative number from a text field. Empty means "unset" (nil, valid).
public func parseAmount(_ text: String) -> (value: Double?, valid: Bool) {
    let t = text.trimmingCharacters(in: .whitespaces)
    if t.isEmpty { return (nil, true) }
    guard let d = Double(t), d >= 0, d.isFinite else { return (nil, false) }
    return (d, true)
}

/// Dollar text that never invents a zero: missing or "unavailable" stays unavailable.
public func spendText(_ raw: String) -> String {
    raw.isEmpty || raw == "unavailable" ? "unavailable" : raw
}

public func formatSeconds(_ s: Int64) -> String {
    let h = s / 3600, m = (s % 3600) / 60
    return h > 0 ? "\(h)h \(m)m" : "\(m)m"
}
