import Foundation

/// A type that holds a secret (a GitHub token, a refresh token, a device code) and must never
/// print it: print, debugPrint, dump, string interpolation and XCTest failure messages all show
/// redactedFields instead of the stored properties.
public protocol SecretRedacting: CustomStringConvertible, CustomDebugStringConvertible, CustomReflectable {
    /// The fields to show, in order, with every secret already replaced by redacted(_:).
    var redactedFields: [(String, Any)] { get }
}

public extension SecretRedacting {
    var description: String {
        let fields = redactedFields.map { "\($0.0): \(String(reflecting: $0.1))" }
        return "\(Self.self)(\(fields.joined(separator: ", ")))"
    }

    var debugDescription: String { description }

    var customMirror: Mirror {
        Mirror(self, children: redactedFields.map { (label: $0.0, value: $0.1) }, displayStyle: .struct)
    }
}

/// What a secret prints as: whether it is set, never its value.
public struct Redacted: CustomStringConvertible, CustomDebugStringConvertible, Sendable {
    let isSet: Bool

    public var description: String { isSet ? "<redacted>" : "<none>" }
    public var debugDescription: String { description }
}

/// The printable stand-in for secret.
public func redacted(_ secret: String) -> Redacted { Redacted(isSet: !secret.isEmpty) }
