import Foundation

/// Made-up explore answers for the Analytics preview pages (Snapshot's "fixture:analytics", "fixture:report" and
/// "fixture:delivery"), so every tab draws without a daemon. The numbers come from a hash of the query, the group and the
/// measure: the same query always gives the same picture, and nothing random or time-dependent goes in.
public enum ExploreFixture {
    /// An answer shaped like GET /v1/analytics/explore: `by`, `measures` (key, label, unit), `groups` (keys, values) and `totals`.
    public static func answer(_ q: ExploreQuery) -> JSON {
        let measures: [JSON] = q.measures.map { ["key": $0, "label": label($0), "unit": unit($0)] }
        var rows: [[String: String]] = [[:]]
        for dim in q.by {
            rows = rows.flatMap { row in values(dim).map { v in row.merging([dim: v]) { a, _ in a } } }
        }
        if q.limit > 0 { rows = Array(rows.prefix(q.limit)) }
        let groups: [JSON] = q.by.isEmpty ? [] : rows.map { keys in
            let id = q.by.map { keys[$0] ?? "" }.joined(separator: "|")
            var vals: JSON = [:]
            for m in q.measures { vals[m] = value(m, seed: q.dataset + "|" + id) }
            return ["keys": keys as JSON, "values": vals]
        }
        var totals: JSON = [:]
        for m in q.measures {
            let u = unit(m)
            if q.by.isEmpty || u == "pct" {
                totals[m] = value(m, seed: q.dataset + "|total")
            } else {
                totals[m] = groups.reduce(0.0) { $0 + ($1.obj("values").double(m) ?? 0) }
            }
        }
        return ["by": q.by, "measures": measures, "groups": groups, "totals": totals, "notes": [String]()]
    }

    /// The values a dimension takes in the fixture: a fortnight of days, every weekday and hour, and a few names otherwise.
    public static func values(_ dim: String) -> [String] {
        switch dim {
        case "day": return (1...14).map { String(format: "2026-12-%02d", $0) }
        case "weekday": return ["Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"]
        case "hour": return (0..<24).map { String(format: "%02d", $0) }
        case "model": return ["claude-opus-5-5", "claude-sonnet-5-5", "grok-4"]
        case "tool_name": return ["Edit", "Read", "Bash", "Grep", "Write", "WebFetch"]
        case "repo": return ["aimessage", "website", "billing"]
        case "agent", "tool": return ["claude", "grok"]
        case "role": return ["manager", "worker", "reviewer", "quick"]
        case "state": return ["open", "merged", "closed"]
        case "kind": return ["commit", "pr_opened", "pr_merged", "comment", "review"]
        case "effort": return ["low", "medium", "high"]
        case "entrypoint": return ["cli", "sdk"]
        case "permission_mode": return ["default", "acceptEdits", "plan"]
        case "subagent": return ["Explore", "Plan"]
        case "source": return ["hook", "agent"]
        case "author": return ["you", "builder"]
        case "work": return ["Invoice export to CSV", "Nightly sync rewrite", "Weekly summary email"]
        case "session": return ["Fix login timeout", "Faster page loads", "Upgrade payment library"]
        case "query": return ["release labels", "keymap presets", "snapshot fixtures"]
        default: return ["first", "second", "third"]
        }
    }

    /// The unit a measure reads in, from its name.
    public static func unit(_ key: String) -> String {
        if key.contains("cost") || key.contains("spend") { return "usd" }
        if key.hasSuffix("_sec") { return "sec" }
        if key.contains("rate") || key.contains("share") || key.hasSuffix("_pct") { return "pct" }
        if key.contains("tokens") { return "tokens" }
        return "count"
    }

    static func label(_ key: String) -> String {
        let words = key.replacingOccurrences(of: "_sec", with: "").replacingOccurrences(of: "_", with: " ")
        return words.prefix(1).uppercased() + words.dropFirst()
    }

    static func value(_ key: String, seed: String) -> Double {
        let f = Double(hash(seed + "#" + key) % 1000) / 1000
        switch unit(key) {
        case "usd": return (f * 30 * 100).rounded() / 100
        case "sec": return (f * 18_000).rounded()
        case "pct": return (f * 1000).rounded() / 10
        case "tokens": return (f * 2_000_000).rounded()
        default: return (f * 120).rounded()
        }
    }

    /// FNV-1a: stable across runs, unlike Hasher.
    static func hash(_ s: String) -> UInt64 {
        var h: UInt64 = 0xcbf2_9ce4_8422_2325
        for b in s.utf8 { h = (h ^ UInt64(b)) &* 0x100_0000_01b3 }
        return h
    }
}
