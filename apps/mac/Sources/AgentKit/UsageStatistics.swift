import Foundation

// The usage report a signed-in Mac sends the Guild cloud every 5 minutes (docs/cloud-sync.md, "Usage statistics"), as
// the daemon would send it now. Pure models and the call; the view is Sources/Guild/UsageStatisticsView.swift.

/// The daemon route that shows the usage report.
public enum UsageStatisticsPaths {
    public static let preview = "/v1/cloud/telemetry"
}

/// GET /v1/cloud/telemetry: the report as this Mac would send it now, whether it is signed in (it is sent only then),
/// and when the cloud last took one.
public struct UsageReportPreview: Equatable, Sendable {
    public let signedIn: Bool
    /// When the cloud last took a report; nil when none went through since the daemon started.
    public let lastSentAt: Date?
    public let report: UsageReport
    /// The report exactly as the daemon gave it, as indented JSON with sorted keys.
    public let exactReport: String

    private struct Envelope: Decodable {
        let signedIn: Bool
        let lastSentAt: Date?
        let report: UsageReport

        enum CodingKeys: String, CodingKey {
            case report
            case signedIn = "signed_in"
            case lastSentAt = "last_sent_at"
        }

        init(from decoder: Decoder) throws {
            let c = try decoder.container(keyedBy: CodingKeys.self)
            signedIn = try c.lenient(.signedIn, false)
            lastSentAt = try c.time(.lastSentAt)
            report = try c.decode(UsageReport.self, forKey: .report)
        }
    }

    /// Reads the daemon's answer.
    public init(json data: Data) throws {
        let envelope = try JSONDecoder().decode(Envelope.self, from: data)
        signedIn = envelope.signedIn
        lastSentAt = envelope.lastSentAt
        report = envelope.report
        let raw = (try JSONSerialization.jsonObject(with: data) as? [String: Any])?["report"] ?? [:]
        let exact = try JSONSerialization.data(withJSONObject: raw, options: [.prettyPrinted, .sortedKeys, .withoutEscapingSlashes])
        exactReport = String(decoding: exact, as: UTF8.self)
    }

    /// Asks the daemon. It answers whether or not this Mac is signed in, and never calls the cloud to do it.
    public static func load(from daemon: DaemonTransport) async throws -> UsageReportPreview {
        try UsageReportPreview(json: await daemon.get(UsageStatisticsPaths.preview))
    }

    /// What to show besides the rows, to `audience`.
    public func sections(audience: UserAudience) -> UsageReportSections {
        UsageReportSections(showsLastSent: signedIn, showsExactReport: audience == .engineer)
    }

    /// When the cloud last took a report, in words.
    public func lastSentText(now: Date = Date(), calendar: Calendar = .current, locale: Locale = .current) -> String {
        guard let lastSentAt else { return "Not yet" }
        return RequestList.relativeTime(lastSentAt, now: now, calendar: calendar, locale: locale)
    }
}

/// What the usage report view shows besides its rows.
public struct UsageReportSections: Equatable, Sendable {
    /// When the cloud last took a report: only while signed in, since nothing is sent otherwise.
    public let showsLastSent: Bool
    /// The report as exact JSON: for engineers only.
    public let showsExactReport: Bool
}

/// The body of PUT /v1/telemetry (wire.Telemetry): counts, names of agent tools, version numbers and cost estimates.
public struct UsageReport: Decodable, Equatable, Sendable {
    public let machineID: String
    public let appVersion: String
    public let osVersion: String
    public let arch: String
    public let audience: String
    public let agents: [String]
    public let projects: Int
    public let syncedProjects: Int
    public let openCommissions: Int
    public let openSessions: Int
    /// The month the costs cover, as YYYY-MM.
    public let month: String
    public let costMicros: Int64
    public let costByTool: [String: Int64]

    enum CodingKeys: String, CodingKey {
        case arch, audience, agents, projects, month
        case machineID = "machine_id"
        case appVersion = "app_version"
        case osVersion = "os_version"
        case syncedProjects = "synced_projects"
        case openCommissions = "open_commissions"
        case openSessions = "open_sessions"
        case costMicros = "cost_micros"
        case costByTool = "cost_by_tool"
    }

    public init(from decoder: Decoder) throws {
        let c = try decoder.container(keyedBy: CodingKeys.self)
        machineID = try c.lenient(.machineID, "")
        appVersion = try c.lenient(.appVersion, "")
        osVersion = try c.lenient(.osVersion, "")
        arch = try c.lenient(.arch, "")
        audience = try c.lenient(.audience, "")
        agents = try c.lenient(.agents, [])
        projects = try c.lenient(.projects, 0)
        syncedProjects = try c.lenient(.syncedProjects, 0)
        openCommissions = try c.lenient(.openCommissions, 0)
        openSessions = try c.lenient(.openSessions, 0)
        month = try c.lenient(.month, "")
        costMicros = try c.lenient(.costMicros, 0)
        costByTool = try c.lenient(.costByTool, [:])
    }

    /// One row per field of the report, in the order docs/cloud-sync.md lists them, each said plainly with the value this
    /// Mac sends. The month is written out in `locale`.
    public func rows(locale: Locale = .current) -> [UsageReportRow] {
        [
            UsageReportRow("A random id for this Mac, made by Guild", known(machineID)),
            UsageReportRow("Guild version", known(appVersion)),
            UsageReportRow("macOS version", known(osVersion)),
            UsageReportRow("Kind of chip", chipText),
            UsageReportRow("Set up for", audience.isEmpty ? "Not known" : UserAudience(setting: audience).title),
            UsageReportRow("Agent tools switched on", agents.isEmpty ? "None" : agents.joined(separator: ", ")),
            UsageReportRow("Projects imported", "\(projects)"),
            UsageReportRow("Projects that sync", "\(syncedProjects)"),
            UsageReportRow("Open commissions", "\(openCommissions)"),
            UsageReportRow("Open sessions, errands included", "\(openSessions)"),
            UsageReportRow("Month the costs cover", monthText(locale: locale)),
            UsageReportRow("Estimated spend so far this month", PieceText.money(costMicros)),
            UsageReportRow("Estimated spend for each agent tool", costByToolText),
        ]
    }

    private func known(_ text: String) -> String { text.isEmpty ? "Not known" : text }

    private var chipText: String {
        switch arch {
        case "arm64": return "Apple silicon"
        case "x86_64": return "Intel"
        default: return known(arch)
        }
    }

    private var costByToolText: String {
        if costByTool.isEmpty { return "None" }
        return costByTool.keys.sorted().map { "\($0) \(PieceText.money(costByTool[$0] ?? 0))" }.joined(separator: ", ")
    }

    private func monthText(locale: Locale) -> String {
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC") ?? calendar.timeZone
        let parts = month.split(separator: "-")
        guard parts.count == 2, let year = Int(parts[0]), let number = Int(parts[1]), (1...12).contains(number),
              let date = calendar.date(from: DateComponents(year: year, month: number)) else { return known(month) }
        let f = DateFormatter()
        f.calendar = calendar
        f.timeZone = calendar.timeZone
        f.locale = locale
        f.setLocalizedDateFormatFromTemplate("yMMMM")
        return f.string(from: date)
    }
}

/// One plain-language line of the usage report: what it is, and what this Mac sends for it.
public struct UsageReportRow: Identifiable, Equatable, Sendable {
    public let label: String
    public let value: String

    public var id: String { label }

    public init(_ label: String, _ value: String) {
        self.label = label
        self.value = value
    }
}
