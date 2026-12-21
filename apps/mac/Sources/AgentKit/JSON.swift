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

extension KeyedDecodingContainer {
    /// The value under key, or fallback when it is left out or null (Go's omitempty and nil
    /// slices). A value of the wrong type still fails.
    func lenient<T: Decodable>(_ key: Key, _ fallback: T) throws -> T {
        try decodeIfPresent(T.self, forKey: key) ?? fallback
    }

    /// The RFC 3339 time under key, as Go writes time.Time (fractional seconds and any offset
    /// allowed), or nil when it is left out, null, empty or Go's zero time. Text that is not a
    /// time fails.
    func time(_ key: Key) throws -> Date? {
        let text = try lenient(key, "")
        if text.isEmpty { return nil }
        guard let date = SessionOrder.date(text) else {
            throw DecodingError.dataCorruptedError(forKey: key, in: self, debugDescription: "\(text) is not an RFC 3339 time")
        }
        return date == goZeroTime ? nil : date
    }
}

/// Go's zero time.Time, 0001-01-01T00:00:00Z, which it writes for a time never set.
private let goZeroTime = SessionOrder.date("0001-01-01T00:00:00Z")
