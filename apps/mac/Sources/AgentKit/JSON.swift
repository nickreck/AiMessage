import Foundation

public typealias JSON = [String: Any]

/// Typed reads over JSONSerialization output, where every number is an NSNumber.
public extension Dictionary where Key == String, Value == Any {
    func str(_ key: String) -> String {
        if let s = self[key] as? String { return s }
        if let n = self[key] as? NSNumber { return n.stringValue }
        return ""
    }

    func double(_ key: String) -> Double? { (self[key] as? NSNumber)?.doubleValue }
    func int(_ key: String) -> Int64? { (self[key] as? NSNumber)?.int64Value }
    func bool(_ key: String) -> Bool { (self[key] as? NSNumber)?.boolValue ?? false }
    func obj(_ key: String) -> JSON { self[key] as? JSON ?? [:] }
    func list(_ key: String) -> [JSON] { self[key] as? [JSON] ?? [] }
    func strings(_ key: String) -> [String] { self[key] as? [String] ?? [] }

    /// A string-keyed map of numbers, e.g. monthly_budget.
    func numbers(_ key: String) -> [String: NSNumber] {
        guard let raw = self[key] as? [String: Any] else { return [:] }
        return raw.compactMapValues { $0 as? NSNumber }
    }
}

/// The text form of a value for POST /v1/settings, which parses the value as JSON first.
public func settingText(_ value: Any) -> String {
    guard let data = try? JSONSerialization.data(withJSONObject: value, options: [.fragmentsAllowed, .sortedKeys]) else {
        return ""
    }
    return String(data: data, encoding: .utf8) ?? ""
}
