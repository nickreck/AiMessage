import Foundation

/// The app's preferences (window sizes, key style, last selections) are stored per bundle id.
/// The product's earlier name had its own bundle id, so a first launch under the new one would
/// start with none of them. This copies them over once.
public enum LegacySettings {
    /// Copies every preference of the earlier domain into `target`, unless `target` already has
    /// some of its own or the copy was done before. Returns whether it copied anything.
    @discardableResult
    public static func adopt(from legacy: String, into target: String, defaults: UserDefaults = .standard) -> Bool {
        let marker = "legacySettingsAdopted"
        let mine = defaults.persistentDomain(forName: target) ?? [:]
        guard mine[marker] == nil, mine.isEmpty,
              let old = defaults.persistentDomain(forName: legacy), !old.isEmpty
        else { return false }
        var merged = old
        merged[marker] = true
        defaults.setPersistentDomain(merged, forName: target)
        return true
    }

    /// The domains this build adopts: the earlier name of the release app and of the preview.
    public static func adoptForThisApp() {
        guard let id = Bundle.main.bundleIdentifier else { return }
        let legacy = id.replacingOccurrences(of: "nickreck.guild", with: "nickreck.aimessage")
        if legacy != id { adopt(from: legacy, into: id) }
    }
}
