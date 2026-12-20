import XCTest
@testable import AgentKit

final class WorkCostSplitTests: XCTestCase {
    func testSplitSumsEachRole() {
        let s = WorkCostSplit.split([("manager", 1.0), ("worker", 2.0), ("worker", 1.0), ("quick", 9.0)])
        XCTAssertEqual(s, WorkCostSplit.Split(manager: 1.0, worker: 3.0))
        XCTAssertEqual(s?.workerShare, 75)
        XCTAssertEqual(s?.total, 4.0)
    }

    func testNoCostMeansNoSplit() {
        XCTAssertNil(WorkCostSplit.split([]))
        XCTAssertNil(WorkCostSplit.split([("manager", nil), ("worker", nil)]))
        XCTAssertNil(WorkCostSplit.split([("quick", 3.0)]))
    }

    func testAZeroCostStillShows() {
        let s = WorkCostSplit.split([("manager", 0.0)])
        XCTAssertEqual(s?.workerShare, 0)
        XCTAssertEqual(WorkCostSplit.text(s!, hasWorker: false), "Master $0.00")
    }

    func testText() {
        let s = WorkCostSplit.Split(manager: 1.2, worker: 3.4)
        XCTAssertEqual(WorkCostSplit.text(s, hasWorker: true), "Master $1.20 · Journeyman $3.40 (74%)")
        XCTAssertEqual(WorkCostSplit.text(s, hasWorker: false), "Master $1.20")
    }
}
