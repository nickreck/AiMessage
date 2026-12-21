import AgentKit
import XCTest
@testable import GuildMobileKit

@MainActor
final class NewRequestModelTests: XCTestCase {
    private var transport: StubTransport!
    private var model: NewRequestModel!

    override func setUp() async throws {
        transport = StubTransport()
        transport.answer("GET", "/v1/repos", ["repos": [["name": "shop", "title": "Web shop"], ["name": "api"]]])
        transport.answer("GET", "/v1/work/policy", ["default": 3])
        transport.answer("POST", "/v1/work", ["work": ["id": "w9", "title": "New"]])
        transport.answer("POST", "/v1/sessions", ["id": "s9"])
        model = NewRequestModel(connection: connection(transport))
        await model.load()
    }

    func testTheProjectPickerListsTheMacsProjects() {
        XCTAssertEqual(model.projects, [.init(name: "shop", title: "Web shop"), .init(name: "api", title: "api")])
        XCTAssertEqual(model.project, "shop", "the first project is picked")
    }

    func testACommissionNeedsAProjectAndAnObjective() {
        XCTAssertFalse(model.canStart)
        model.text = "Add gift cards"
        XCTAssertTrue(model.canStart)
        model.project = ""
        XCTAssertFalse(model.canStart)
        model.kind = .errand
        XCTAssertTrue(model.canStart, "an errand can run outside a project")
    }

    func testANewCommissionPostsTheObjectiveAtTheDefaultLevel() async throws {
        model.text = "  Add gift cards "
        let started = await model.start()
        XCTAssertEqual(started, .commission("w9"))
        let post = try XCTUnwrap(transport.posts.first)
        XCTAssertEqual(post.path, "/v1/work")
        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(post.body.utf8)) as? JSON)
        XCTAssertEqual(body.str("repo"), "shop")
        XCTAssertEqual(body.str("objective"), "Add gift cards")
        XCTAssertEqual(body.int("autonomy"), 3)
        XCTAssertFalse(body.bool("confirm_budget"))
        XCTAssertEqual(model.text, "", "the form clears once it started")
    }

    func testAnOverBudgetCommissionAsksFirstThenGoesAhead() async throws {
        let warning = Data(#"{"error":"over budget","budget_warning":"This month's budget is spent."}"#.utf8)
        transport.fail("POST", "/v1/work", DaemonError.http(409, "over budget", warning))
        model.text = "Add gift cards"
        let first = await model.start()
        XCTAssertNil(first)
        XCTAssertEqual(model.warning, "This month's budget is spent.")
        XCTAssertNil(model.error)

        transport.answer("POST", "/v1/work", ["work": ["id": "w9"]])
        let second = await model.start(confirmed: true)
        XCTAssertEqual(second, .commission("w9"))
        XCTAssertNil(model.warning)
        XCTAssertTrue(transport.posts.last?.body.contains(#""confirm_budget":true"#) ?? false)
    }

    func testANewErrandChecksFirstThenStartsAsAChat() async throws {
        model.kind = .errand
        model.text = "Fix the footer"
        let started = await model.start()
        XCTAssertEqual(started, .errand("s9"))
        XCTAssertEqual(transport.posts.map(\.path), ["/v1/sessions/preflight", "/v1/sessions"])
        let body = try XCTUnwrap(JSONSerialization.jsonObject(with: Data(transport.posts[1].body.utf8)) as? JSON)
        XCTAssertEqual(body.str("repo"), "shop")
        XCTAssertEqual(body.str("prompt"), "Fix the footer")
        XCTAssertEqual(body.str("mode"), "chat")
        XCTAssertTrue(body.bool("new_branch"))
        XCTAssertFalse(body.bool("no_repo"))
        XCTAssertFalse(body.bool("confirm_budget"))
    }

    func testAnErrandThatClashesAsksBeforeStarting() async {
        transport.answer("POST", "/v1/sessions/preflight", ["conflicts": ["Another errand is changing the footer"], "budget_warning": "Close to the budget."])
        model.kind = .errand
        model.text = "Fix the footer"
        let first = await model.start()
        XCTAssertNil(first)
        XCTAssertEqual(model.warning, "Another errand is changing the footer\nClose to the budget.")
        XCTAssertEqual(transport.posts.map(\.path), ["/v1/sessions/preflight"])

        let second = await model.start(confirmed: true)
        XCTAssertEqual(second, .errand("s9"))
        XCTAssertEqual(transport.posts.map(\.path), ["/v1/sessions/preflight", "/v1/sessions"], "a confirmed errand skips the check")
        XCTAssertTrue(transport.posts.last?.body.contains(#""confirm_budget":true"#) ?? false)
    }

    func testAnErrandOutsideAProjectSaysSo() {
        model.project = ""
        XCTAssertEqual(model.errandRequest(false).str("repo"), "")
        XCTAssertTrue(model.errandRequest(false).bool("no_repo"))
    }

    func testAFailureIsShown() async {
        transport.fail("POST", "/v1/work", DaemonError.http(400, "unknown project", Data()))
        model.text = "Add gift cards"
        let started = await model.start()
        XCTAssertNil(started)
        XCTAssertEqual(model.error, "unknown project")
        XCTAssertEqual(model.text, "Add gift cards", "the objective is kept to try again")
        XCTAssertFalse(model.busy)
    }
}
