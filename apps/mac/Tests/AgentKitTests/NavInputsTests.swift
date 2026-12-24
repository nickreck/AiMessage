import Foundation
import XCTest
@testable import AgentKit

/// The work list is rebuilt only when its inputs change, so every input must change the value the cache is keyed on.
final class NavInputsTests: XCTestCase {
    private struct Errand: Equatable { var id: String; var status = "working" }

    private static let work = WorkItem(["id": "w1", "title": "Faster search", "repo": "app", "phase": "implementing"])!
    private static let teammate = CloudTeammateItem(repo: CloudRepo("o/r")!, project: "r", recordID: "w1", kind: .commission,
                                                    login: "bob", title: "T", phase: "build", sessionStatus: "", updatedAt: nil,
                                                    waiting: 0, questions: 0, closed: false, paused: false, pieces: nil, prState: "")

    private func base() -> NavInputs<Errand> {
        NavInputs(works: [Self.work], sessions: [Errand(id: "s1")], closedTasks: [Errand(id: "s0", status: "finished")],
                  teammates: [Self.teammate], query: "", stateFilter: .all, kindFilter: .all, projectFilter: "", ownerFilter: .all,
                  personFilter: "", myLogin: "alice", grouping: .project, barSort: .attention, groupLimits: [:],
                  seenResults: ["w:w1"], projectTitles: ["app": "App"], current: nil)
    }

    func testSameInputsAreEqual() {
        XCTAssertEqual(base(), base())
    }

    func testEachInputChangesTheKey() {
        let changes: [(String, (inout NavInputs<Errand>) -> Void)] = [
            ("works", { $0.works = [] }),
            ("sessions", { $0.sessions[0].status = "approval" }),
            ("closedTasks", { $0.closedTasks.append(Errand(id: "s2")) }),
            ("teammates", { $0.teammates = [] }),
            ("query", { $0.query = "search" }),
            ("stateFilter", { $0.stateFilter = .needsYou }),
            ("kindFilter", { $0.kindFilter = .tasks }),
            ("projectFilter", { $0.projectFilter = "app" }),
            ("ownerFilter", { $0.ownerFilter = .others }),
            ("personFilter", { $0.personFilter = "bob" }),
            ("myLogin", { $0.myLogin = "" }),
            ("grouping", { $0.grouping = .status }),
            ("barSort", { $0.barSort = .name }),
            ("groupLimits", { $0.groupLimits = ["repo:app": 25] }),
            ("seenResults", { $0.seenResults.insert("s0") }),
            ("projectTitles", { $0.projectTitles["app"] = "The app" }),
            ("current", { $0.current = "w:w1" }),
        ]
        // A new input added without a case here fails, so the cache cannot quietly miss it.
        XCTAssertEqual(Set(Mirror(reflecting: base()).children.compactMap(\.label)), Set(changes.map(\.0)))
        for (name, change) in changes {
            var changed = base()
            change(&changed)
            XCTAssertNotEqual(changed, base(), "changing \(name) must rebuild the list")
        }
    }
}
