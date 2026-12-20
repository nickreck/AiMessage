import XCTest
@testable import AgentKit

final class WorkRoleHeaderTests: XCTestCase {
    func testModelChangeIsHiddenForBuilderAndReviewerOnly() {
        XCTAssertTrue(WorkRole.canChangeModel(role: "manager"))
        XCTAssertFalse(WorkRole.canChangeModel(role: "worker"))
        XCTAssertFalse(WorkRole.canChangeModel(role: "reviewer"))
        XCTAssertTrue(WorkRole.canChangeModel(role: "quick"))
        XCTAssertTrue(WorkRole.canChangeModel(role: ""))
    }

    func testOnlyThePlannerIsHeldToClaudeModels() {
        XCTAssertEqual(WorkRole.modelTool(role: "manager"), "claude")
        XCTAssertNil(WorkRole.modelTool(role: "worker"))
        XCTAssertNil(WorkRole.modelTool(role: "quick"))
        XCTAssertNil(WorkRole.modelTool(role: ""))
    }

    func testOnlyTheWorkerComposerCarriesTheMirrorHint() {
        XCTAssertEqual(WorkRole.composerHint(role: "worker"), "Messages you send here are also passed to the master.")
        XCTAssertNil(WorkRole.composerHint(role: "manager"))
        XCTAssertNil(WorkRole.composerHint(role: ""))
    }
}
