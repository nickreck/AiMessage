import Foundation
import Testing
@testable import AgentKit

@Suite("Analytics window")
struct AnalyticsWindowTests {
    @Test func tabsAreTheTenInOrder() {
        #expect(AnalyticsTab.allCases.map(\.title) == ["Overview", "Delivery", "Quality", "Forecasts", "Costs", "Agents", "Code", "Memory", "Questions", "Explore"])
        #expect(AnalyticsTab.allCases.allSatisfy { !$0.summary.isEmpty })
        #expect(AnalyticsTab.allCases.filter { !$0.followsPeriod } == [.questions])
    }

    @Test func qualityHasAPlainSummaryAndFollowsThePeriod() {
        #expect(AnalyticsTab.quality.title == "Quality")
        #expect(AnalyticsTab.quality.summary == "Bugs found after delivery, how fast they get fixed and how smoothly pull requests reach a merge.")
        #expect(AnalyticsTab.quality.followsPeriod)
        #expect(AnalyticsTab(rawValue: "quality") == .quality)
    }

    @Test func forecastsHasAPlainSummaryAndFollowsThePeriod() {
        #expect(AnalyticsTab.forecasts.title == "Forecasts")
        #expect(AnalyticsTab.forecasts.summary == "How close cost and finish-date forecasts came, and whether they are getting better.")
        #expect(AnalyticsTab.forecasts.followsPeriod)
        #expect(AnalyticsTab(rawValue: "forecasts") == .forecasts)
        #expect(AnalyticsTab.allCases.firstIndex(of: .forecasts) == AnalyticsTab.allCases.firstIndex(of: .quality)! + 1)
    }

    @Test func forecastsMakeOneFixedRequestForThePeriod() {
        #expect(AnalyticsPaths.fixed(.forecasts, .month, page: 1) == ["/v1/analytics/forecasts?period=month&page=1"])
        #expect(AnalyticsPaths.forecasts(.day, page: -3) == "/v1/analytics/forecasts?period=day&page=0")
        #expect(AnalyticsPaths.isLive(path: AnalyticsPaths.forecasts(.week, page: 0)))
        #expect(!AnalyticsPaths.isLive(path: AnalyticsPaths.forecasts(.week, page: 1)))
    }

    @Test func periodsRunDayToYearWithMonthFirstChosen() {
        #expect(AnalyticsPeriod.allCases.map(\.label) == ["Day", "Week", "Month", "Quarter", "Year"])
        #expect(AnalyticsPeriod.allCases.map(\.rawValue) == ["day", "week", "month", "quarter", "year"])
        #expect(AnalyticsPeriod.standard == .month)
        #expect(AnalyticsPeriod("") == .month)
        #expect(AnalyticsPeriod("decade") == .month)
        #expect(AnalyticsPeriod("quarter") == .quarter)
    }

    /// One picker drives every request: each tab's fixed requests and every explore question carry the chosen period and page.
    @Test func everyRequestCarriesThePeriodAndPage() {
        for period in AnalyticsPeriod.allCases {
            for tab in AnalyticsTab.allCases where tab.followsPeriod {
                for path in AnalyticsPaths.fixed(tab, period, page: 2) where path != AnalyticsPaths.schema {
                    #expect(path.contains("period=\(period.rawValue)&page=2"), "\(tab) \(period): \(path)")
                }
            }
            let q = ExploreQuery(dataset: "git", by: ["day"], measures: ["commits"])
            #expect(q.path(period, page: 1).contains("period=\(period.rawValue)&page=1"))
        }
        #expect(AnalyticsPaths.fixed(.questions, .day, page: 3) == [AnalyticsPaths.questions])
        #expect(AnalyticsPaths.fixed(.delivery, .week, page: 0) == ["/v1/analytics/delivery?period=week&page=0"])
        #expect(AnalyticsPaths.fixed(.quality, .month, page: 1) == ["/v1/analytics/quality?period=month&page=1"])
        #expect(AnalyticsPaths.fixed(.overview, .year, page: 1) == ["/v1/analytics?period=year&page=1", "/v1/analytics/business?period=year&page=1"])
    }

    /// The window fetches the hours report only for the tabs that read it, the business report for every tab that follows the
    /// period, and nothing for Questions.
    @Test func windowReportsOnlyWhereTheTabNeedsThem() {
        for period in AnalyticsPeriod.allCases {
            for tab in AnalyticsTab.allCases {
                let r = AnalyticsPaths.windowReports(tab, period, page: 2)
                switch tab {
                case .overview, .costs, .agents, .code:
                    #expect(r.report == AnalyticsPaths.report(period, page: 2), "\(tab) \(period)")
                    #expect(r.business == AnalyticsPaths.business(period, page: 2), "\(tab) \(period)")
                case .delivery, .quality, .forecasts, .memory, .explore:
                    #expect(r.report == nil, "\(tab) \(period)")
                    #expect(r.business == AnalyticsPaths.business(period, page: 2), "\(tab) \(period)")
                case .questions:
                    #expect(r.report == nil)
                    #expect(r.business == nil)
                }
            }
        }
        #expect(AnalyticsPaths.windowReports(.agents, .week, page: 0) == (report: "/v1/analytics?period=week&page=0", business: "/v1/analytics/business?period=week&page=0"))
    }

    @Test func pathsNeverAskForANegativePage() {
        #expect(AnalyticsPaths.report(.day, page: -4) == "/v1/analytics?period=day&page=0")
        #expect(ExploreQuery().path(.day, page: -1).contains("page=0"))
    }

    @Test func exportPathsAskForCSV() {
        #expect(AnalyticsPaths.business(.quarter, page: 0, csv: true) == "/v1/analytics/business?period=quarter&page=0&format=csv")
        #expect(AnalyticsPaths.delivery(.day, page: 1, csv: true) == "/v1/analytics/delivery?period=day&page=1&format=csv")
    }

    @Test func exploreQueryEncodesEveryPart() {
        let q = ExploreQuery(dataset: "activity", by: ["day", "model"], measures: ["cost"],
                             wheres: [.init(dim: "model", values: ["(none)"], not: true)], sort: "-cost", limit: 15, facets: ["repo"])
        let path = q.path(.week, page: 0)
        #expect(path.hasPrefix("/v1/analytics/explore?dataset=activity&period=week&page=0"))
        #expect(path.contains("by=day%2Cmodel"))
        #expect(path.contains("measures=cost"))
        #expect(path.contains("sort=-cost"))
        #expect(path.contains("limit=15"))
        #expect(path.contains("facets=repo"))
        #expect(path.contains("where=model%21%3D%28none%29"))
    }

    @Test func previousPeriodNamesCoverAllFive() {
        #expect(BusinessFormat.previousName("day") == "the day before")
        #expect(BusinessFormat.previousName("week") == "last week")
        #expect(BusinessFormat.previousName("month") == "last month")
        #expect(BusinessFormat.previousName("quarter") == "last quarter")
        #expect(BusinessFormat.previousName("year") == "last year")
        #expect(BusinessFormat.previousName("") == "last month")
    }

    @Test func fileNamesCoverAllFive() {
        #expect(BusinessFormat.fileStem(period: "day", from: "2026-12-19T00:00:00Z") == "2026-12-19")
        #expect(BusinessFormat.fileStem(period: "week", from: "2026-12-14") == "Week of 2026-12-14")
        #expect(BusinessFormat.fileStem(period: "month", from: "2026-12-01") == "2026-12")
        #expect(BusinessFormat.fileStem(period: "quarter", from: "2026-10-01") == "2026-Q4")
        #expect(BusinessFormat.fileStem(period: "year", from: "2026-01-01") == "2026")
    }

    @Test func fixtureAnswersHaveTheShapeOfTheDaemons() {
        let q = ExploreQuery(dataset: "activity", by: ["day", "model"], measures: ["cost", "messages"])
        let a = ExploreFixture.answer(q)
        #expect(a.strings("by") == ["day", "model"])
        #expect(a.list("measures").map { $0.str("unit") } == ["usd", "count"])
        let groups = a.list("groups")
        #expect(groups.count == ExploreFixture.values("day").count * ExploreFixture.values("model").count)
        #expect(groups.allSatisfy { !$0.obj("keys").str("day").isEmpty && !$0.obj("keys").str("model").isEmpty })
        let sum = groups.reduce(0.0) { $0 + ($1.obj("values").double("cost") ?? 0) }
        #expect(abs((a.obj("totals").double("cost") ?? -1) - sum) < 0.001)
    }

    @Test func fixtureAnswersAreStableAndRespectTheLimit() {
        let heat = ExploreQuery(dataset: "activity", by: ["weekday", "hour"], measures: ["active_sec"], limit: 500)
        #expect(ExploreFixture.answer(heat).list("groups").count == 7 * 24)
        let top = ExploreQuery(dataset: "activity", by: ["session"], measures: ["cost"], limit: 2)
        #expect(ExploreFixture.answer(top).list("groups").count == 2)
        let totals = ExploreQuery(dataset: "activity", measures: ["cost", "cache_hit_rate", "total_tokens", "active_sec"])
        let a = ExploreFixture.answer(totals), b = ExploreFixture.answer(totals)
        #expect(a.list("groups").isEmpty)
        for m in totals.measures { #expect(a.obj("totals").double(m) == b.obj("totals").double(m)) }
        #expect((a.obj("totals").double("cache_hit_rate") ?? 101) <= 100)
    }
}
