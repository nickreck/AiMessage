import Foundation
import XCTest
@testable import AgentKit

final class QualityReportTests: XCTestCase {
    private let spread: JSON = ["count": 4, "median_sec": 7200.0, "p90_sec": 90000.0]

    private func full() -> JSON {
        [
            "period": "month", "from": "2026-12-01", "to": "2026-12-31",
            "counts": ["found": 6, "fixed": 3, "fixing": 1, "awaiting_deploy": 1, "open": 2, "wont_fix": 1, "duplicate": 1, "reopens": 1, "reopened_bugs": 1,
                       "merged_commissions": 8, "commissions_with_bugs": 2, "fix_rate_pct": 50.0, "reopen_rate_pct": 16.7,
                       "escape_rate_pct": 25.0, "bugs_per_merged_commission": 0.75, "bugs_per_thousand_lines": 1.2] as JSON,
            "times": ["merge_to_found": spread, "found_to_fix_started": spread, "found_to_fixed": ["count": 3, "median_sec": 172800.0, "p90_sec": 400000.0] as JSON,
                      "merge_to_deployed": ["count": 2, "median_sec": 900.0, "p90_sec": 3000.0] as JSON,
                      "in_status": [["status": "open", "label": "Waiting to be fixed", "count": 5, "median_sec": 3600.0, "p90_sec": 7200.0]] as [JSON]] as JSON,
            "cost": ["total_usd": 24.5, "median_usd": 8.1, "bugs_with_fix": 3, "feature_cost_usd": 200.0, "fix_share_pct": 12.25] as JSON,
            "triage": ["triaged": 5, "failed": 1, "kind_compared": 4, "kind_agreed": 3, "kind_agreement_pct": 75.0,
                       "severity_compared": 4, "severity_agreed": 2, "severity_agreement_pct": 50.0,
                       "category_compared": 3, "category_agreed": 2, "category_agreement_pct": 66.7,
                       "impact_compared": 2, "impact_agreed": 2, "impact_agreement_pct": 100.0] as JSON,
            "breakdowns": [["key": "severity", "label": "Severity", "groups": [["value": "high", "bugs": 2, "fixed": 1, "fix_cost_usd": 10.0]] as [JSON]]] as [JSON],
            "by_category": [["category": "deployment", "label": "Deployment", "found": 2, "fixed": 1, "open": 1,
                             "found_to_fixed": spread, "severities": [["value": "critical", "bugs": 1, "fixed": 0, "fix_cost_usd": 0]] as [JSON]] as JSON,
                            ["category": "user_facing", "label": "User-facing", "found": 4, "fixed": 2, "open": 2,
                             "found_to_fixed": ["count": 0] as JSON, "severities": [] as [JSON]] as JSON] as [JSON],
            "weekly": [["week_start": "2026-12-07", "found": 3, "fixed": 1]] as [JSON],
            "top_commissions": [["work_id": "w1", "title": "Invoice export", "project": "Billing", "bugs": 3, "open": 1, "fix_cost_usd": 9.0]] as [JSON],
            "pr_flow": ["done_to_draft_ready": spread, "draft_ready_to_ready": spread, "ready_to_merged": spread, "merge_wait": spread,
                        "commissions_with_ci": 6, "ci_failures": 3, "ci_failures_per_commission": 0.5,
                        "auto_mend": ["runs": 3, "judged": 2, "succeeded": 1, "success_pct": 50.0] as JSON,
                        "manual_mend": ["runs": 1, "judged": 0, "succeeded": 0] as JSON,
                        "merged": 8, "not_merged": 2, "not_merged_pct": 20.0] as JSON,
            "notes": ["Pull requests merged before this feature are not counted."],
        ]
    }

    func testParsesAFullReport() {
        let r = QualityReport(full())
        XCTAssertEqual(r.period, "month")
        XCTAssertEqual(r.counts.found, 6)
        XCTAssertEqual(r.counts.fixRatePct, 50)
        XCTAssertEqual(r.counts.wontFix, 1)
        XCTAssertEqual(r.times.foundToFixed.medianSec, 172800)
        XCTAssertEqual(r.times.inStatus.first?.label, "Waiting to be fixed")
        XCTAssertEqual(r.cost.fixSharePct, 12.25)
        XCTAssertEqual(r.triage.kindAgreementPct, 75)
        XCTAssertEqual(r.breakdowns.first?.groups.first?.value, "high")
        XCTAssertEqual(r.weekly.first?.found, 3)
        XCTAssertEqual(r.topCommissions.first?.title, "Invoice export")
        XCTAssertEqual(r.prFlow.autoMend.successPct, 50)
        XCTAssertNil(r.prFlow.manualMend.successPct)
        XCTAssertEqual(r.notes.count, 1)
        XCTAssertEqual(r.counts.awaitingDeploy, 1)
        XCTAssertEqual(r.counts.stillToFix, 4, "open, being fixed and waiting for a deploy")
        XCTAssertEqual(r.times.mergeToDeployed.medianSec, 900)
        XCTAssertEqual(r.triage.categoryAgreementPct, 66.7)
        XCTAssertEqual(r.triage.impactCompared, 2)
        XCTAssertEqual(r.triage.impactAgreementPct, 100)
        XCTAssertFalse(r.isEmpty)
        XCTAssertFalse(r.prFlow.isEmpty)
    }

    /// The daemon sends null for every rate and spread with nothing behind it; the report keeps them nil.
    func testEmptyPeriodHasNoDataNotZeros() {
        let r = QualityReport([
            "period": "day", "counts": ["found": 0, "fixed": 0, "merged_commissions": 0, "fix_rate_pct": NSNull(), "escape_rate_pct": NSNull()] as JSON,
            "times": ["found_to_fixed": ["count": 0, "median_sec": NSNull(), "p90_sec": NSNull()] as JSON] as JSON,
            "cost": ["total_usd": 0, "median_usd": NSNull(), "bugs_with_fix": 0] as JSON,
        ])
        XCTAssertTrue(r.isEmpty)
        XCTAssertTrue(r.prFlow.isEmpty)
        XCTAssertNil(r.counts.fixRatePct)
        XCTAssertNil(r.times.foundToFixed.medianSec)
        XCTAssertNil(r.cost.medianUSD)
        XCTAssertEqual(r.tiles.map(\.value), ["0", "0", "No data", "No data", "No data", "No data"])
        XCTAssertEqual(r.tiles[0].note, "none in this period")
        XCTAssertEqual(r.tiles[5].note, "no commission merged")
        XCTAssertTrue(r.breakdowns.isEmpty)
        XCTAssertTrue(r.byCategory.isEmpty)
        XCTAssertNil(r.triage.categoryAgreementPct)
        XCTAssertNil(r.times.mergeToDeployed.medianSec)
        XCTAssertTrue(r.weekly.isEmpty)
        XCTAssertTrue(QualityReport([:]).isEmpty)
    }

    func testTiles() {
        let t = QualityReport(full()).tiles
        XCTAssertEqual(t.map(\.label), ["Bugs found", "Bugs fixed", "Fix rate", "Typical time to fix", "Typical time after merge",
                                        "Commissions with bugs"])
        XCTAssertEqual(t.map(\.value), ["6", "3", "50%", "2 days", "2 hrs", "25%"])
        XCTAssertEqual(t[0].note, "4 still to fix", "a bug waiting for its deploy is still to fix")
        XCTAssertEqual(t[1].note, "2 closed without a fix")
        XCTAssertEqual(t[5].note, "2 of 8 merged")
    }

    func testFormatting() {
        XCTAssertEqual(QualityFormat.percent(nil), "No data")
        XCTAssertEqual(QualityFormat.percent(0), "0%", "a real zero is not missing data")
        XCTAssertEqual(QualityFormat.duration(nil), "No data")
        XCTAssertEqual(QualityFormat.duration(0), "0 min")
        XCTAssertEqual(QualityFormat.average(nil), "No data")
        XCTAssertEqual(QualityFormat.average(0.75), "0.8")
        XCTAssertEqual(QualityFormat.money(nil), "No data")
        XCTAssertEqual(QualityFormat.money(8.1), "$8.10")
        let s = QualityReport.Spread(["count": 0])
        XCTAssertEqual(QualityFormat.typical(s), "No data")
        XCTAssertEqual(QualityFormat.slowEnd(s), "No data")
    }

    func testKindsOfBugComeInTheDaemonsOrderWithItsWords() {
        let kinds = QualityReport(full()).byCategory
        XCTAssertEqual(kinds.map(\.category), ["deployment", "user_facing"])
        XCTAssertEqual(kinds.map(\.label), ["Deployment", "User-facing"])
        XCTAssertEqual(kinds[0].found, 2)
        XCTAssertEqual(kinds[0].fixed, 1)
        XCTAssertEqual(kinds[0].open, 1)
        XCTAssertEqual(kinds[0].foundToFixed.medianSec, 7200)
        XCTAssertEqual(kinds[0].severities.map(\.value), ["critical"])
        XCTAssertNil(kinds[1].foundToFixed.medianSec, "a kind with nothing fixed has no time to show")
    }

    func testBreakdownValuesOfKindsAndImpactsUseTheAppsWords() {
        XCTAssertEqual(QualityFormat.label(key: "category", value: "deployment"), "Deployment")
        XCTAssertEqual(QualityFormat.label(key: "category", value: "user_facing"), "User-facing")
        XCTAssertEqual(QualityFormat.label(key: "category", value: ""), "Not set")
        XCTAssertEqual(QualityFormat.label(key: "impact", value: "one"), "One person")
        XCTAssertEqual(QualityFormat.label(key: "impact", value: "everyone"), "Everyone")
        XCTAssertEqual(QualityFormat.label(key: "severity", value: "critical"), "Critical")
        XCTAssertEqual(QualityFormat.label(key: "area", value: "cloud sync"), "Cloud sync")
        XCTAssertEqual(QualityFormat.label(key: "category", value: "weird"), "Weird", "a value the app does not know is shown plainly")
    }

    func testGroupLabelsArePlainWords() {
        XCTAssertEqual(QualityFormat.groupLabel(""), "Not set")
        XCTAssertEqual(QualityFormat.groupLabel("owner"), "Described by you")
        XCTAssertEqual(QualityFormat.groupLabel("github_issue"), "GitHub issue")
        XCTAssertEqual(QualityFormat.groupLabel("critical"), "Critical")
        XCTAssertEqual(QualityFormat.groupLabel("plan_grade"), "Plan grade")
    }

    func testMendWording() {
        let r = QualityReport(full()).prFlow
        XCTAssertEqual(QualityFormat.mend(r.autoMend), "1 of 2 worked (50%)")
        XCTAssertEqual(QualityFormat.mend(r.manualMend), "1 run, none judged yet")
        XCTAssertEqual(QualityFormat.mend(QualityReport.MendStat([:])), "No runs")
    }
}
