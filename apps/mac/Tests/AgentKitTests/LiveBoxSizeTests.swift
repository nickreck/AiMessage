import Foundation
import XCTest
@testable import AgentKit

final class LiveBoxSizeTests: XCTestCase {
    private func defaults() -> UserDefaults {
        let name = "livebox-test-" + UUID().uuidString
        let d = UserDefaults(suiteName: name)!
        addTeardownBlock { UserDefaults.standard.removePersistentDomain(forName: name) }
        return d
    }

    func testClampKeepsTheRange() {
        XCTAssertEqual(LiveBoxSize.clamp(50), 140)
        XCTAssertEqual(LiveBoxSize.clamp(900), 520)
        XCTAssertEqual(LiveBoxSize.clamp(300), 300)
        XCTAssertEqual(LiveBoxSize.clamp(.nan), 220)
        XCTAssertEqual(LiveBoxSize.clamp(-4), 220)
    }

    func testSavedDefaultsAndRoundTrips() {
        let d = defaults()
        XCTAssertEqual(LiveBoxSize.saved(d), 220)
        LiveBoxSize.save(333, d)
        XCTAssertEqual(LiveBoxSize.saved(d), 333)
        d.set(9999.0, forKey: LiveBoxSize.storageKey)
        XCTAssertEqual(LiveBoxSize.saved(d), 520)
    }
}
