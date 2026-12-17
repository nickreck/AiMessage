import XCTest
@testable import AgentKit

final class WorkRoleHeaderTests: XCTestCase {
    func testModelChangeIsHiddenForManagerAndWorkerOnly() {
        XCTAssertFalse(WorkRole.canChangeModel(role: "manager"))
        XCTAssertFalse(WorkRole.canChangeModel(role: "worker"))
        XCTAssertTrue(WorkRole.canChangeModel(role: "quick"))
        XCTAssertTrue(WorkRole.canChangeModel(role: ""))
    }

    func testOnlyTheWorkerComposerCarriesTheMirrorHint() {
        XCTAssertEqual(WorkRole.composerHint(role: "worker"), "Messages you send here are also passed to the manager.")
        XCTAssertNil(WorkRole.composerHint(role: "manager"))
        XCTAssertNil(WorkRole.composerHint(role: ""))
    }
}
