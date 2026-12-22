import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class SettingsModelTests: XCTestCase {
    func testAFreshPhoneIsForAnEngineerWithTeammatesQuiet() {
        let settings = SettingsModel(defaults: isolatedDefaults(self))
        XCTAssertEqual(settings.audience, .engineer)
        XCTAssertFalse(settings.notifyTeammates, "off by default, as on the Mac")
    }

    func testTheChoicesAreKeptForTheNextLaunch() {
        let defaults = isolatedDefaults(self)
        let settings = SettingsModel(defaults: defaults)
        settings.audience = .domainExpert
        settings.notifyTeammates = true

        let relaunched = SettingsModel(defaults: defaults)
        XCTAssertEqual(relaunched.audience, .domainExpert)
        XCTAssertTrue(relaunched.notifyTeammates)

        relaunched.audience = .engineer
        relaunched.notifyTeammates = false
        let again = SettingsModel(defaults: defaults)
        XCTAssertEqual(again.audience, .engineer)
        XCTAssertFalse(again.notifyTeammates)
    }

    func testAnUnknownStoredAudienceIsEngineer() {
        let defaults = isolatedDefaults(self)
        defaults.set("manager", forKey: SettingsModel.audienceKey)
        XCTAssertEqual(SettingsModel(defaults: defaults).audience, .engineer)
    }

    func testChangingTheTeammatesSettingSaysSoOncePerChange() {
        let settings = SettingsModel(defaults: isolatedDefaults(self))
        var heard: [Bool] = []
        settings.onNotifyTeammatesChange = { heard.append($0) }
        settings.notifyTeammates = true
        settings.notifyTeammates = true
        settings.notifyTeammates = false
        XCTAssertEqual(heard, [true, false], "setting the same value again is no change")
    }

    func testTheAudienceSaysWhatItChanges() {
        let settings = SettingsModel(defaults: isolatedDefaults(self))
        XCTAssertTrue(settings.audienceDetail.contains("models, branches"))
        settings.audience = .domainExpert
        XCTAssertTrue(settings.audienceDetail.hasPrefix("Pages leave out"))
    }

    // MARK: Your Macs

    func testYourMacsShowNameReposAndWhenLastSeen() {
        let now = Date(timeIntervalSince1970: 1_800_000_000)
        let studio: CloudMachine = Samples.decode(["machine_id": "m1", "name": "Studio", "repos": ["octo/shop", "octo/docs"],
                                                   "last_seen_at": "2027-01-15T08:00:00Z"])
        let summary = MacSummary(studio, now: now)
        XCTAssertEqual(summary.id, "m1")
        XCTAssertEqual(summary.name, "Studio")
        XCTAssertEqual(summary.repos, "octo/docs, octo/shop")
        XCTAssertEqual(summary.lastSeen, RequestList.relativeTime(studio.lastSeenAt, now: now))
        XCTAssertFalse(summary.lastSeen.isEmpty)

        let bare = MacSummary(Samples.decode(["machine_id": "m2"]), now: now)
        XCTAssertEqual(bare.name, "Unnamed Mac")
        XCTAssertEqual(bare.repos, "Syncs no repos")
        XCTAssertEqual(bare.lastSeen, "Not yet")
    }

    /// Your Macs is drawn from MacSummary alone, so it holds words and nothing that could act:
    /// no closure, no model, no client.
    func testYourMacsCarryWordsOnlySoNothingThereCanChangeAMac() async {
        let rig = Rig(self)
        let home = await rig.loadedHome()
        let macs = home.machines.map { MacSummary($0) }
        XCTAssertEqual(macs.map(\.name), ["Studio"])
        for mac in macs {
            for field in Mirror(reflecting: mac).children {
                XCTAssertTrue(field.value is String, "\(field.label ?? "?") is \(type(of: field.value))")
            }
        }
        XCTAssertTrue(rig.cloud.sent.isEmpty)
    }
}
