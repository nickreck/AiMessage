import XCTest
@testable import AgentKit

final class MiniRailTests: XCTestCase {
    private func item(_ id: String, title: String = "Add login", status: String = "Building", needs: Int = 0, finished: Bool = false) -> RequestItem {
        RequestItem(id: id, title: title, project: "api", status: status, monogram: RequestList.monogram(title), progress: 0.5,
                    needsYou: needs, isFast: false, isFinished: finished, updatedAt: nil)
    }

    func testOpenByDefaultAndRemembered() {
        let name = "MiniRailTests.\(UUID().uuidString)"
        let d = UserDefaults(suiteName: name)!
        defer { d.removePersistentDomain(forName: name) }
        XCTAssertTrue(MiniRail.isOpen(d))
        MiniRail.save(open: false, d)
        XCTAssertFalse(MiniRail.isOpen(d))
        MiniRail.save(open: true, d)
        XCTAssertTrue(MiniRail.isOpen(d))
    }

    func testItemsKeepTheListOrder() {
        let layout = RequestListLayout(active: [item("a"), item("b")], earlier: [item("c", finished: true)], hiddenEarlier: 3)
        XCTAssertEqual(MiniRail.items(layout).map(\.id), layout.ids)
    }

    func testTooltip() {
        XCTAssertEqual(MiniRail.tooltip(item("a"), projectTitle: "API"), "Add login\nBuilding\nProject: API")
        XCTAssertEqual(MiniRail.tooltip(item("a", status: "")), "Add login")
    }

    func testAccessibilityValue() {
        XCTAssertEqual(MiniRail.accessibilityValue(item("a")), "Building")
        XCTAssertEqual(MiniRail.accessibilityValue(item("a", needs: 1)), "Building, needs you")
        XCTAssertEqual(MiniRail.accessibilityValue(item("a", status: "", needs: 3)), "needs you, 3 waiting")
    }
}
