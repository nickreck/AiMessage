import AgentKit
import Foundation
import Observation

/// The phone's own settings, kept in UserDefaults. They belong to the phone, not to the sign-in,
/// so signing out keeps them.
@MainActor
@Observable
public final class SettingsModel {
    /// How much technical detail the pages show: models, branches, tool details and Details are
    /// for engineers. Engineer until the person picks another.
    public var audience: UserAudience {
        didSet { defaults.set(audience.setting, forKey: Self.audienceKey) }
    }
    /// Whether teammates' items notify too, not only the person's own; off until turned on, as on
    /// the Mac.
    public var notifyTeammates: Bool {
        didSet {
            guard notifyTeammates != oldValue else { return }
            defaults.set(notifyTeammates, forKey: Self.notifyTeammatesKey)
            onNotifyTeammatesChange?(notifyTeammates)
        }
    }
    /// Called with the new value whenever notifyTeammates changes, so the push registrations
    /// can carry it.
    @ObservationIgnored public var onNotifyTeammatesChange: ((Bool) -> Void)?

    @ObservationIgnored private let defaults: UserDefaults

    /// The UserDefaults keys.
    static let audienceKey = "guild.audience"
    static let notifyTeammatesKey = "guild.notifyTeammates"

    public init(defaults: UserDefaults) {
        self.defaults = defaults
        audience = UserAudience(setting: defaults.string(forKey: Self.audienceKey) ?? "")
        notifyTeammates = defaults.bool(forKey: Self.notifyTeammatesKey)
    }

    /// What the audience choice changes on the phone, under the picker.
    public var audienceDetail: String {
        switch audience {
        case .engineer: return "Pages show the technical detail too: models, branches, tool details and Details."
        case .domainExpert: return "Pages leave out models, branches, tool details and Details."
        }
    }
}

/// One of the person's Macs as Settings lists it: words only, as nothing on the phone changes a
/// Mac.
public struct MacSummary: Identifiable, Equatable, Sendable {
    public let id: String
    public let name: String
    /// The repos it syncs, or that it syncs none.
    public let repos: String
    /// When the cloud last heard from it, as Home shows times.
    public let lastSeen: String

    public init(_ machine: CloudMachine, now: Date = Date()) {
        id = machine.machineID
        name = machine.name.isEmpty ? "Unnamed Mac" : machine.name
        repos = machine.repos.isEmpty ? "Syncs no repos" : machine.repos.map(\.slug).sorted().joined(separator: ", ")
        lastSeen = machine.lastSeenAt.map { RequestList.relativeTime($0, now: now) } ?? "Not yet"
    }
}
