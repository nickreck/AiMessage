import Foundation

// The one Analytics window: its tabs, its single period picker, and the requests each tab makes. The window and every tab
// read the period from here, so one picker drives every request.

/// The window's tabs, in the order they show: business first, then the detail an engineer looks for.
public enum AnalyticsTab: String, CaseIterable, Identifiable, Sendable {
    case overview, delivery, quality, forecasts, costs, agents, code, memory, questions, explore

    public var id: String { rawValue }

    public var title: String {
        switch self {
        case .overview: return "Overview"
        case .delivery: return "Delivery"
        case .quality: return "Quality"
        case .forecasts: return "Forecasts"
        case .costs: return "Costs"
        case .agents: return "Agents"
        case .code: return "Code"
        case .memory: return "Memory"
        case .questions: return "Questions"
        case .explore: return "Explore"
        }
    }

    /// One plain line under the tabs saying what the tab answers.
    public var summary: String {
        switch self {
        case .overview: return "What was delivered, what it cost and where your time went."
        case .delivery: return "What is in flight, what waits on you and how reliably work lands."
        case .quality: return "Bugs found after delivery, how fast they get fixed and how smoothly pull requests reach a merge."
        case .forecasts: return "How close cost and finish-date forecasts came, and whether they are getting better."
        case .costs: return "Where the money went: by project, type of work, stage, agent and errand."
        case .agents: return "How the agents worked: tokens, models, tools and sessions."
        case .code: return "Commits, pull requests, branches, reviews and issues."
        case .memory: return "What agents recalled, looked up and saved."
        case .questions: return "Questions builders and reviewers asked the master. The latest, whatever the period."
        case .explore: return "Ask your own question of any data set."
        }
    }

    /// Questions lists the latest questions; every other tab follows the period picker.
    public var followsPeriod: Bool { self != .questions }
}

/// The period picker: one choice for every tab, Month by default.
public enum AnalyticsPeriod: String, CaseIterable, Identifiable, Sendable {
    case day, week, month, quarter, year

    public static let standard = AnalyticsPeriod.month

    public var id: String { rawValue }

    public var label: String {
        switch self {
        case .day: return "Day"
        case .week: return "Week"
        case .month: return "Month"
        case .quarter: return "Quarter"
        case .year: return "Year"
        }
    }

    /// A period the daemon sent back, or the standard one when it is empty or unknown.
    public init(_ raw: String) { self = AnalyticsPeriod(rawValue: raw) ?? .standard }
}

/// The daemon requests of the window. `page` counts back from the current period: 0 is this one, 1 the one before.
public enum AnalyticsPaths {
    private static func query(_ period: AnalyticsPeriod, _ page: Int) -> String { "period=\(period.rawValue)&page=\(max(0, page))" }

    /// Hours, spend by agent, pull requests, branches and sessions (GET /v1/analytics).
    public static func report(_ period: AnalyticsPeriod, page: Int) -> String { "/v1/analytics?" + query(period, page) }

    /// Jobs delivered, their cost and time, with the previous period beside each (GET /v1/analytics/business).
    public static func business(_ period: AnalyticsPeriod, page: Int, csv: Bool = false) -> String {
        "/v1/analytics/business?" + query(period, page) + (csv ? "&format=csv" : "")
    }

    /// What is in flight and how delivery is going (GET /v1/analytics/delivery).
    public static func delivery(_ period: AnalyticsPeriod, page: Int, csv: Bool = false) -> String {
        "/v1/analytics/delivery?" + query(period, page) + (csv ? "&format=csv" : "")
    }

    /// Bugs found after delivery, fixes and the pull request flow (GET /v1/analytics/quality).
    public static func quality(_ period: AnalyticsPeriod, page: Int) -> String { "/v1/analytics/quality?" + query(period, page) }

    /// How close the cost and finish-date forecasts came (GET /v1/analytics/forecasts).
    public static func forecasts(_ period: AnalyticsPeriod, page: Int) -> String { "/v1/analytics/forecasts?" + query(period, page) }

    /// The datasets Explore can ask about.
    public static let schema = "/v1/analytics/schema"

    /// The latest questions; not tied to the period.
    public static let questions = "/v1/work/questions?limit=200"

    /// Whether an answer can still change: the current period (page 0) and the questions list. Past periods and the schema cannot.
    public static func isLive(path: String) -> Bool {
        if path == questions { return true }
        guard let q = path.split(separator: "?", maxSplits: 1).dropFirst().first else { return false }
        return q.split(separator: "&").contains("page=0")
    }

    /// The window-level reports a tab needs: the hours report only for the tabs that read it (those whose fixed requests list
    /// it), the business report, whose range heads the window, for every tab that follows the period, and neither for Questions.
    public static func windowReports(_ tab: AnalyticsTab, _ period: AnalyticsPeriod, page: Int) -> (report: String?, business: String?) {
        guard tab.followsPeriod else { return (nil, nil) }
        let hours = report(period, page: page)
        return (fixed(tab, period, page: page).contains(hours) ? hours : nil, business(period, page: page))
    }

    /// The fixed requests a tab makes for a period (Explore queries come on top, from ExploreQuery.path).
    public static func fixed(_ tab: AnalyticsTab, _ period: AnalyticsPeriod, page: Int) -> [String] {
        switch tab {
        case .overview, .costs, .agents, .code: return [report(period, page: page), business(period, page: page)]
        case .delivery: return [delivery(period, page: page)]
        case .quality: return [quality(period, page: page)]
        case .forecasts: return [forecasts(period, page: page)]
        case .memory: return []
        case .questions: return [questions]
        case .explore: return [schema]
        }
    }
}

/// One question for GET /v1/analytics/explore.
public struct ExploreQuery: Equatable, Sendable {
    public var dataset: String
    public var by: [String]
    public var measures: [String]
    public var wheres: [Clause]
    public var sort: String
    public var limit: Int
    public var facets: [String]

    public struct Clause: Equatable, Hashable, Sendable {
        public var dim: String
        public var values: [String]
        public var not: Bool
        public init(dim: String, values: [String], not: Bool = false) { self.dim = dim; self.values = values; self.not = not }
    }

    public init(dataset: String = "activity", by: [String] = [], measures: [String] = [], wheres: [Clause] = [], sort: String = "",
                limit: Int = 0, facets: [String] = []) {
        self.dataset = dataset; self.by = by; self.measures = measures; self.wheres = wheres
        self.sort = sort; self.limit = limit; self.facets = facets
    }

    public func path(period: String, page: Int) -> String {
        let keep = CharacterSet.alphanumerics.union(CharacterSet(charactersIn: "-._~"))
        func enc(_ s: String) -> String { s.addingPercentEncoding(withAllowedCharacters: keep) ?? s }
        var items = ["dataset=\(enc(dataset))", "period=\(enc(period))", "page=\(max(0, page))"]
        if !by.isEmpty { items.append("by=\(enc(by.joined(separator: ",")))") }
        if !measures.isEmpty { items.append("measures=\(enc(measures.joined(separator: ",")))") }
        if !sort.isEmpty { items.append("sort=\(enc(sort))") }
        if limit > 0 { items.append("limit=\(limit)") }
        if !facets.isEmpty { items.append("facets=\(enc(facets.joined(separator: ",")))") }
        for w in wheres {
            items.append("where=\(enc("\(w.dim)\(w.not ? "!" : "")=\(w.values.joined(separator: ","))"))")
        }
        return "/v1/analytics/explore?" + items.joined(separator: "&")
    }

    public func path(_ period: AnalyticsPeriod, page: Int) -> String { path(period: period.rawValue, page: page) }
}
