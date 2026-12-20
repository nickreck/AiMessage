import Foundation
import XCTest
@testable import AgentKit

final class LegacySettingsTests: XCTestCase {
    private func domains() -> (old: String, new: String) {
        let id = UUID().uuidString
        let old = "legacy-settings-old-" + id, new = "legacy-settings-new-" + id
        addTeardownBlock {
            UserDefaults.standard.removePersistentDomain(forName: old)
            UserDefaults.standard.removePersistentDomain(forName: new)
        }
        return (old, new)
    }

    func testCopiesPreferencesOnceIntoAnEmptyDomain() {
        let (old, new) = domains()
        UserDefaults.standard.setPersistentDomain(["width": 640, "style": "mac"], forName: old)
        XCTAssertTrue(LegacySettings.adopt(from: old, into: new))
        let copied = UserDefaults.standard.persistentDomain(forName: new)
        XCTAssertEqual(copied?["width"] as? Int, 640)
        XCTAssertEqual(copied?["style"] as? String, "mac")
        // A change made afterwards is not overwritten by a second launch.
        UserDefaults.standard.setPersistentDomain(["width": 800, "legacySettingsAdopted": true], forName: new)
        XCTAssertFalse(LegacySettings.adopt(from: old, into: new))
        XCTAssertEqual(UserDefaults.standard.persistentDomain(forName: new)?["width"] as? Int, 800)
    }

    func testLeavesAnAppThatAlreadyHasPreferencesAlone() {
        let (old, new) = domains()
        UserDefaults.standard.setPersistentDomain(["width": 640], forName: old)
        UserDefaults.standard.setPersistentDomain(["width": 900], forName: new)
        XCTAssertFalse(LegacySettings.adopt(from: old, into: new))
        XCTAssertEqual(UserDefaults.standard.persistentDomain(forName: new)?["width"] as? Int, 900)
    }

    func testNothingToCopyWhenTheEarlierDomainIsEmpty() {
        let (old, new) = domains()
        XCTAssertFalse(LegacySettings.adopt(from: old, into: new))
        XCTAssertNil(UserDefaults.standard.persistentDomain(forName: new))
    }
}
