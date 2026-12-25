import XCTest
@testable import AgentKit

final class WorkTeamTests: XCTestCase {
    private typealias Piece = (id: String, builder: String, reviewer: String)

    private func group(_ sessions: [(String, String)], _ pieces: [Piece]) -> WorkTeam {
        WorkTeam.group(sessions: sessions.map { (id: $0.0, role: $0.1) }, pieces: pieces)
    }

    func testTheMasterIsSeparateFromThePieces() {
        let team = group([("m", "manager"), ("b", "worker")], [(id: "p", builder: "b", reviewer: "")])
        XCTAssertEqual(team.master, ["m"])
        XCTAssertEqual(team.pieces, ["p": ["b"]])
        XCTAssertTrue(team.others.isEmpty)
    }

    func testAPieceHasItsBuilderThenItsReviewer() {
        let team = group([("r", "reviewer"), ("b", "worker")], [(id: "p", builder: "b", reviewer: "r")])
        XCTAssertEqual(team.pieces["p"], ["b", "r"])
    }

    func testAPieceWithoutASessionHasNone() {
        let team = group([("m", "manager")], [(id: "p", builder: "", reviewer: "")])
        XCTAssertNil(team.pieces["p"])
        XCTAssertEqual(team.master, ["m"])
    }

    func testAPieceNamingASessionTheDetailDoesNotListHasNone() {
        let team = group([("m", "manager")], [(id: "p", builder: "gone", reviewer: "")])
        XCTAssertEqual(team, WorkTeam(master: ["m"]))
    }

    func testASessionNoPieceListsIsOther() {
        let team = group([("m", "manager"), ("old", "worker"), ("b", "worker")], [(id: "p", builder: "b", reviewer: "")])
        XCTAssertEqual(team.others, ["old"])
        XCTAssertTrue(team.workers.isEmpty)
    }

    func testWithoutABoardTheWorkerIsTheLoneBuilder() {
        let team = group([("m", "manager"), ("w", "worker"), ("x", "reviewer")], [])
        XCTAssertEqual(team.workers, ["w"])
        XCTAssertEqual(team.others, ["x"])
    }

    func testASessionTwoPiecesNameBelongsToTheFirst() {
        let team = group([("b", "worker")], [(id: "p1", builder: "b", reviewer: ""), (id: "p2", builder: "b", reviewer: "b")])
        XCTAssertEqual(team.pieces, ["p1": ["b"]])
    }

    func testThePlannerIsNeverAPiecesAgent() {
        let team = group([("m", "manager")], [(id: "p", builder: "m", reviewer: "")])
        XCTAssertEqual(team, WorkTeam(master: ["m"]))
    }

    func testEverySessionAppearsExactlyOnce() {
        let sessions = [("m", "manager"), ("b1", "worker"), ("r1", "reviewer"), ("b2", "worker"), ("old", "worker"), ("h", "helper")]
        let team = group(sessions, [(id: "p1", builder: "b1", reviewer: "r1"), (id: "p2", builder: "b2", reviewer: "b1")])
        let drawn = team.master + team.pieces.values.flatMap { $0 } + team.workers + team.others
        XCTAssertEqual(drawn.sorted(), sessions.map(\.0).sorted())
    }
}
