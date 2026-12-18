import Foundation

/// The live box's height: a remembered size the owner sets by dragging its bottom edge. It never follows content.
public enum LiveBoxSize {
    public static let `default`: Double = 220
    public static let minimum: Double = 140
    public static let maximum: Double = 520
    public static let storageKey = "liveBox.height"

    /// Keeps a height inside the allowed range; anything that is not a usable number becomes the default.
    public static func clamp(_ height: Double) -> Double {
        guard height.isFinite, height > 0 else { return `default` }
        return min(max(height, minimum), maximum)
    }

    /// The saved height, or the default when nothing valid is stored.
    public static func saved(_ d: UserDefaults = .standard) -> Double {
        guard let v = d.object(forKey: storageKey) as? Double else { return `default` }
        return clamp(v)
    }

    public static func save(_ height: Double, _ d: UserDefaults = .standard) {
        d.set(clamp(height), forKey: storageKey)
    }
}
