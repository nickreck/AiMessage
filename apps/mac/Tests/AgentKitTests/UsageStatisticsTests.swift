import Foundation
import XCTest
@testable import AgentKit

/// The usage report as the setup wizard and Settings > Cloud sync show it: read from the daemon, then said plainly.
final class UsageStatisticsTests: XCTestCase {
    static let report = """
        {"machine_id":"4f1c9a7e2b","app_version":"3.12.0","os_version":"15.2","arch":"arm64","audience":"domain_expert",
         "agents":["claude","grok"],"projects":4,"synced_projects":1,"open_commissions":2,"open_sessions":3,
         "month":"2026-12","cost_micros":12345678,"cost_by_tool":{"grok":2000000,"claude":10345678}}
        """
    static let signedIn = #"{"signed_in":true,"last_sent_at":"2026-12-22T09:30:00Z","report":\#(report)}"#
    static let signedOut = #"{"signed_in":false,"report":\#(report)}"#

    private let locale = Locale(identifier: "en_US")

    private func preview(_ json: String) throws -> UsageReportPreview {
        try UsageReportPreview(json: Data(json.utf8))
    }

    func testRowsSayEveryFieldPlainlyInTheDocsOrder() throws {
        let rows = try preview(Self.signedIn).report.rows(locale: locale)
        XCTAssertEqual(rows, [
            UsageReportRow("A random id for this Mac, made by Guild", "4f1c9a7e2b"),
            UsageReportRow("Guild version", "3.12.0"),
            UsageReportRow("macOS version", "15.2"),
            UsageReportRow("Kind of chip", "Apple silicon"),
            UsageReportRow("Set up for", "Domain expert"),
            UsageReportRow("Agent tools switched on", "claude, grok"),
            UsageReportRow("Projects imported", "4"),
            UsageReportRow("Projects that sync", "1"),
            UsageReportRow("Open commissions", "2"),
            UsageReportRow("Open sessions, errands included", "3"),
            UsageReportRow("Month the costs cover", "December 2026"),
            UsageReportRow("Estimated spend so far this month", "$12.35"),
            UsageReportRow("Estimated spend for each agent tool", "claude $10.35, grok $2.00"),
        ])
    }

    func testRowsOfAnEmptyReportSayNoneOrNotKnown() throws {
        let rows = try preview(#"{"signed_in":false,"report":{"arch":"x86_64","month":"2026-13","cost_by_tool":null}}"#)
            .report.rows(locale: locale)
        let values = Dictionary(uniqueKeysWithValues: rows.map { ($0.label, $0.value) })
        XCTAssertEqual(values["A random id for this Mac, made by Guild"], "Not known")
        XCTAssertEqual(values["macOS version"], "Not known")
        XCTAssertEqual(values["Kind of chip"], "Intel")
        XCTAssertEqual(values["Set up for"], "Not known")
        XCTAssertEqual(values["Agent tools switched on"], "None")
        XCTAssertEqual(values["Projects imported"], "0")
        XCTAssertEqual(values["Month the costs cover"], "2026-13", "a month that is not one is shown as sent")
        XCTAssertEqual(values["Estimated spend so far this month"], "$0.00")
        XCTAssertEqual(values["Estimated spend for each agent tool"], "None")
    }

    func testAChipGuildDoesNotKnowIsShownAsSent() throws {
        let rows = try preview(#"{"signed_in":false,"report":{"arch":"riscv64"}}"#).report.rows(locale: locale)
        XCTAssertEqual(rows.first { $0.label == "Kind of chip" }?.value, "riscv64")
    }

    func testTheExactReportIsTheDaemonsReportAndNothingElse() throws {
        let p = try preview(Self.signedIn)
        let exact = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(p.exactReport.utf8)) as? NSDictionary)
        let sent = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(Self.report.utf8)) as? NSDictionary)
        XCTAssertEqual(exact, sent)
        XCTAssertFalse(p.exactReport.contains("signed_in"), "only the report, not the preview around it")
        XCTAssertTrue(p.exactReport.contains("\n  \"agents\""), "indented with sorted keys:\n\(p.exactReport)")
    }

    func testSignedInWithTheTimeOfTheLastReport() throws {
        let p = try preview(Self.signedIn)
        XCTAssertTrue(p.signedIn)
        XCTAssertEqual(p.lastSentAt, ISO8601DateFormatter().date(from: "2026-12-22T09:30:00Z"))
        var calendar = Calendar(identifier: .gregorian)
        calendar.timeZone = TimeZone(identifier: "UTC")!
        let now = try XCTUnwrap(ISO8601DateFormatter().date(from: "2026-12-22T09:30:20Z"))
        XCTAssertEqual(p.lastSentText(now: now, calendar: calendar, locale: locale), "Now")
    }

    func testSignedOutHasNoLastReport() throws {
        let p = try preview(Self.signedOut)
        XCTAssertFalse(p.signedIn)
        XCTAssertNil(p.lastSentAt)
        XCTAssertEqual(p.lastSentText(), "Not yet")
    }

    func testLastSentShowsOnlyWhileSignedInAndTheExactReportOnlyToEngineers() throws {
        let signedIn = try preview(Self.signedIn), signedOut = try preview(Self.signedOut)
        XCTAssertEqual(signedIn.sections(audience: .engineer), UsageReportSections(showsLastSent: true, showsExactReport: true, showsExampleCostRecord: false))
        XCTAssertEqual(signedIn.sections(audience: .domainExpert), UsageReportSections(showsLastSent: true, showsExactReport: false, showsExampleCostRecord: false))
        XCTAssertEqual(signedOut.sections(audience: .engineer), UsageReportSections(showsLastSent: false, showsExactReport: true, showsExampleCostRecord: false))
        XCTAssertEqual(signedOut.sections(audience: .domainExpert), UsageReportSections(showsLastSent: false, showsExactReport: false, showsExampleCostRecord: false))
    }

    func testAnAnswerWithoutAReportFails() {
        XCTAssertThrowsError(try preview(#"{"signed_in":true}"#))
    }

    func testLoadAsksTheDaemonsPreview() async throws {
        let daemon = StubDaemon()
        daemon.answer("GET", UsageStatisticsPaths.preview, Self.signedIn)
        let p = try await UsageReportPreview.load(from: daemon)
        XCTAssertEqual(p.report.projects, 4)
        XCTAssertEqual(daemon.calls.map { "\($0.method) \($0.path)" }, ["GET /v1/cloud/telemetry"])
    }

    func testLoadPassesTheDaemonsRefusalOn() async {
        let daemon = StubDaemon()
        daemon.fail("GET", UsageStatisticsPaths.preview, status: 503, error: "cloud sync is not running")
        do {
            _ = try await UsageReportPreview.load(from: daemon)
            XCTFail("expected the 503")
        } catch {
            guard case .http(let status, _, _) = error as? DaemonError else { return XCTFail("\(error)") }
            XCTAssertEqual(status, 503)
        }
    }
}
