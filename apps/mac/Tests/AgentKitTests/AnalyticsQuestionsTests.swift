import Foundation
import Testing
@testable import AgentKit

@Suite("Analytics questions")
struct AnalyticsQuestionsTests {
    // MARK: Formatting

    @Test func measuresReadInTheirUnit() {
        #expect(AnalyticsFormat.measure("sec", 45) == "45s")
        #expect(AnalyticsFormat.measure("sec", 3_660) == "1h 1m")
        #expect(AnalyticsFormat.measure("sec", 600) == "10m")
        #expect(AnalyticsFormat.measure("usd", 0.0042) == "$0.0042")
        #expect(AnalyticsFormat.measure("usd", 1_234.5) == "$1,234.50")
        #expect(AnalyticsFormat.measure("usd", 0) == "$0.00")
        #expect(AnalyticsFormat.measure("pct", 42.26) == "42.3%")
        #expect(AnalyticsFormat.measure("tokens", 41_200_000) == "41.2M")
        #expect(AnalyticsFormat.measure("tokens", 6_900) == "6.9k")
        #expect(AnalyticsFormat.measure("tokens", 412) == "412")
        #expect(AnalyticsFormat.measure("count", 41.6) == "42")
        #expect(AnalyticsFormat.measure("lines", 7) == "7")
    }

    // MARK: Answers

    private let byRole: JSON = [
        "by": ["role", "day"],
        "measures": [["key": "cost", "label": "Spend", "unit": "usd"], ["key": "prompts", "label": "Prompts", "unit": "count"]],
        "groups": [
            ["keys": ["role": "manager", "day": "2026-12-01"], "values": ["cost": 2.5, "prompts": 3]],
            ["keys": ["role": "ordinary", "day": "2026-12-02"], "values": ["cost": 1, "prompts": 1]],
        ] as [JSON],
        "totals": ["cost": 3.5, "prompts": 4],
        "notes": ["Spend is estimated."],
        "facets": ["role": [["value": "manager"]]],
        "group_count": 2,
    ]

    @Test func anAnswerReadsItsGroupsMeasuresAndTotals() {
        let a = ExploreAnswer(raw: byRole)
        #expect(a.by == ["role", "day"] && a.groups.count == 2 && !a.isEmpty)
        #expect(a.unit("cost") == "usd" && a.unit("nothing") == "count")
        #expect(a.label("prompts") == "Prompts" && a.label("nothing") == "nothing")
        #expect(a.total("cost") == 3.5 && a.value(a.groups[0], "prompts") == 3)
        #expect(a.name(a.groups[1]) == "ordinary · 2026-12-02")
        #expect(a.notes == ["Spend is estimated."] && a.facets["role"]?.count == 1 && a.groupCountText == "2 groups")
        #expect(ExploreAnswer().isEmpty && ExploreAnswer().groupCountText.isEmpty)
    }

    @Test func aTableNamesItsColumnsLabelsRolesAndAddsATotal() {
        let t = ExploreAnswer(raw: byRole).table(dimLabels: ["role": "Role"])
        #expect(t.headers == ["Role", "day", "Spend", "Prompts"])
        #expect(t.rows == [[WorkRole.analyticsLabel("manager"), "2026-12-01", "$2.50", "3"], ["ordinary", "2026-12-02", "$1.00", "1"]])
        #expect(t.total == ["Total", "", "$3.50", "4"])
        let totalsOnly = ExploreAnswer(raw: ["measures": [["key": "cost", "label": "Spend", "unit": "usd"]], "totals": ["cost": 3]])
        #expect(totalsOnly.table().total == nil && totalsOnly.table().rows.isEmpty)
    }

    @Test func aPlotKeepsTheOrderPointsComeInAndNamesItsSeries() {
        let a = ExploreAnswer(raw: [
            "by": ["day", "model"], "measures": [["key": "cost", "label": "Spend", "unit": "usd"]],
            "groups": [
                ["keys": ["day": "02", "model": "opus"], "values": ["cost": 1]],
                ["keys": ["day": "01", "model": "sonnet"], "values": ["cost": 2]],
                ["keys": ["day": "02", "model": "sonnet"], "values": ["cost": 0]],
            ] as [JSON],
        ])
        let p = a.plot("cost")
        #expect(p.xs == ["02", "01"] && p.names == ["opus", "sonnet"] && p.split && !p.isBlank)
        #expect(p.label == "Spend" && p.unit == "usd" && p.points.map(\.y) == [1, 2, 0])
        let one = ExploreAnswer(raw: ["by": ["day"], "measures": [["key": "cost", "label": "Spend", "unit": "usd"]],
                                      "groups": [["keys": ["day": "01"], "values": ["cost": 0]]] as [JSON]]).plot("cost")
        #expect(one.names == ["Spend"] && !one.split && one.isBlank && one.name(one.points[0]) == "Spend")
    }

    @Test func topSeriesKeepsTheBusiestOnes() {
        let groups: [JSON] = [("Edit", 9.0), ("Read", 1.0), ("Bash", 5.0), ("Edit", 1.0)].enumerated().map { i, g in
            ["keys": ["day": "0\(i)", "tool_name": g.0], "values": ["tool_calls": g.1]]
        }
        let top = ExploreAnswer(raw: ["by": ["day", "tool_name"], "groups": groups]).topSeries("tool_name", measure: "tool_calls", count: 2)
        #expect(top.groups.map { $0.obj("keys").str("tool_name") } == ["Edit", "Bash", "Edit"])
    }

    @Test func cellsAndCSV() {
        let a = ExploreAnswer(raw: [
            "by": ["weekday", "hour"], "measures": [["key": "active_sec", "label": "Active", "unit": "sec"]],
            "groups": [["keys": ["weekday": "Mon", "hour": "09"], "values": ["active_sec": 60]],
                       ["keys": ["weekday": "Say \"hi\", Tue", "hour": "10"], "values": ["active_sec": 1.5]]] as [JSON],
        ])
        #expect(a.cells(row: "weekday", column: "hour", measure: "active_sec")[0] == ExploreCell(row: "Mon", column: "09", value: 60))
        #expect(a.csv == "weekday,hour,active_sec\nMon,09,60.0\n\"Say \"\"hi\"\", Tue\",10,1.5\n")
    }

    // MARK: Explore's question

    private let schema = ExploreSchema(["datasets": [
        ["key": "activity", "label": "Activity", "about": "What agents did",
         "dims": [["key": "day", "label": "Day"], ["key": "repo", "label": "Project"], ["key": "session", "label": "Errand"]],
         "measures": [["key": "active_sec", "label": "Active time", "unit": "sec"], ["key": "cost", "label": "Spend", "unit": "usd"],
                      ["key": "prompts", "label": "Prompts", "unit": "count"]]] as JSON,
        ["key": "git", "label": "Git", "dims": [["key": "kind", "label": "Kind"]], "measures": [["key": "commits", "label": "Commits", "unit": "count"]]] as JSON,
    ] as [JSON]])

    @Test func theEffectiveQuestionTakesBothGroupingsExtraColumnsAndFacets() {
        var d = ExploreDraft()
        #expect(d.query == ExploreQuery(dataset: "activity", by: ["day"], measures: ["active_sec"]) && d.canAsk(schema))
        d.second = "repo"
        d.extra = ["prompts", "cost", "active_sec"]
        d.query.limit = 15
        let q = d.effective(schema)
        #expect(q.by == ["day", "repo"] && q.measures == ["active_sec", "cost", "prompts"] && q.limit == 15)
        #expect(q.facets == ["day", "repo"])
        #expect(!d.canAsk(ExploreSchema([:])))
    }

    @Test func choosingADatasetOrMeasureStartsOver() {
        var d = ExploreDraft()
        d.second = "repo"
        d.extra = ["cost"]
        d.query.limit = 50
        d.setDataset("activity", in: schema)
        #expect(d.second == "repo")
        d.setDataset("git", in: schema)
        #expect(d.query == ExploreQuery(dataset: "git", by: ["kind"], measures: ["commits"], limit: 50) && d.second.isEmpty && d.extra.isEmpty)
        d = ExploreDraft()
        d.extra = ["cost", "prompts"]
        d.setMeasure("cost")
        #expect(d.query.measures == ["cost"] && d.extra == ["prompts"])
    }

    @Test func filtersOnOneDimensionGatherAndReadPlainly() {
        var d = ExploreDraft()
        d.addFilter("repo", "guild", not: false)
        d.addFilter("repo", "website", not: false)
        d.addFilter("repo", "guild", not: false)
        d.addFilter("repo", "old", not: true)
        #expect(d.query.wheres == [.init(dim: "repo", values: ["guild", "website"]), .init(dim: "repo", values: ["old"], not: true)])
        #expect(d.filterText(d.query.wheres[0], schema) == "Project is guild or website")
        #expect(d.filterText(d.query.wheres[1], schema) == "Project is not old")
        #expect(d.dimLabels(schema) == ["day": "Day", "repo": "Project", "session": "Errand"])
    }

    @Test func theTitleNamesTheMeasureAndGroupings() {
        let d = ExploreDraft()
        let a = ExploreAnswer(raw: ["by": ["day", "repo"], "measures": [["key": "cost", "label": "Spend", "unit": "usd"]]])
        #expect(d.title(a, schema) == "Spend by Day, then Project")
        #expect(d.title(ExploreAnswer(raw: ["measures": [["key": "cost", "label": "Spend"]]]), schema) == "Spend")
    }

    // MARK: The tabs' questions

    /// The questions are the Mac window's: these paths are what its tabs asked before they moved here.
    @Test func eachTabAsksTheMacsQuestions() {
        func paths(_ tab: AnalyticsTab) -> [String] {
            tab.asks.compactMap { $0.explore?.path(.month, page: $0.previous ? 1 : 0) }
        }
        let e = "/v1/analytics/explore?"
        #expect(paths(.overview) == [
            e + "dataset=activity&period=month&page=0&measures=cost%2Cactive_sec",
            e + "dataset=activity&period=month&page=0&by=day%2Cmodel&measures=cost",
            e + "dataset=activity&period=month&page=0&by=weekday%2Chour&measures=active_sec&limit=500",
            e + "dataset=activity&period=month&page=1&measures=cost%2Cactive_sec",
        ])
        #expect(paths(.costs) == [
            e + "dataset=activity&period=month&page=0&by=session&measures=cost%2Ctotal_tokens%2Cprompts&sort=-cost&limit=10",
            e + "dataset=activity&period=month&page=0&by=repo&measures=cost&sort=-cost&limit=10",
            e + "dataset=sessions&period=month&page=0&by=work&measures=cost%2Csessions%2Cworking_sec%2Cwaiting_sec%2Clifetime_sec%2Ccommits&sort=-cost&limit=15&where=work%21%3D%28none%29",
            e + "dataset=activity&period=month&page=0&by=work&measures=cost%2Ctotal_tokens%2Cprompts&sort=-cost&limit=15&where=work%21%3D%28none%29",
            e + "dataset=activity&period=month&page=0&by=role&measures=cost%2Ctotal_tokens&sort=-cost&where=role%21%3D%28none%29%2Cordinary",
        ])
        #expect(paths(.memory) == [
            e + "dataset=memory&period=month&page=0&measures=events%2Crecalls%2Csearches%2Cexplores%2Crecords%2Chits%2Cempty%2Chit_rate%2Cavg_hits%2Cinjected_tokens%2Csaves_per_lookup",
            e + "dataset=memory&period=month&page=0&by=day%2Csource&measures=events",
            e + "dataset=memory&period=month&page=0&by=repo&measures=recalls%2Csearches%2Crecords%2Chit_rate%2Cempty&sort=-recalls&limit=15",
            e + "dataset=memory&period=month&page=0&by=session&measures=recalls%2Csearches%2Crecords%2Chit_rate&sort=-recalls&limit=15",
            e + "dataset=memory&period=month&page=0&by=query&measures=searches%2Chits%2Cempty&sort=-searches&limit=15&where=kind%3Dsearch%2Ccontext",
            e + "dataset=memory&period=month&page=0&by=query&measures=recalls%2Chits&sort=-recalls&limit=15&where=result%3Dno&where=kind%3Drecall",
        ])
        #expect(paths(.agents) == [
            e + "dataset=activity&period=month&page=0&measures=input_tokens%2Coutput_tokens%2Ccache_read_tokens%2Ccache_write_tokens%2Cthinking_tokens%2Ctotal_tokens%2Ccache_hit_rate%2Ccost_per_prompt%2Cprompts%2Ctool_calls%2Ctool_errors%2Ctool_denied%2Ctool_error_rate%2Clines_added%2Clines_removed%2Cweb_searches%2Cweb_fetches%2Capi_errors%2Ccompactions",
            e + "dataset=activity&period=month&page=0&by=day&measures=prompts",
            e + "dataset=activity&period=month&page=0&by=model&measures=cost%2Ctotal_tokens%2Coutput_tokens%2Cmessages%2Coutput_per_reply%2Ccache_hit_rate%2Cthinking_tokens%2Cactive_sec%2Cagent_sec&sort=-cost&where=model%21%3D%28none%29",
            e + "dataset=activity&period=month&page=0&by=day%2Cmodel&measures=messages&where=model%21%3D%28none%29",
            e + "dataset=activity&period=month&page=0&by=agent&measures=cost%2Ctotal_tokens%2Cagent_sec%2Cprompts%2Ctool_calls&sort=-cost",
            e + "dataset=activity&period=month&page=0&by=effort&measures=cost%2Coutput_tokens%2Cmessages%2Coutput_per_reply&where=effort%21%3D%28none%29",
            e + "dataset=activity&period=month&page=0&by=entrypoint&measures=messages%2Ccost&where=entrypoint%21%3D%28none%29",
            e + "dataset=activity&period=month&page=0&by=permission_mode&measures=tool_calls%2Ctool_denied",
            e + "dataset=activity&period=month&page=0&by=tool_name&measures=tool_calls%2Ctool_errors%2Ctool_denied%2Ctool_error_rate%2Clines_added&sort=-tool_calls&limit=25&where=tool_name%21%3D%28none%29",
            e + "dataset=activity&period=month&page=0&by=day%2Ctool_name&measures=tool_calls&where=tool_name%21%3D%28none%29",
            e + "dataset=activity&period=month&page=0&by=subagent&measures=tool_calls%2Coutput_tokens%2Ccost",
            e + "dataset=sessions&period=month&page=0&measures=sessions%2Cavg_lifetime_sec%2Cworking_sec%2Cwaiting_sec%2Capproval_sec%2Cwaiting_share%2Ccost_per_session%2Cfallbacks",
            e + "dataset=sessions&period=month&page=0&by=day&measures=sessions",
            e + "dataset=sessions&period=month&page=0&by=repo&measures=sessions%2Cworking_sec%2Cwaiting_sec%2Capproval_sec%2Ccost%2Ccommits%2Cprs%2Cprs_merged&sort=-sessions&limit=15",
        ])
        #expect(paths(.code) == [
            e + "dataset=git&period=month&page=0&measures=commits%2Cadditions%2Cdeletions%2Cprs_opened%2Cprs_merged%2Cprs_closed%2Ccomments%2Creviews%2Cinline_comments%2Cissues_opened%2Cissues_closed%2Cfiles%2Cnet_lines%2Cavg_commit_size",
            e + "dataset=prs&period=month&page=0&measures=prs%2Cmerged%2Cmerge_rate%2Cavg_time_to_merge_sec%2Cavg_size%2Ccomments%2Cci_failing%2Cfailing_checks",
            e + "dataset=git&period=month&page=0&by=day%2Ckind&measures=events",
            e + "dataset=git&period=month&page=0&by=day%2Crepo&measures=commits%2Cadditions%2Cdeletions&where=repo%21%3D%28none%29",
            e + "dataset=prs&period=month&page=0&by=state&measures=prs%2Cavg_time_to_merge_sec%2Cavg_size%2Ccomments",
            e + "dataset=todos&period=month&page=0&by=state&measures=todos%2Cavg_cycle_sec",
            e + "dataset=git&period=month&page=0&by=repo&measures=commits%2Cadditions%2Cdeletions%2Cprs_opened%2Cprs_merged%2Cprs_closed%2Ccomments%2Creviews%2Cinline_comments%2Cissues_opened%2Cissues_closed&sort=-commits&limit=25",
            e + "dataset=git&period=month&page=0&by=repo%2Cday&measures=commits%2Cadditions%2Cdeletions%2Cprs_opened%2Cprs_merged%2Cprs_closed%2Ccomments%2Creviews%2Cinline_comments%2Cissues_opened%2Cissues_closed&limit=400",
            e + "dataset=git&period=month&page=0&by=kind&measures=events&sort=-events",
            e + "dataset=git&period=month&page=0&by=author&measures=commits%2Cadditions%2Cdeletions%2Cprs_opened%2Ccomments%2Creviews&sort=-commits&limit=15&where=author%21%3D%28none%29",
        ])
        for tab in [AnalyticsTab.delivery, .quality, .questions, .explore] { #expect(paths(tab).isEmpty, "\(tab)") }
    }

    /// The reports each tab asks for are the Mac window's: its window reports and its fixed requests.
    @Test func eachTabAsksForTheReportsTheMacLoads() {
        for tab in AnalyticsTab.allCases {
            for page in [0, 2] {
                let window = AnalyticsPaths.windowReports(tab, .week, page: page)
                let mac = Set(AnalyticsPaths.fixed(tab, .week, page: page) + [window.report, window.business].compactMap { $0 })
                let phone = Set(tab.asks.filter { $0.explore == nil }.compactMap { $0.view.path(.week, page: page) })
                #expect(phone == mac, "\(tab) page \(page)")
            }
        }
        #expect(CloudAnalyticsView.explore.path(.week, page: 0) == nil)
    }

    @Test func anAskBecomesTheAnalyticsReportForThePeriodAndPage() {
        #expect(AnalyticsAsk.report(.business).action(.week, page: 2) == .analyticsReport(view: .business, period: .week, page: 2))
        #expect(AnalyticsAsk.report(.schema).action(.week, page: 2) == .analyticsReport(view: .schema))
        #expect(AnalyticsAsk.report(.questions).action(.year, page: 1) == .analyticsReport(view: .questions))
        let q = AnalyticsQuestions.Overview.totals
        #expect(AnalyticsAsk.question(q).action(.day, page: 0) == .analyticsReport(view: .explore, period: .day, page: 0, explore: q))
        #expect(AnalyticsAsk.question(q, previous: true).action(.day, page: 3) == .analyticsReport(view: .explore, period: .day, page: 4, explore: q))
        #expect(CloudAnalyticsView.allCases.filter { !$0.followsPeriod } == [.schema, .questions])
    }
}
