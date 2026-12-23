import Foundation
import XCTest
@testable import AgentKit

/// Keeps the Mac app and api/openapi.json honest. No daemon needed.
///
/// Run alone (for CI):  swift test --package-path apps/mac --filter ContractDriftTests
final class ContractDriftTests: XCTestCase {
    // MARK: Spec loading

    private var spec: JSON = [:]

    override func setUpWithError() throws {
        let url = DaemonFixture.repoRoot().appendingPathComponent("api/openapi.json")
        let data = try Data(contentsOf: url)
        spec = try XCTUnwrap(try JSONSerialization.jsonObject(with: data) as? JSON)
    }

    private var paths: JSON { spec.obj("paths") }
    private var schemas: JSON { spec.obj("components").obj("schemas") }

    private func operation(_ method: String, _ path: String) -> JSON? {
        paths.obj(path)[method.lowercased()] as? JSON
    }

    /// The spec path template (with the method) a concrete app path matches, preferring literal segments
    /// over {holes} so /v1/sessions/preflight is not mistaken for /v1/sessions/{id}.
    private func specPath(for appPath: String, method: String) -> String? {
        let candidates = paths.keys.filter { specMatches($0, appPath) && operation(method, $0) != nil }
        return candidates.min { $0.filter { $0 == "{" }.count < $1.filter { $0 == "{" }.count }
    }

    // MARK: Every call the app makes

    /// (method, path) pairs the Swift app issues. Path holes are written {x}.
    /// The scan test below fails if Sources/Guild mentions a /v1 path that is not covered here.
    static let calls: [(String, String)] = [
        ("GET", "/v1/health"), ("GET", "/v1/events"), ("POST", "/v1/quit"), ("POST", "/v1/viewing"),
        ("GET", "/v1/sessions"), ("POST", "/v1/sessions"), ("POST", "/v1/sessions/preflight"),
        ("GET", "/v1/sessions/{id}/attach"), ("GET", "/v1/sessions/{id}/diff"),
        ("GET", "/v1/sessions/{id}/chat"), ("GET", "/v1/sessions/{id}/chat/messages"), ("POST", "/v1/sessions/{id}/chat/send"),
        ("POST", "/v1/sessions/{id}/chat/interrupt"), ("POST", "/v1/sessions/{id}/chat/permission"), ("POST", "/v1/sessions/{id}/chat/permission-mode"), ("POST", "/v1/sessions/{id}/mode"), ("POST", "/v1/sessions/{id}/chrome"),
        ("GET", "/v1/sessions/{id}/activity"), ("POST", "/v1/sessions/{id}/summary"),
        ("POST", "/v1/sessions/{id}/close"), ("POST", "/v1/sessions/{id}/remove"), ("POST", "/v1/sessions/{id}/retry"),
        ("POST", "/v1/sessions/{id}/rename"), ("POST", "/v1/sessions/{id}/model"),
        ("POST", "/v1/sessions/{id}/ship/text"), ("POST", "/v1/sessions/{id}/ship"), ("POST", "/v1/sessions/{id}/merge"),
        ("POST", "/v1/history/{id}/reopen"), ("POST", "/v1/history/{id}/forget"), ("GET", "/v1/history"),
        ("GET", "/v1/sessions/stats"), ("GET", "/v1/cost"),
        ("GET", "/v1/budget"), ("GET", "/v1/settings"), ("POST", "/v1/settings"),
        ("GET", "/v1/update"), ("POST", "/v1/update/install"), ("GET", "/v1/doctor"),
        ("GET", "/v1/repos"), ("GET", "/v1/repos/{x}/branches"), ("GET", "/v1/repos/{x}/prs"), ("POST", "/v1/repos"), ("GET", "/v1/models"),
        ("GET", "/v1/analytics"), ("GET", "/v1/analytics/explore"), ("GET", "/v1/analytics/schema"), ("GET", "/v1/memory/status"), ("GET", "/v1/memory/review"),
        ("POST", "/v1/memory/search"), ("POST", "/v1/memory/ingest"),
        ("GET", "/v1/todos"), ("POST", "/v1/todos"), ("DELETE", "/v1/todos/{id}"),
        ("POST", "/v1/todos/{id}"), ("POST", "/v1/todos/{id}/run"), ("POST", "/v1/todos/{id}/issue"), ("GET", "/v1/todos/tags"), ("POST", "/v1/sessions/{id}/pin"),
        ("GET", "/v1/schemes"), ("POST", "/v1/schemes"), ("DELETE", "/v1/schemes/{name}"),
        ("POST", "/v1/schemes/check"), ("POST", "/v1/schemes/describe"), ("POST", "/v1/schemes/use"),
        ("GET", "/v1/setup"), ("POST", "/v1/setup/jobs"), ("GET", "/v1/setup/jobs/{id}"), ("POST", "/v1/setup/finish"),
        ("GET", "/v1/tools"), ("POST", "/v1/tools/check"), ("POST", "/v1/tools/{tool}/install"),
        ("POST", "/v1/issues"), ("POST", "/v1/terminals"), ("GET", "/v1/terminals/{id}/attach"),
        ("GET", "/v1/work"), ("POST", "/v1/work"), ("GET", "/v1/work/policy"), ("GET", "/v1/work/{id}"),
        ("GET", "/v1/work/{id}/entries"), ("GET", "/v1/work/{id}/plans"),
        ("POST", "/v1/work/{id}/autonomy"), ("POST", "/v1/work/{id}/answer"), ("POST", "/v1/work/{id}/message"), ("GET", "/v1/work/{id}/chat"), ("POST", "/v1/work/{id}/chat/read"),
        ("POST", "/v1/work/{id}/approve"), ("POST", "/v1/work/{id}/reject"), ("POST", "/v1/work/{id}/errand-requests/{entry}"),
        ("POST", "/v1/work/{id}/pause"), ("POST", "/v1/work/{id}/resume"), ("POST", "/v1/work/{id}/cancel"),
        ("POST", "/v1/work/{id}/close"), ("POST", "/v1/work/{id}/handoff-session"), ("POST", "/v1/work/{id}/restart"),
        ("POST", "/v1/work/{id}/cap"),
        ("GET", "/v1/work/routing"), ("POST", "/v1/work/routing"), ("POST", "/v1/work/routing/simulate"),
        ("POST", "/v1/work/{id}/pieces/{piece}/route"), ("POST", "/v1/work/{id}/pieces/{piece}/retry"),
        ("POST", "/v1/work/{id}/pieces/{piece}/skip"), ("POST", "/v1/work/{id}/pr/retry"),
        ("GET", "/v1/work/{id}/pieces/{piece}/reviews"), ("GET", "/v1/work/{id}/questions"), ("GET", "/v1/work/questions"),
        ("GET", "/v1/skills"), ("POST", "/v1/skills"), ("POST", "/v1/skills/import"), ("PATCH", "/v1/skills/{id}"), ("DELETE", "/v1/skills/{id}"),
        ("PUT", "/v1/skills/{id}/secrets/{name}"), ("DELETE", "/v1/skills/{id}/secrets/{name}"),
        ("GET", "/v1/skills/{id}/docs"), ("PUT", "/v1/skills/{id}/docs/{name}"), ("DELETE", "/v1/skills/{id}/docs/{name}"),
        ("GET", "/v1/rubrics"), ("POST", "/v1/rubrics/{use}"), ("PUT", "/v1/rubrics/{use}/{file}"), ("DELETE", "/v1/rubrics/{use}/{file}"), ("PUT", "/v1/rubrics/{use}/{file}/enabled"),
        ("GET", "/v1/analytics/business"),
        ("GET", "/v1/analytics/delivery"),
        ("GET", "/v1/work/{id}/pr"), ("POST", "/v1/work/{id}/pr/ready"), ("POST", "/v1/work/{id}/pr/merge"),
        ("POST", "/v1/work/{id}/pr/merge/cancel"), ("POST", "/v1/work/{id}/mend"), ("POST", "/v1/mend"),
        ("GET", "/v1/work/{id}/bugs"), ("POST", "/v1/work/{id}/bugs"), ("PATCH", "/v1/bugs/{id}"),
        ("POST", "/v1/bugs/{id}/start"), ("POST", "/v1/bugs/{id}/reopen"), ("POST", "/v1/bugs/{id}/deployed"),
        ("PATCH", "/v1/repos/{x}/deploy"), ("GET", "/v1/analytics/quality"),
        ("GET", "/v1/bugs"), ("POST", "/v1/bugs"),
        ("GET", "/v1/links"), ("POST", "/v1/links"), ("POST", "/v1/links/{id}/confirm"), ("DELETE", "/v1/links/{id}"),
        // Cloud sync (CloudSync.swift, CloudTeammates.swift): the daemon talks to the cloud for the app.
        ("GET", "/v1/cloud"), ("POST", "/v1/cloud/signin"), ("POST", "/v1/cloud/signin/poll"), ("POST", "/v1/cloud/signout"),
        ("POST", "/v1/cloud/repos"), ("GET", "/v1/cloud/records"), ("POST", "/v1/cloud/commands"),
        ("GET", "/v1/cloud/commands/{o}/{r}/{cid}"), ("GET", "/v1/cloud/approvals"), ("POST", "/v1/cloud/approvals"),
        ("POST", "/v1/cloud/share"), ("POST", "/v1/sessions/{id}/private"), ("GET", "/v1/cloud/presence"),
        // Usage statistics (UsageStatistics.swift): the report a signed-in Mac sends, as it would send it now.
        ("GET", "/v1/cloud/telemetry"),
    ]

    /// Calls whose daemon side is being built on another branch and is not in api/openapi.json yet. Move them into `calls`
    /// once the spec has them.
    static let pendingSpec: [(String, String)] = []

    func testEveryCallTheAppMakesExistsInTheSpec() {
        for (method, path) in Self.calls {
            XCTAssertNotNil(specPath(for: path, method: method), "\(method) \(path) is not in api/openapi.json")
        }
    }

    /// Greps the app sources for /v1 literals so a new call cannot dodge the table above. The
    /// cloud client's files talk to the Guild cloud, not the daemon, and are checked below.
    func testSourcesDoNotUseUnlistedPaths() throws {
        let known = Set((Self.calls + Self.pendingSpec).map(\.1))
        let found = try Self.pathLiterals(in: Self.sources().filter { !Self.cloudSources.contains($0.lastPathComponent) })
        for (file, p) in found {
            let covered = known.contains { specMatches($0, p) }
            XCTAssertTrue(covered, "\(file) uses \(p), which is not in ContractDriftTests.calls")
        }
        XCTAssertGreaterThan(found.count, 20)
    }

    private static func sources() -> [URL] {
        let dir = DaemonFixture.repoRoot().appendingPathComponent("apps/mac/Sources")
        return FileManager.default.enumerator(at: dir, includingPropertiesForKeys: nil)!
            .compactMap { $0 as? URL }.filter { $0.pathExtension == "swift" }
    }

    /// The /v1 path literals in files, with "\(repo.slug)" written {o}/{r} and every other
    /// "\(id)" hole {x}, and "/v1/todos/" + x style suffixes trimmed.
    private static func pathLiterals(in files: [URL]) throws -> [(file: String, path: String)] {
        XCTAssertFalse(files.isEmpty)
        let regex = try NSRegularExpression(pattern: #""(/v1/[^"?]*)"#)
        var found: [(String, String)] = []
        for file in files {
            let text = try String(contentsOf: file, encoding: .utf8)
            for m in regex.matches(in: text, range: NSRange(text.startIndex..., in: text)) {
                var p = String(text[Range(m.range(at: 1), in: text)!])
                p = p.replacingOccurrences(of: #"\(repo.slug)"#, with: "{o}/{r}")
                p = p.replacingOccurrences(of: #"\\\([^)]*\)"#, with: "{x}", options: .regularExpression)
                if p.hasSuffix("/") { p.removeLast() }
                found.append((file.lastPathComponent, p))
            }
        }
        return found
    }

    // MARK: Calls to the Guild cloud

    /// The files that talk to the Guild cloud instead of the daemon.
    static let cloudSources: Set<String> = ["CloudClient.swift"]

    /// (method, path) pairs CloudClient sends. The cloud service has no openapi.json, so they are
    /// checked against its route table in internal/cloud/server.go.
    static let cloudCalls: [(String, String)] = [
        ("GET", "/v1/me"), ("GET", "/v1/machines"), ("GET", "/v1/repos/{o}/{r}/records"), ("GET", "/v1/repos/{o}/{r}/feed"),
        ("POST", "/v1/repos/{o}/{r}/commands"), ("GET", "/v1/repos/{o}/{r}/commands/{cid}"),
        ("PUT", "/v1/repos/{o}/{r}/presence"), ("PUT", "/v1/repos/{o}/{r}/push/{device}"),
        ("DELETE", "/v1/repos/{o}/{r}/push/{device}"), ("GET", "/v1/me/records/reply/{cid}"),
    ]

    func testEveryCloudCallIsARouteOfTheCloudService() throws {
        let url = DaemonFixture.repoRoot().appendingPathComponent("internal/cloud/server.go")
        let text = try String(contentsOf: url, encoding: .utf8)
        let regex = try NSRegularExpression(pattern: #""(GET|POST|PUT|PATCH|DELETE) (/v1/[^"]*)""#)
        let routes = regex.matches(in: text, range: NSRange(text.startIndex..., in: text)).map { m in
            (String(text[Range(m.range(at: 1), in: text)!]),
             String(text[Range(m.range(at: 2), in: text)!]).replacingOccurrences(of: "...}", with: "}"))
        }
        XCTAssertGreaterThan(routes.count, 5, "the route table moved; update this test")
        for (method, path) in Self.cloudCalls {
            XCTAssertTrue(routes.contains { $0.0 == method && specMatches($0.1, path) },
                          "\(method) \(path) is not a route in internal/cloud/server.go")
        }
    }

    func testCloudSourcesUseOnlyListedCloudPaths() throws {
        let files = Self.sources().filter { Self.cloudSources.contains($0.lastPathComponent) }
        XCTAssertEqual(files.count, Self.cloudSources.count)
        let found = try Self.pathLiterals(in: files)
        let known = Self.cloudCalls.map(\.1)
        for (file, p) in found {
            XCTAssertTrue(known.contains { specMatches($0, p) }, "\(file) uses \(p), which is not in ContractDriftTests.cloudCalls")
        }
        XCTAssertEqual(Set(found.map(\.path)).count, Set(known).count, "every listed cloud call is made")
    }

    // MARK: Cloud bodies and actions

    /// The Go types the apps decode from the cloud or send to it, each with the Swift type's keys. Every key one side
    /// has, the other has too, so a field the Mac starts publishing fails here until the apps read it.
    static let cloudBodies: [(file: String, goType: String, swiftKeys: [String])] = [
        ("internal/cloudsync/bodies.go", "WorkBody", keys(CloudWork.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "PieceBody", keys(CloudPiece.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "PullRequestBody", keys(CloudPullRequest.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "OverlapBody", keys(CloudOverlap.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "ConsultBody", keys(CloudConsult.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "BudgetBody", keys(CloudBudgetWaiting.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "ReportBody", keys(CloudFinalReport.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "AgentBody", keys(CloudAgent.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "BugBody", keys(CloudBug.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "PlanBody", keys(CloudPlan.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "QuestionBody", keys(CloudQuestion.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "EntryBody", keys(CloudWorkEntry.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "SessionBody", keys(CloudSession.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "PermissionBody", keys(CloudPermission.CodingKeys.self)),
        ("internal/cloudsync/bodies.go", "TodoBody", keys(CloudTodo.CodingKeys.self)),
        ("internal/cloud/wire/wire.go", "Presence", keys(CloudPresenceAnswer.CodingKeys.self)),
        // The daemon's viewers (GET /v1/cloud/presence) add the repo, which the cloud's leave to the call.
        ("internal/cloud/wire/wire.go", "Viewer", keys(CloudViewer.CodingKeys.self).filter { $0 != "repo" }),
        ("internal/cloud/wire/wire.go", "PresencePut", keys(PresencePut.CodingKeys.self)),
        ("internal/cloud/wire/wire.go", "PresenceItem", keys(CloudPresenceItem.CodingKeys.self)),
        ("internal/cloud/wire/wire.go", "PushDevice", keys(CloudPushDevice.CodingKeys.self)),
        // A stored reply is the Mac's reply with who wrote it and when.
        ("internal/cloud/wire/wire.go", "Reply", keys(CloudReply.CodingKeys.self).filter { !storedReplyKeys.contains($0) }),
        ("internal/cloud/wire/wire.go", "StoredReply", storedReplyKeys),
        ("internal/cloud/wire/kinds.go", "SessionShipArgs", keys(CloudShip.CodingKeys.self)),
        ("internal/cloud/wire/kinds.go", "ExploreArgs", keys(ExploreQuery.CodingKeys.self)),
        ("internal/cloud/wire/kinds.go", "ExploreClause", keys(ExploreQuery.Clause.CodingKeys.self)),
        ("internal/cloud/wire/kinds.go", "AnalyticsReportArgs", keys(CloudAction.AnalyticsArgs.CodingKeys.self)),
        ("internal/cloud/wire/kinds.go", "WorkMendArgs", keys(CloudAction.MendArgs.CodingKeys.self)),
        // A Mend of any pull request is a work item's Mend with the pull request's number.
        ("internal/cloud/wire/kinds.go", "MendStartArgs",
         keys(CloudAction.MendStartArgs.CodingKeys.self).filter { !keys(CloudAction.MendArgs.CodingKeys.self).contains($0) }),
        ("internal/cloud/wire/kinds.go", "BugFileArgs", keys(CloudAction.BugFileArgs.CodingKeys.self)),
        ("internal/cloud/wire/kinds.go", "BugArgs", keys(CloudAction.BugArgs.CodingKeys.self)),
        // Starting a bug's fix names the bug as every bug action does, and how to fix it.
        ("internal/cloud/wire/kinds.go", "BugStartArgs",
         keys(CloudAction.BugStartArgs.CodingKeys.self).filter { !keys(CloudAction.BugArgs.CodingKeys.self).contains($0) }),
        // A work.create's errand options sit beside its kind, objective and title, as Go embeds ErrandOptions.
        ("internal/cloud/wire/kinds.go", "WorkCreateArgs", keys(CloudAction.CreateArgs.CodingKeys.self)),
        ("internal/cloud/wire/kinds.go", "ErrandOptions", keys(CloudErrandOptions.CodingKeys.self)),
        ("internal/cloud/wire/kinds.go", "WorkCompareArgs", keys(CloudAction.CompareArgs.CodingKeys.self)),
        ("internal/cloud/wire/kinds.go", "PieceArgs", keys(CloudAction.PieceArgs.CodingKeys.self)),
        // Routing a piece names the piece as every piece action does, and the model to move it to.
        ("internal/cloud/wire/kinds.go", "WorkPieceRouteArgs",
         keys(CloudAction.PieceRouteArgs.CodingKeys.self).filter { !keys(CloudAction.PieceArgs.CodingKeys.self).contains($0) }),
        ("internal/cloud/wire/kinds.go", "WorkRestartArgs", keys(CloudAction.RestartArgs.CodingKeys.self)),
        ("internal/cloud/wire/kinds.go", "WorkAutonomyArgs", keys(CloudAction.AutonomyArgs.CodingKeys.self)),
        ("internal/cloud/wire/kinds.go", "Dials", WorkDials.ids),
        ("internal/cloud/wire/kinds.go", "MachineOptionsArgs", keys(CloudAction.MachineOptionsArgs.CodingKeys.self)),
        ("internal/daemon/cloud.go", "CloudMachineOptions", keys(CloudMachineOptions.CodingKeys.self)),
        ("internal/agents/agents.go", "Model", keys(CloudModel.CodingKeys.self)),
    ]

    private static let storedReplyKeys = ["machine_id", "updated_at"]

    private static func keys<K: CodingKey & CaseIterable>(_: K.Type) -> [String] { K.allCases.map(\.stringValue) }

    /// The JSON keys of a Go struct: the names of its json tags.
    private static func goKeys(_ type: String, in file: String) throws -> Set<String> {
        let text = try String(contentsOf: DaemonFixture.repoRoot().appendingPathComponent(file), encoding: .utf8)
        guard let start = text.range(of: "type \(type) struct {\n"), let end = text.range(of: "\n}", range: start.upperBound..<text.endIndex) else {
            XCTFail("no struct \(type) in \(file)")
            return []
        }
        let body = String(text[start.upperBound..<end.lowerBound])
        let regex = try NSRegularExpression(pattern: #"json:"([^,"]+)"#)
        return Set(regex.matches(in: body, range: NSRange(body.startIndex..., in: body)).map { String(body[Range($0.range(at: 1), in: body)!]) })
    }

    func testCloudBodiesHaveTheGoKeysExactly() throws {
        for (file, type, swift) in Self.cloudBodies {
            let go = try Self.goKeys(type, in: file)
            XCTAssertFalse(go.isEmpty, type)
            XCTAssertEqual(Set(swift).subtracting(go).sorted(), [], "\(type): the apps read keys Go does not send")
            XCTAssertEqual(go.subtracting(swift).sorted(), [], "\(type): Go sends keys the apps do not read")
        }
    }

    /// The phone's pull request buttons follow the state the Mac publishes on the work record.
    func testThePullRequestCarriesTheStateThePhoneFollows() throws {
        let go = try Self.goKeys("PullRequestBody", in: "internal/cloudsync/bodies.go")
        let swift = Set(Self.keys(CloudPullRequest.CodingKeys.self))
        for key in ["draft", "merge_waiting", "mend_running"] {
            XCTAssertTrue(go.contains(key), "PullRequestBody has no \(key)")
            XCTAssertTrue(swift.contains(key), "CloudPullRequest does not read \(key)")
        }
    }

    /// The phone's "How involved" and Skip read the dials, piece dependencies and policy list the Mac publishes.
    func testTheCloudCarriesWhatThePhonesDialsAndSkipRead() throws {
        for (file, type, swift, key) in [("internal/cloudsync/bodies.go", "WorkBody", Self.keys(CloudWork.CodingKeys.self), "dials"),
                                         ("internal/cloudsync/bodies.go", "PieceBody", Self.keys(CloudPiece.CodingKeys.self), "depends_on"),
                                         ("internal/daemon/cloud.go", "CloudMachineOptions", Self.keys(CloudMachineOptions.CodingKeys.self), "policy")] {
            XCTAssertTrue(try Self.goKeys(type, in: file).contains(key), "\(type) has no \(key)")
            XCTAssertTrue(swift.contains(key), "the apps do not read \(type).\(key)")
        }
    }

    /// The commission page's Details read work.Health as the Mac reads a detail's health.
    func testTheHealthTheAppsReadIsWorkHealth() throws {
        let go = try Self.goKeys("Health", in: "internal/work/loop.go")
        for key in ["rounds", "restarts", "send_failures", "panics", "last_reconcile_at"] {
            XCTAssertTrue(go.contains(key), "work.Health has no \(key)")
        }
    }

    /// Every action of internal/cloud/wire/kinds.go is a CloudAction with the same name and target kind, and no other.
    func testEveryCloudActionIsTheServicesWithItsTargetKind() throws {
        let text = try String(contentsOf: DaemonFixture.repoRoot().appendingPathComponent("internal/cloud/wire/kinds.go"), encoding: .utf8)
        func pairs(_ pattern: String) throws -> [String: String] {
            let regex = try NSRegularExpression(pattern: pattern)
            return Dictionary(regex.matches(in: text, range: NSRange(text.startIndex..., in: text)).map {
                (String(text[Range($0.range(at: 1), in: text)!]), String(text[Range($0.range(at: 2), in: text)!]))
            }, uniquingKeysWith: { a, _ in a })
        }
        let names = try pairs(#"\b(Action\w+)\s*=\s*"([^"]+)""#)
        let kinds = try pairs(#"\b(Kind\w+)\s*=\s*"([^"]+)""#)
        let specs = try pairs(#"\b(Action\w+):\s*\{(Kind\w+),"#)
        var service: [String: String] = [:]
        for (constant, kind) in specs { service[try XCTUnwrap(names[constant], constant)] = try XCTUnwrap(kinds[kind], kind) }
        XCTAssertGreaterThan(service.count, 10, "the action table moved; update this test")

        let app = Dictionary(CloudWireTests.actions.map { ($0.0.name, $0.0.targetKind) }, uniquingKeysWith: { a, _ in a })
        XCTAssertEqual(app, service)
    }

    /// The values the apps send or read for the service's closed lists (views, periods, Mend focuses, reply kinds and
    /// states) are the service's, and no others.
    func testTheCloudsClosedListsAreTheApps() throws {
        let text = try String(contentsOf: DaemonFixture.repoRoot().appendingPathComponent("internal/cloud/wire/kinds.go"), encoding: .utf8)
            + String(contentsOf: DaemonFixture.repoRoot().appendingPathComponent("internal/cloud/wire/wire.go"), encoding: .utf8)
        func values(_ prefix: String) throws -> Set<String> {
            let regex = try NSRegularExpression(pattern: #"\b"# + prefix + #"\w+\s*=\s*"([^"]+)""#)
            return Set(regex.matches(in: text, range: NSRange(text.startIndex..., in: text)).map { String(text[Range($0.range(at: 1), in: text)!]) })
        }
        XCTAssertEqual(try values("View"), Set(CloudAnalyticsView.allCases.map(\.rawValue)))
        XCTAssertEqual(try values("Period"), Set(AnalyticsPeriod.allCases.map(\.rawValue)))
        XCTAssertEqual(try values("MendFix"), Set(MendFix.allCases.map(\.rawValue)))
        XCTAssertEqual(try values("Reply"), Set(CloudReply.Kind.allCases.map(\.rawValue) + CloudReply.Status.allCases.map(\.rawValue)))
        XCTAssertEqual(try values("Tool"), Set(CloudTool.allCases.map(\.rawValue)))
        XCTAssertEqual(try values("Mode"), Set(CloudErrandMode.allCases.map(\.rawValue)))
        XCTAssertEqual(try values("Role"), Set([CloudRestart.manager, .worker()].map(\.role)))
    }

    /// The service's error codes, each with the status it comes with and the error the apps make of it; .refused for the
    /// ones the apps tell apart only by status and message.
    static let cloudErrorCodes: [String: (status: Int, error: CloudError)] = [
        "github": (401, .signInAgain),
        "repo": (403, .noRepoAccess("m")),
        "github_unreachable": (503, .githubUnreachable),
        "machine": (403, .machineRefused("m")),
        "owner_only": (403, .ownerOnly("m")),
        "not_owner": (409, .notOwner("m")),
        "too_large": (413, .refused(status: 413, code: "too_large", message: "m")),
        "bad_request": (400, .refused(status: 400, code: "bad_request", message: "m")),
        "not_found": (404, .notFound("m")),
        "answered": (409, .alreadyAnswered("m")),
        "too_many_devices": (429, .tooManyDevices("m")),
        "internal": (500, .refused(status: 500, code: "internal", message: "m")),
    ]

    /// Every error code of internal/cloud/wire/wire.go is in the table above, and the apps make of it the error it names.
    func testEveryCloudErrorCodeIsTheApps() throws {
        let text = try String(contentsOf: DaemonFixture.repoRoot().appendingPathComponent("internal/cloud/wire/wire.go"), encoding: .utf8)
        let regex = try NSRegularExpression(pattern: #"\bCode\w+\s*=\s*"([^"]+)""#)
        let codes = Set(regex.matches(in: text, range: NSRange(text.startIndex..., in: text)).map { String(text[Range($0.range(at: 1), in: text)!]) })
        XCTAssertEqual(codes, Set(Self.cloudErrorCodes.keys))
        for (code, (status, error)) in Self.cloudErrorCodes {
            XCTAssertEqual(CloudError.from(status: status, body: Data(#"{"error":"m","code":"\#(code)"}"#.utf8)), error, code)
        }
    }

    /// CloudError.ownerOnly says only the owner can skip a piece, so skipping must be the one action the service keeps to
    /// the owner.
    func testOnlySkippingAPieceIsTheOwners() throws {
        let text = try String(contentsOf: DaemonFixture.repoRoot().appendingPathComponent("internal/cloud/wire/kinds.go"), encoding: .utf8)
        let line = try XCTUnwrap(text.split(separator: "\n").first { $0.hasPrefix("var ownerOnlyActions = ") }, "ownerOnlyActions moved")
        XCTAssertEqual(line, "var ownerOnlyActions = map[string]bool{ActionWorkPieceSkip: true}")
    }

    /// The dials are work.DialIDs in its order, and the phone tunes those IsQualityDial leaves to the owner.
    func testTheDialsAndTheTunableOnesAreTheMacs() throws {
        let text = try String(contentsOf: DaemonFixture.repoRoot().appendingPathComponent("internal/work/dials.go"), encoding: .utf8)
        func matches(_ pattern: String, in text: String) throws -> [[String]] {
            let regex = try NSRegularExpression(pattern: pattern)
            return regex.matches(in: text, range: NSRange(text.startIndex..., in: text)).map { m in
                (1..<m.numberOfRanges).map { String(text[Range(m.range(at: $0), in: text)!]) }
            }
        }
        let names = Dictionary(try matches(#"\b(Dial\w+)\s*=\s*"([^"]+)""#, in: text).map { ($0[0], $0[1]) }, uniquingKeysWith: { a, _ in a })
        let list = try XCTUnwrap(try matches(#"var DialIDs = \[\]string\{([^}]*)\}"#, in: text).first?.first, "DialIDs moved")
        let ids = try list.split(separator: ",").map { try XCTUnwrap(names[$0.trimmingCharacters(in: .whitespaces)], String($0)) }
        XCTAssertEqual(WorkDials.ids, ids)
        let quality = try XCTUnwrap(try matches(#"func IsQualityDial\(id string\) bool \{ return ([^}]*)\}"#, in: text).first?.first,
                                    "IsQualityDial moved")
        let fixed = try Set(try matches(#"id == (Dial\w+)"#, in: quality).map { try XCTUnwrap(names[$0[0]], $0[0]) })
        XCTAssertEqual(fixed, ["code_review", "test_level"])
        XCTAssertEqual(WorkDials.tunableIDs, ids.filter { !fixed.contains($0) })
    }

    /// A work.compare's result joins its errands' ids as the daemon does.
    func testTheCompareResultIsJoinedAsTheMacJoinsIt() throws {
        let text = try String(contentsOf: DaemonFixture.repoRoot().appendingPathComponent("internal/daemon/cloud.go"), encoding: .utf8)
        let regex = try NSRegularExpression(pattern: #"const compareIDSeparator = "([^"]*)""#)
        let m = try XCTUnwrap(regex.firstMatch(in: text, range: NSRange(text.startIndex..., in: text)), "compareIDSeparator moved")
        XCTAssertEqual(String(text[Range(m.range(at: 1), in: text)!]), String(CloudComparedSessions.separator))
        XCTAssertTrue(text.contains("strings.Join(ids, compareIDSeparator)"), "the daemon joins the ids another way")
    }

    private func specMatches(_ template: String, _ concrete: String) -> Bool {
        let t = template.split(separator: "/").map(String.init), c = concrete.split(separator: "/").map(String.init)
        guard t.count == c.count else { return false }
        return zip(t, c).allSatisfy { $0.hasPrefix("{") || $1.hasPrefix("{") || $0 == $1 }
    }

    // MARK: JSON keys the app reads

    /// Keys the app reads from responses; "a[].b" descends through an array. Only routes whose
    /// 200 response has a schema are checked; the rest are untyped maps in the spec.
    static let responseKeys: [(String, String, [String])] = [
        ("GET", "/v1/health", ["version", "quit_pending"]),
        ("GET", "/v1/rubrics", ["uses[].id", "uses[].title", "uses[].files[].file", "uses[].files[].name", "uses[].files[].kind",
                                "uses[].files[].content", "uses[].files[].default", "uses[].files[].disabled", "migration_error"]),
        ("POST", "/v1/rubrics/{use}", ["file", "name", "kind", "content"]),
        ("PUT", "/v1/rubrics/{use}/{file}", ["file", "name", "kind", "content"]),
        ("GET", "/v1/skills/{id}/docs", ["docs[].name", "docs[].markdown"]),
        ("GET", "/v1/sessions", ["sessions[].id", "sessions[].name", "sessions[].repo", "sessions[].repo_path",
                                 "sessions[].branch", "sessions[].base_branch", "sessions[].tool", "sessions[].model",
                                 "sessions[].status", "sessions[].activity", "sessions[].worktree", "sessions[].prompt",
                                 "sessions[].pr_number", "sessions[].pr_url", "sessions[].pr_state",
                                 "sessions[].git.summary", "sessions[].git.tone", "sessions[].exited",
                                 "sessions[].exit_code", "sessions[].actions", "sessions[].started_at", "sessions[].mode",
                                 "sessions[].private"]),
        ("GET", "/v1/sessions/{id}/chat", ["seq", "epoch", "status", "cost_usd", "model", "exited", "code",
                                           "messages[].id", "messages[].role", "messages[].parts", "messages[].streaming",
                                           "messages[].delivered", "messages[].at", "usage", "context", "context_window", "permission_mode",
                                           "permissions[].id", "permissions[].tool", "permissions[].summary", "permissions[].questions"]),
        ("POST", "/v1/sessions", ["id", "name", "tool"]),
        ("POST", "/v1/sessions/preflight", ["conflicts", "budget_warning"]),
        ("GET", "/v1/settings", ["keymap", "schemes", "active_scheme", "notify", "memory_enabled", "monthly_budget",
                                 "monthly_token_budget", "claude_path", "grok_path", "claude_args", "grok_args",
                                 "claude_fallback", "grok_fallback", "worktree_copy", "issue_repo", "tools",
                                 "active_repo", "repos_dir", "model", "timesheet_idle_min", "audience", "key_style", "usage_mode"]),
        ("POST", "/v1/settings", ["keymap", "monthly_budget", "audience", "key_style"]),
        ("GET", "/v1/setup", ["audience", "repos_dir", "memory_wired", "tools[].name", "tools[].found", "tools[].authenticated"]),
        ("GET", "/v1/budget", ["tools[].tool", "tools[].spend", "tools[].level", "tools[].spend_budget",
                               "tools[].token_budget", "tools[].total_tokens", "total.spend", "total.total_tokens",
                               "total.level"]),
        ("GET", "/v1/models", ["models[].id", "models[].name", "models[].tool", "models[].default"]),
        ("GET", "/v1/repos/{x}/branches", ["branches", "default"]),
        ("GET", "/v1/repos/{x}/prs", ["prs"]),
        ("GET", "/v1/repos", ["repos[].name", "repos[].path", "repos[].deploy_workflow", "active"]),
        ("POST", "/v1/repos", ["name", "path"]),
        ("GET", "/v1/analytics", ["from", "to", "hours_csv", "overview.typed_sec", "overview.viewed_sec",
                                  "overview.agent_sec", "overview.meeting_sec",
                                  "time[].day", "time[].typed_sec", "time[].viewed_sec", "time[].agent_sec", "time[].meeting_sec",
                                  "repos[].repo", "repos[].typed_sec", "repos[].agent_sec", "repos[].meeting_sec",
                                  "agents[].tool", "agents[].agent_sec", "agents[].total_tokens", "agents[].spend",
                                  "sessions[].session_id", "sessions[].repo", "sessions[].tool", "sessions[].agent_sec",
                                  "spend.tools[].tool", "spend.tools[].spend", "spend.tools[].spend_budget",
                                  "spend.tools[].token_budget", "spend.note",
                                  // Newer fields the Analytics sheet renders when present.
                                  "overview.history_sec", "history", "idle_min",
                                  "branches[].repo", "branches[].branch", "branches[].typed_sec", "branches[].viewed_sec", "branches[].agent_sec",
                                  "pull_requests[].repo", "pull_requests[].number", "pull_requests[].branch", "pull_requests[].agent_sec",
                                  "hours[].hour", "hours[].typed_sec", "hours[].viewed_sec", "hours[].agent_sec",
                                  "weekdays[].weekday", "weekdays[].name", "weekdays[].agent_sec"]),
        ("GET", "/v1/analytics/schema", ["datasets[].key", "datasets[].label", "datasets[].about", "datasets[].dims[].key", "datasets[].dims[].label",
                                         "datasets[].measures[].key", "datasets[].measures[].label", "datasets[].measures[].unit"]),
        ("GET", "/v1/analytics/explore", ["dataset", "by", "measures[].key", "measures[].label", "measures[].unit",
                                          "groups[].keys", "groups[].values", "totals", "group_count", "notes", "facets"]),
        ("POST", "/v1/schemes/check", ["ratio", "pass"]),
        ("POST", "/v1/issues", ["url"]),
        ("POST", "/v1/memory/search", ["hits[].name", "hits[].label", "hits[].score", "hits[].summary"]),
        // Structured work. The ids are concrete so /v1/work/policy is not mistaken for /v1/work/{id}.
        ("GET", "/v1/work", ["work[].id", "work[].title", "work[].repo", "work[].base", "work[].objective", "work[].shape",
                             "work[].autonomy", "work[].phase", "work[].paused", "work[].manager_session", "work[].worker_session",
                             "work[].plan_version", "work[].approved_version", "work[].created_at", "work[].updated_at",
                             "work[].closed", "work[].needs_you", "work[].manager_status"]),
        ("POST", "/v1/work", workDetailKeys),
        ("GET", "/v1/work/w1", workDetailKeys),
        ("GET", "/v1/work/policy", ["default", "classes", "dispositions", "presets[].level", "presets[].name",
                                    "presets[].policy.discovery", "presets[].policy.questions", "presets[].policy.plan_detail",
                                    "presets[].policy.supervision", "presets[].policy.gates",
                                    "presets[].groups.decides_alone", "presets[].groups.decides_and_tells", "presets[].groups.asks_first"]),
        ("GET", "/v1/work/w1/entries", ["entries[].id", "entries[].at", "entries[].kind", "entries[].from_role", "entries[].to_role",
                                        "entries[].title", "entries[].class", "entries[].body", "entries[].reply_to",
                                        "entries[].delivered_at", "entries[].resolved_at", "entries[].data", "last"]),
        ("GET", "/v1/work/w1/plans", ["plans[].version", "plans[].body", "plans[].change_note", "plans[].change_class",
                                      "plans[].state", "plans[].created_at"]),
        ("POST", "/v1/work/w1/autonomy", workDetailKeys),
        ("POST", "/v1/work/w1/answer", workDetailKeys),
        ("POST", "/v1/work/w1/message", workDetailKeys),
        ("POST", "/v1/work/w1/approve", workDetailKeys),
        ("POST", "/v1/work/w1/reject", workDetailKeys),
        ("POST", "/v1/work/w1/pause", workDetailKeys),
        ("POST", "/v1/work/w1/cancel", workDetailKeys),
        ("POST", "/v1/work/w1/restart", workDetailKeys),
        ("POST", "/v1/work/w1/cap", workDetailKeys),
        ("POST", "/v1/work/w1/handoff-session", ["id", "name", "role", "work_id", "policy"]),
        ("POST", "/v1/work/w1/pieces/p1/route", workDetailKeys),
        ("POST", "/v1/work/w1/pieces/p1/retry", workDetailKeys),
        ("POST", "/v1/work/w1/pieces/p1/skip", workDetailKeys),
        ("POST", "/v1/work/w1/pr/retry", workDetailKeys),
        ("GET", "/v1/work/routing", routingKeys),
        ("POST", "/v1/work/routing", routingKeys),
        ("GET", "/v1/work/w1/pr", pullRequestKeys),
        ("POST", "/v1/work/w1/pr/ready", pullRequestKeys),
        ("POST", "/v1/work/w1/pr/merge", pullRequestKeys),
        ("POST", "/v1/work/w1/pr/merge/cancel", pullRequestKeys),
        ("GET", "/v1/work/w1/bugs", bugListKeys),
        ("POST", "/v1/work/w1/bugs", bugKeys),
        ("GET", "/v1/bugs", bugListKeys),
        ("POST", "/v1/bugs", bugKeys),
        ("GET", "/v1/links", linkListKeys),
        ("POST", "/v1/links", linkKeys),
        ("POST", "/v1/links/l1/confirm", linkKeys),
        ("PATCH", "/v1/bugs/b1", bugKeys),
        ("POST", "/v1/bugs/b1/start", bugKeys),
        ("POST", "/v1/bugs/b1/reopen", bugKeys),
        ("POST", "/v1/bugs/b1/deployed", bugKeys),
        ("GET", "/v1/analytics/quality", qualityKeys),
        ("GET", "/v1/work/w1/pieces/p1/reviews", ["piece", "reviews[].entry", "reviews[].round", "reviews[].verdict", "reviews[].items[].id",
                                                  "reviews[].items[].result", "reviews[].findings[].severity", "reviews[].findings[].file",
                                                  "reviews[].findings[].line", "reviews[].findings[].what", "reviews[].findings[].fix", "reviews[].summary"]),
        ("GET", "/v1/work/w1/questions", questionKeys),
        ("GET", "/v1/work/questions", questionKeys),
        ("GET", "/v1/cloud", cloudStatusKeys),
        ("POST", "/v1/cloud/repos", cloudStatusKeys),
        ("POST", "/v1/cloud/signout", cloudStatusKeys),
        ("POST", "/v1/cloud/signin", ["user_code", "verification_uri", "expires_at", "interval"]),
        ("POST", "/v1/cloud/signin/poll", ["status", "login", "interval"]),
        ("GET", "/v1/cloud/presence", ["viewers[].repo", "viewers[].login", "viewers[].machine_id", "viewers[].device", "viewers[].kind",
                                       "viewers[].id", "viewers[].active", "viewers[].since"]),
        ("GET", "/v1/cloud/telemetry", ["signed_in", "last_sent_at"] + ["machine_id", "app_version", "os_version", "arch",
                                         "audience", "agents", "projects", "synced_projects", "open_commissions", "open_sessions",
                                         "month", "cost_micros", "cost_by_tool"].map { "report." + $0 }),
        ("GET", "/v1/cloud/approvals", cloudSharedKeys),
        ("POST", "/v1/cloud/approvals", cloudSharedKeys),
        ("GET", "/v1/cloud/records", ["records[].repo", "records[].mine", "records[].kind", "records[].id", "records[].machine_id",
                                      "records[].login", "records[].version", "records[].deleted", "records[].seq",
                                      "records[].updated_at", "records[].body"]),
        ("POST", "/v1/cloud/commands", cloudCommandKeys),
        ("GET", "/v1/cloud/commands/octo/app/c1", cloudCommandKeys),
        ("POST", "/v1/work/routing/simulate", ["grade.final", "grade.risk", "grade.categories[].id", "grade.categories[].score", "tier", "tier_steps", "status", "model", "effort", "reason", "est_low_usd", "est_high_usd",
                                               "script", "scripts_ran", "script_problems[].script", "script_problems[].reason",
                                               "reviewer.model", "reviewer.effort", "reviewer.reason"]),
    ]

    /// What Settings > Cloud sync reads from the state of sync.
    static let cloudStatusKeys = ["url", "signed_in", "login", "machine_name", "error",
                                  "sign_in.user_code", "sign_in.verification_uri", "sign_in.expires_at", "sign_in.interval",
                                  "repos[].name", "repos[].slug", "repos[].syncable", "repos[].reason", "repos[].on",
                                  "repos[].connected", "repos[].error"]

    /// What a teammate page reads from a command it sent (CloudCommand).
    static let cloudCommandKeys = ["id", "kind", "target_id", "action", "args", "login", "status", "message", "work_id",
                                   "created_at", "updated_at"]

    /// What the pane reads from each shared item.
    static let cloudSharedKeys = ["repo", "slug", "kind", "use", "file", "id", "name", "content", "sha256", "needs_approval",
                                  "approved", "state", "reason", "login"].map { "items[]." + $0 }

    /// What the pull request page reads from GET /v1/work/{id}/pr and from the actions that answer with it.
    static let pullRequestKeys = ["number", "url", "title", "body", "state", "draft", "ci", "review", "phase", "labels",
                                  "checks[].name", "checks[].state", "checks[].url",
                                  "comments[].author", "comments[].kind", "comments[].body", "comments[].path", "comments[].url",
                                  "merge.reason", "merge.state", "mend_runs[].session", "mend_runs[].auto", "mend_runs[].fix",
                                  "mend_runs[].note", "mend_runs[].started_at", "mend_runs[].finished_at", "error"]

    /// What the Bugs page reads from a bug.
    static let bugKeys = ["id", "work_id", "title", "description", "status", "severity", "severity_source", "suggested_severity",
                          "category", "category_source", "suggested_category", "impact", "impact_source", "suggested_impact",
                          "area", "area_source", "suggested_area",
                          "issue_number", "issue_url", "reopen_count", "duplicate_of", "triage_state", "triage_kind", "triage_reason",
                          "fix_kind", "fix_session_id", "fix_work_id", "fix_pr_number", "fix_pr_url", "deploy_failures", "deploy_run_url",
                          "found_at", "feature_pr_number", "session_id", "link_state", "link_reason"]

    /// What the Related work section reads from a link.
    static let linkKeys = ["id", "kind", "state", "reason", "from.kind", "from.id", "from.title", "from.repo", "from.status", "from.closed",
                           "from.pr_number", "from.pr_url", "to.kind", "to.id", "to.title", "to.repo", "to.status", "to.closed",
                           "to.pr_number", "to.pr_url"]

    static let linkListKeys = linkKeys.map { "links[]." + $0 }

    static let bugListKeys = bugKeys.map { "bugs[]." + $0 }

    /// What the Quality tab reads from GET /v1/analytics/quality.
    static let qualityKeys = ["period", "from", "to", "notes",
                              "counts.found", "counts.fixed", "counts.fixing", "counts.open", "counts.wont_fix", "counts.duplicate",
                              "counts.reopens", "counts.reopened_bugs", "counts.merged_commissions", "counts.commissions_with_bugs",
                              "counts.awaiting_deploy", "counts.fix_rate_pct", "counts.reopen_rate_pct", "counts.escape_rate_pct",
                              "counts.bugs_per_merged_commission", "counts.bugs_per_thousand_lines",
                              "times.merge_to_found.count", "times.merge_to_found.median_sec", "times.merge_to_found.p90_sec",
                              "times.found_to_fix_started.median_sec", "times.found_to_fixed.median_sec", "times.found_to_fixed.p90_sec",
                              "times.in_status[].status", "times.in_status[].label", "times.in_status[].count",
                              "times.in_status[].median_sec", "times.in_status[].p90_sec", "times.merge_to_deployed.count",
                              "times.merge_to_deployed.median_sec", "times.merge_to_deployed.p90_sec",
                              "cost.total_usd", "cost.median_usd", "cost.bugs_with_fix", "cost.feature_cost_usd", "cost.fix_share_pct",
                              "triage.triaged", "triage.failed", "triage.kind_compared", "triage.kind_agreement_pct",
                              "triage.severity_compared", "triage.severity_agreement_pct",
                              "triage.category_compared", "triage.category_agreement_pct", "triage.impact_compared", "triage.impact_agreement_pct",
                              "breakdowns[].key", "breakdowns[].label", "breakdowns[].groups[].value", "breakdowns[].groups[].bugs",
                              "breakdowns[].groups[].fixed", "breakdowns[].groups[].fix_cost_usd",
                              "by_category[].category", "by_category[].label", "by_category[].found", "by_category[].fixed",
                              "by_category[].open", "by_category[].found_to_fixed.median_sec", "by_category[].severities[].value",
                              "by_category[].severities[].bugs",
                              "weekly[].week_start", "weekly[].found", "weekly[].fixed",
                              "top_commissions[].work_id", "top_commissions[].title", "top_commissions[].project", "top_commissions[].bugs",
                              "top_commissions[].open", "top_commissions[].fix_cost_usd",
                              "pr_flow.done_to_draft_ready.median_sec", "pr_flow.draft_ready_to_ready.median_sec",
                              "pr_flow.ready_to_merged.median_sec", "pr_flow.merge_wait.median_sec", "pr_flow.commissions_with_ci",
                              "pr_flow.ci_failures", "pr_flow.ci_failures_per_commission", "pr_flow.auto_mend.runs",
                              "pr_flow.auto_mend.judged", "pr_flow.auto_mend.succeeded", "pr_flow.auto_mend.success_pct",
                              "pr_flow.manual_mend.runs", "pr_flow.merged", "pr_flow.not_merged", "pr_flow.not_merged_pct"]

    /// What the Questions section and the Analytics Questions tab read.
    static let questionKeys = ["questions[].id", "questions[].work_id", "questions[].work_title", "questions[].piece", "questions[].asker_role",
                               "questions[].asker_model", "questions[].question", "questions[].context", "questions[].asked_at",
                               "questions[].answer", "questions[].wait_seconds", "questions[].disposition", "questions[].went_to_owner",
                               "questions[].owner_answer", "questions[].status", "summary.asked", "summary.answered_alone",
                               "summary.answered_and_told", "summary.sent_to_owner", "summary.waiting", "summary.median_wait_seconds"]

    /// What the routing editor reads from GET and POST /v1/work/routing.
    static let routingKeys = ["rubric[].id", "rubric[].facts[].id", "rubric[].facts[].question", "rubric[].facts[].level", "sensitive_paths",
                              // `defaults` is the factory's own Config, which the generated spec names Config like the
                              // daemon settings, so its fields are not described there; the app reads its sensitive paths.
                              "defaults", "customized.sensitive_paths", "kinds"]

    /// What the pieces board and the Deliverable card read from a WorkDetail, beyond the work itself.
    static let pieceKeys = ["plan_grade", "piece_counts", "deliverables[].url", "deliverables[].number", "deliverables[].title",
                            "deliverables[].state", "graph.plan_grade", "graph.stale", "graph.est_low_micros", "graph.est_high_micros",
                            "graph.pieces[].id", "graph.pieces[].title", "graph.pieces[].kind", "graph.pieces[].status",
                            "graph.pieces[].grade", "graph.pieces[].tier", "graph.pieces[].model", "graph.pieces[].effort",
                            "graph.pieces[].overridden", "graph.pieces[].depends_on", "graph.pieces[].skills", "graph.pieces[].est_low_micros",
                            "graph.pieces[].est_high_micros", "graph.pieces[].cost_micros", "graph.pieces[].blocked_reason",
                            "graph.pieces[].fail_reason", "graph.pieces[].escalations", "graph.pieces[].rejections",
                            "graph.pieces[].review_round", "graph.pieces[].review.round", "graph.pieces[].review.verdict",
                            "graph.pieces[].review.findings[].severity", "graph.pieces[].review.findings[].what",
                            "graph.pieces[].grade_detail.final", "graph.pieces[].grade_detail.floor", "graph.pieces[].grade_detail.risk",
                            "graph.pieces[].grade_detail.categories[].id", "graph.pieces[].grade_detail.categories[].score",
                            "graph.pieces[].grade_detail.categories[].yes", "graph.pieces[].grade_detail.categories[].code",
                            "graph.pieces[].grade_detail.facts[].id", "graph.pieces[].grade_detail.facts[].category",
                            "graph.pieces[].grade_detail.facts[].set_by", "graph.pieces[].grade_detail.facts[].evidence",
                            "graph.pieces[].grade_detail.facts[].reason", "graph.pieces[].assignment.reason",
                            "graph.pieces[].assignment.considered[].model", "graph.pieces[].assignment.considered[].effort",
                            "graph.pieces[].assignment.considered[].eligible", "graph.pieces[].assignment.considered[].rejected",
                            "graph.pieces[].assignment.considered[].est_low_micros",
                            "graph.pieces[].assignment.considered[].est_high_micros"]

    /// What the app reads from a WorkDetail.
    static let workDetailKeys = ["work.id", "work.title", "work.repo", "work.base", "work.objective", "work.shape", "work.autonomy",
                                 "work.phase", "work.paused", "work.manager_session", "work.worker_session", "work.plan_version",
                                 "work.approved_version", "work.created_at", "work.updated_at", "work.closed",
                                 "policy.level", "policy.name", "plan.version", "plan.body", "plan.change_note", "plan.change_class",
                                 "plan.state", "plan.created_at", "proposed_plan.version", "open_items", "needs_you", "open_consults", "sessions",
                                 "groups.decides_alone", "groups.decides_and_tells", "groups.asks_first",
                                 "cost.cost", "cost.cost_micros", "cost.lower_bound", "cost.cap_micros", "cost.cap", "cost.percent",
                                 "health.rounds", "health.restarts", "health.send_failures", "health.panics", "health.last_reconcile_at"]
        + pieceKeys

    /// Keys the app sends in requests, for routes whose body has a schema.
    static let requestKeys: [(String, String, [String])] = [
        ("POST", "/v1/sessions", ["repo", "model", "tool", "name", "prompt", "new_branch", "no_repo", "confirm_budget", "effort", "role", "attachments"]),
        ("POST", "/v1/sessions/preflight", ["repo", "model", "tool", "name", "prompt", "new_branch", "no_repo", "confirm_budget", "effort"]),
        ("POST", "/v1/repos", ["path", "url"]),
        ("POST", "/v1/quit", ["when"]),
        ("POST", "/v1/settings", ["key", "value"]),
        ("POST", "/v1/setup/finish", ["tools", "repos_dir", "memory", "model", "usage_mode", "audience", "chrome", "clear_repos_dir"]),
        ("POST", "/v1/issues", ["kind", "title", "body", "images"]),
        ("POST", "/v1/rubrics/{use}", ["file", "content"]),
        ("PUT", "/v1/rubrics/{use}/{file}", ["file", "content"]),
        ("PUT", "/v1/rubrics/{use}/{file}/enabled", ["enabled"]),
        ("PUT", "/v1/skills/{id}/docs/{name}", ["markdown", "description"]),
        ("POST", "/v1/memory/search", ["query"]),
        ("POST", "/v1/tools/{tool}/set", ["field", "value"]),
        ("POST", "/v1/work", ["repo", "objective", "title", "base", "branch", "autonomy", "manager_model", "manager_effort",
                              "attachments", "confirm_budget", "cost_cap_usd", "review_rounds", "consult_limit", "dials"]),
        ("POST", "/v1/work/{id}/autonomy", ["level", "dials"]),
        ("POST", "/v1/work/{id}/answer", ["entry", "answers", "text", "you_decide"]),
        ("POST", "/v1/work/{id}/message", ["text"]),
        ("POST", "/v1/work/{id}/approve", ["version", "raise_to"]),
        ("POST", "/v1/work/{id}/cap", ["usd"]),
        ("POST", "/v1/work/{id}/reject", ["version", "reason"]),
        ("POST", "/v1/work/{id}/errand-requests/{entry}", ["approve", "reason"]),
        ("POST", "/v1/work/{id}/restart", ["role"]),
        ("POST", "/v1/work/{id}/pieces/{piece}/route", ["model", "effort"]),
        ("POST", "/v1/work/{id}/pieces/{piece}/skip", ["confirm"]),
        ("POST", "/v1/work/{id}/mend", ["model", "fix", "note", "confirm_budget"]),
        ("POST", "/v1/mend", ["repo", "pr", "model", "fix", "note", "confirm_budget"]),
        ("POST", "/v1/work/{id}/bugs", ["description", "issue_number"]),
        ("POST", "/v1/bugs", ["description", "repo"]),
        ("POST", "/v1/links", ["from", "to", "kind"]),
        ("PATCH", "/v1/bugs/{id}", ["title", "severity", "status", "duplicate_of", "category", "impact", "area"]),
        ("PATCH", "/v1/repos/{name}/deploy", ["workflow"]),
        ("POST", "/v1/bugs/{id}/start", ["as", "model", "confirm_budget"]),
        ("POST", "/v1/work/routing", ["sensitive_paths", "reset"]),
        ("POST", "/v1/work/routing/simulate", ["kind", "facts", "scope", "budget_usd"]),
        ("POST", "/v1/cloud/repos", ["repo", "on"]),
        ("POST", "/v1/viewing", ["ids", "work_ids", "cloud"]),
        ("POST", "/v1/cloud/commands", ["repo", "kind", "id", "action", "args", "idem_key"]),
        ("POST", "/v1/cloud/approvals", ["sha256", "approved"]),
        ("POST", "/v1/cloud/share", ["repo", "kind", "use", "file", "id", "remove"]),
        ("POST", "/v1/sessions/{id}/private", ["private"]),
        ("PUT", "/v1/skills/{id}/secrets/{name}", ["value"]),
    ]

    func testResponseKeysTheAppReadsExist() {
        var checked = 0
        for (method, path, keys) in Self.responseKeys {
            guard let tpl = specPath(for: path, method: method), let op = operation(method, tpl) else { XCTFail("\(method) \(path) missing"); continue }
            guard let schema = op.obj("responses").obj("200").obj("content").obj("application/json")["schema"] as? JSON else {
                continue // untyped in the spec
            }
            for key in keys {
                checked += 1
                XCTAssertTrue(has(schema, key.replacingOccurrences(of: "[]", with: ".[]").split(separator: ".").map(String.init)),
                              "\(method) \(path): the app reads \"\(key)\" but the response schema has no such field")
            }
        }
        XCTAssertGreaterThan(checked, 40, "the table should exercise real schemas")
    }

    func testRequestKeysTheAppSendsExist() {
        var checked = 0
        for (method, path, keys) in Self.requestKeys {
            guard let tpl = specPath(for: path, method: method), let op = operation(method, tpl) else { XCTFail("\(method) \(path) missing"); continue }
            guard let schema = op.obj("requestBody").obj("content").obj("application/json")["schema"] as? JSON else { continue }
            for key in keys {
                checked += 1
                XCTAssertTrue(has(schema, [key]), "\(method) \(path): the app sends \"\(key)\" but the request schema has no such field")
            }
        }
        XCTAssertGreaterThan(checked, 10)
    }

    /// Does the schema describe this path of keys? "[]" steps into array items.
    private func has(_ schema: JSON, _ path: [String]) -> Bool {
        let s = resolve(schema)
        guard let first = path.first else { return true }
        let rest = Array(path.dropFirst())
        if first == "[]" {
            guard let items = s["items"] as? JSON else { return false }
            return has(items, rest)
        }
        // oneOf/anyOf: any branch will do.
        for key in ["anyOf", "oneOf", "allOf"] {
            if let options = s[key] as? [JSON], options.contains(where: { has($0, path) }) { return true }
        }
        guard let child = s.obj("properties")[first] as? JSON else {
            // A free-form object accepts any key.
            return s["additionalProperties"] as? JSON != nil && rest.isEmpty && s.obj("properties").isEmpty
        }
        return has(child, rest)
    }

    private func resolve(_ schema: JSON) -> JSON {
        var s = schema
        var hops = 0
        while let ref = s["$ref"] as? String, hops < 10 {
            let name = String(ref.split(separator: "/").last ?? "")
            s = schemas.obj(name)
            hops += 1
        }
        return s
    }

    func testSpecHasNoStaleToolsContract() {
        // The Tools pane relies on the install route; fail loudly if the spec was regenerated without it.
        XCTAssertNotNil(operation("POST", "/v1/tools/{tool}/install"), "regenerate api/openapi.json")
    }
}
