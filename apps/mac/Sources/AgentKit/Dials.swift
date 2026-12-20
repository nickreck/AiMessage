import Foundation

/// One of the job dials the owner can change, as GET /v1/work/policy describes it (six: code review and testing are always
/// at the strictest, so the daemon leaves them out). Every label and sentence comes from the daemon.
public struct WorkDial: Equatable, Sendable, Identifiable {
    /// One position of the dial: 1 is the loosest, 5 the strictest.
    public struct Position: Equatable, Sendable {
        public let level: Int
        public let label: String
        public let description: String
    }

    public let id: String
    public let label: String
    public let description: String
    public let positions: [Position]

    init?(_ j: JSON) {
        guard !j.str("id").isEmpty else { return nil }
        id = j.str("id")
        label = j.str("label")
        description = j.str("description")
        positions = j.list("levels").map { l in
            Position(level: Int(l.int("level") ?? 0), label: l.str("label"), description: l.str("description"))
        }.sorted { $0.level < $1.level }
    }

    /// The position at `value`, or nil when the daemon did not send it.
    public func position(_ value: Int) -> Position? { positions.first { $0.level == value } }
}

/// The eight dial values of a job, each 1 to 5, as the daemon stores them. A job that follows its preset has no dials of its
/// own in the app. Code review and test level are among them, but the daemon keeps them at the strictest whatever is sent.
public struct WorkDials: Equatable, Sendable {
    public static let ids = ["discovery", "requirements", "planner_freedom", "plan_detail",
                             "supervision", "consult_rights", "code_review", "test_level"]
    public static let minValue = 1
    public static let maxValue = 5
    /// The middle position, which every preset uses for consult rights, and the value of a dial left out.
    public static let middle = 3

    private var values: [String: Int]

    /// All eight dials at `values`; a dial left out (or out of range) is clamped, and a missing one is the middle.
    public init(values: [String: Int] = [:]) {
        self.values = Dictionary(uniqueKeysWithValues: Self.ids.map { id in
            (id, Self.clamp(values[id] ?? Self.middle))
        })
    }

    /// Reads the dials object of a policy or preset. Nil unless all eight are present, so an older daemon gives nothing.
    public init?(_ j: JSON) {
        var values: [String: Int] = [:]
        for id in Self.ids {
            guard let v = j.int(id) else { return nil }
            values[id] = Int(v)
        }
        self.init(values: values)
    }

    public subscript(id: String) -> Int {
        get { values[id] ?? Self.middle }
        set { values[id] = Self.clamp(newValue) }
    }

    /// The body form the daemon takes: all eight keys, each a number.
    public var json: JSON {
        var out: JSON = [:]
        for id in Self.ids { out[id] = self[id] }
        return out
    }

    public static func clamp(_ value: Int) -> Int { min(max(value, minValue), maxValue) }
}

extension WorkPolicySet {
    /// The dials a preset sets, from GET /v1/work/policy. Nil before the presets load.
    public func presetDials(_ level: Int) -> WorkDials? { preset(level)?.dials }

    /// The dials a job runs on: its own fine-tuned dials, else the preset's.
    public func dials(_ level: Int, fineTuned: WorkDials?) -> WorkDials? { fineTuned ?? presetDials(level) }

    /// The dials to store or send with a level: nil when they match the preset (so the preset applies as it is),
    /// else the dials themselves. This is what makes a fine-tuned job read "Custom".
    public func customDials(_ level: Int, _ dials: WorkDials?) -> WorkDials? {
        guard let d = dials, let preset = presetDials(level), d != preset else { return nil }
        return d
    }

    /// True when the dials differ from the preset of `level`.
    public func isCustom(_ level: Int, _ dials: WorkDials?) -> Bool { customDials(level, dials) != nil }

    /// The title of the slider: the preset's name, or "Custom (from <name>)" when the dials were fine-tuned.
    public func title(_ level: Int, _ dials: WorkDials?) -> String {
        isCustom(level, dials) ? "Custom (from \(name(level)))" : name(level)
    }
}
