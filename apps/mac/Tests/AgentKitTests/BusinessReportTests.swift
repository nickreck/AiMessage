import Foundation
import Testing
@testable import AgentKit

@Suite("Business report")
struct BusinessReportTests {
    @Test func changeShowsDirectionAndOnlyColoursWhenClear() {
        let up = BusinessFormat.change(value: 12, previous: 9, better: .higher)
        #expect(up.text == "+33%" && up.direction == .up && up.tone == .good)
        let cost = BusinessFormat.change(value: 40, previous: 30, better: .lower)
        #expect(cost.text == "+33%" && cost.tone == .bad)
        let faster = BusinessFormat.change(value: 80, previous: 100, better: .lower)
        #expect(faster.text == "-20%" && faster.direction == .down && faster.tone == .good)
        let spend = BusinessFormat.change(value: 412, previous: 300, better: .neither)
        #expect(spend.tone == .neutral && spend.direction == .up)
    }

    @Test func changeHandlesNothingBefore() {
        #expect(BusinessFormat.change(value: 0, previous: 0, better: .higher).text.isEmpty)
        let fresh = BusinessFormat.change(value: 5, previous: 0, better: .higher)
        #expect(fresh.text == "New" && fresh.tone == .neutral)
        let same = BusinessFormat.change(value: 100.2, previous: 100, better: .lower)
        #expect(same.text == "No change" && same.direction == .flat && same.tone == .neutral)
    }

    @Test func durationsAreInPlainWords() {
        #expect(BusinessFormat.duration(0) == "0 min")
        #expect(BusinessFormat.duration(30) == "under a minute")
        #expect(BusinessFormat.duration(45 * 60) == "45 min")
        #expect(BusinessFormat.duration(3600) == "1 hr")
        #expect(BusinessFormat.duration(5.5 * 3600) == "5.5 hrs")
        #expect(BusinessFormat.duration(86_400 * 2.5) == "2.5 days")
        #expect(BusinessFormat.duration(-5) == "0 min")
    }

    @Test func moneyAndPercent() {
        #expect(BusinessFormat.money(34.4) == "$34.40")
        #expect(BusinessFormat.money(1234.7) == "$1,235")
        #expect(BusinessFormat.percent(10.3) == "10%")
        #expect(BusinessFormat.share(25, of: 100) == 25)
        #expect(BusinessFormat.share(5, of: 0) == 0)
    }

    @Test func datesAndFileNames() {
        #expect(BusinessFormat.range(from: "2026-10-01", to: "2026-12-31") == "Oct 1 to Dec 31, 2026")
        #expect(BusinessFormat.range(from: "2025-12-01", to: "2026-02-28") == "Dec 1, 2025 to Feb 28, 2026")
        #expect(BusinessFormat.range(from: "", to: "") == "")
        #expect(BusinessFormat.day("2026-12-01T10:00:00Z") == "Dec 1")
        #expect(BusinessFormat.fileStem(period: "quarter", from: "2026-10-01") == "2026-Q4")
        #expect(BusinessFormat.fileStem(period: "month", from: "2026-03-01") == "2026-03")
        #expect(BusinessFormat.fileStem(period: "year", from: "2026-01-01") == "2026")
        #expect(BusinessFormat.previousName("quarter") == "last quarter")
        #expect(BusinessFormat.previousName("month") == "last month")
        #expect(BusinessFormat.previousName("week") == "last week")
        #expect(BusinessFormat.fileStem(period: "day", from: "2026-12-19") == "2026-12-19")
    }

    @Test func decodesTheContractExample() {
        let json: JSON = [
            "period": "quarter", "from": "2026-10-01", "to": "2026-12-31",
            "headline": ["delivered": ["value": 12, "previous": 9], "spend_usd": ["value": 412.5, "previous": 300.1],
                         "agent_hours_per_owner_hour": ["value": 16.7, "previous": 11.1]],
            "budget": ["month_spend_usd": 140.0, "month_projection_usd": 310.0, "month_budget_usd": 500.0],
            "spend_by_stage": [["key": "rework", "label": "Redoing work", "spend_usd": 42.5]],
            "rework": ["spend_usd": 42.5, "share_pct": 10.3],
            "time_by_type": [["key": "feature", "label": "New feature", "requests": 6, "avg_lead_time_sec": 90000,
                              "stages": ["planning_sec": 3600, "awaiting_approval_sec": 1800, "building_sec": 50000, "checking_sec": 9000, "waiting_on_you_sec": 2000]]],
            "predictability": ["estimated": 10, "within": 7, "over": 2, "under": 1, "first_try_pct": 78.0, "merged_pct": 90.0],
            "requests": [["id": "w_abc", "title": "Add invoice export", "project": "Billing API", "type_label": "New feature", "state": "delivered",
                          "started_at": "2026-12-01T10:00:00Z", "lead_time_sec": 93600, "owner_sec": 1800, "spend_usd": 31.2,
                          "est_low_usd": 20.0, "est_high_usd": 40.0, "pr_url": "https://example.com/pull/42", "pr_number": 42]],
            "notes": ["A note."],
        ]
        let r = BusinessReport(json)
        #expect(r.delivered == .init(value: 12, previous: 9))
        #expect(r.spend.value == 412.5 && r.agentPerOwnerHour.previous == 11.1)
        #expect(r.monthBudget == 500 && r.monthProjection == 310)
        #expect(r.reworkSharePct == 10.3 && r.byStage.first?.label == "Redoing work")
        #expect(r.timeByType.first?.total == 66_400)
        #expect(r.predictability.within == 7 && r.predictability.mergedPct == 90)
        #expect(r.requests.first?.estimateText == "$20 to $40" && r.requests.first?.prNumber == 42)
        #expect(r.rangeText == "Oct 1 to Dec 31, 2026")
        #expect(r.notes == ["A note."] && !r.isEmpty)
    }

    @Test func emptyAndMissingKeysDecodeToZeros() {
        let r = BusinessReport([:])
        #expect(r.isEmpty && r.requests.isEmpty && r.weekly.isEmpty && r.notes.isEmpty)
        #expect(r.monthBudget == nil && r.spend == .init(value: 0, previous: 0))
        #expect(r.rangeText.isEmpty)
        let noBudget = BusinessReport(["budget": ["month_budget_usd": NSNull()]])
        #expect(noBudget.monthBudget == nil)
    }

    @Test func requestWithoutEstimateHasNoText() {
        let r = BusinessReport(["requests": [["id": "a", "title": "x"]]])
        #expect(r.requests.first?.estimateText == "")
        #expect(!r.isEmpty)
    }

    @Test func workItemReadsItsType() throws {
        let item = try #require(WorkItem(["id": "w1", "type_label": "Fix"]))
        #expect(item.typeLabel == "Fix")
        #expect(try #require(WorkItem(["id": "w2"])).typeLabel.isEmpty)
    }
}
