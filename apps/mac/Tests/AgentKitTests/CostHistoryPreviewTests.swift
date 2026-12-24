import Foundation
import XCTest
@testable import AgentKit

/// The cost history rows under the usage report, and the example cost record for engineers.
final class CostHistoryPreviewTests: XCTestCase {
    static let report = UsageStatisticsTests.report
    private let locale = Locale(identifier: "en_US")

    private func preview(_ json: String) throws -> UsageReportPreview {
        try UsageReportPreview(json: Data(json.utf8))
    }

    static let estimates = """
        {"pieces":12,"commissions":3,"model_fitted_at":"2026-12-20T08:00:00Z","model_basis":"history",
         "example_piece":{"work_id":"w1","piece_id":"p1","grade":3,"builder":"opus"}}
        """
    static let withEstimates = #"{"signed_in":true,"report":\#(report),"estimates":\#(estimates)}"#

    func testCostHistoryRowsSayTheCountsAndTheCloudModel() throws {
        let history = try XCTUnwrap(preview(Self.withEstimates).costHistory)
        XCTAssertEqual(history.rows(locale: locale), [
            UsageReportRow("Cost history", "12 finished pieces and 3 requests, with their grades, models, cost and time"),
            UsageReportRow("Estimates learnt from", "the Guild cloud, Dec 20, 2026"),
        ])
    }

    func testDefaultsOrNoDateSaysTheBuiltInStartingPoint() throws {
        for json in [
            #"{"signed_in":true,"report":{},"estimates":{"model_basis":"defaults","model_fitted_at":"2026-12-20T08:00:00Z"}}"#,
            #"{"signed_in":true,"report":{},"estimates":{"model_basis":"history"}}"#,
        ] {
            let history = try XCTUnwrap(preview(json).costHistory)
            XCTAssertEqual(history.rows(locale: locale).last?.value, "Guild's built-in starting point", json)
            XCTAssertEqual(history.rows(locale: locale).first?.value, "0 finished pieces and 0 requests, with their grades, models, cost and time")
        }
    }

    func testAnOlderDaemonWithoutEstimatesHasNoCostHistory() throws {
        let p = try preview(UsageStatisticsTests.signedIn)
        XCTAssertNil(p.costHistory)
        XCTAssertNil(p.exampleCostRecord)
        XCTAssertFalse(p.sections(audience: .engineer).showsExampleCostRecord)
    }

    func testTheExampleCostRecordIsExactSortedJSONForEngineersOnly() throws {
        let p = try preview(Self.withEstimates)
        let example = try XCTUnwrap(p.exampleCostRecord)
        let exact = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(example.utf8)) as? NSDictionary)
        XCTAssertEqual(exact, ["work_id": "w1", "piece_id": "p1", "grade": 3, "builder": "opus"] as NSDictionary)
        XCTAssertTrue(example.hasPrefix("{\n  \"builder\" : \"opus\",\n  \"grade\""), "sorted keys:\n\(example)")
        XCTAssertTrue(p.sections(audience: .engineer).showsExampleCostRecord)
        XCTAssertFalse(p.sections(audience: .domainExpert).showsExampleCostRecord)
    }

    func testNoExamplePieceShowsNoDisclosure() throws {
        let p = try preview(#"{"signed_in":true,"report":{},"estimates":{"pieces":0,"model_basis":"defaults"}}"#)
        XCTAssertNil(p.exampleCostRecord)
        XCTAssertFalse(p.sections(audience: .engineer).showsExampleCostRecord)
    }
}
