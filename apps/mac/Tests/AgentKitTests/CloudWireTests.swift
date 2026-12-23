import Foundation
import XCTest
@testable import AgentKit

/// Decodes samples of every record body and of a command, using the exact keys of the plan's
/// wire contract; the Go side marshals the same samples.
final class CloudWireTests: XCTestCase {
    private func decode<T: Decodable>(_ type: T.Type, _ text: String) throws -> T {
        try JSONDecoder().decode(type, from: Data(text.utf8))
    }

    private func record(_ kind: String, _ id: String, body: String) throws -> CloudRecord {
        try decode(CloudRecord.self, """
            {"kind":"\(kind)","id":"\(id)","machine_id":"mac-1","login":"octo","version":1766311200000000000,
             "deleted":false,"seq":42,"updated_at":"2026-12-21T10:00:00.123456789Z","body":\(body)}
            """)
    }

    private func time(_ text: String) -> Date { SessionOrder.date(text)! }

    // MARK: Records

    func testARecordCarriesItsWriterVersionAndSeq() throws {
        let rec = try record("todo", "t1", body: #"{"id":"t1"}"#)
        XCTAssertEqual(rec.kind, "todo")
        XCTAssertEqual(rec.id, "t1")
        XCTAssertEqual(rec.machineID, "mac-1")
        XCTAssertEqual(rec.login, "octo")
        XCTAssertEqual(rec.version, 1_766_311_200_000_000_000)
        XCTAssertFalse(rec.deleted)
        XCTAssertEqual(rec.seq, 42)
        XCTAssertEqual(rec.updatedAt, time("2026-12-21T10:00:00.123456789Z"))
    }

    func testADeletedRecordHasNoBody() throws {
        let rec = try decode(CloudRecord.self, #"{"kind":"session","id":"s1","version":2,"deleted":true,"seq":3,"body":null}"#)
        XCTAssertTrue(rec.deleted)
        XCTAssertNil(rec.body)
        XCTAssertNil(try decode(CloudRecord.self, #"{"kind":"session","id":"s1","version":2,"deleted":true,"seq":3}"#).body)
    }

    func testTheEnvelopeIsStrict() {
        for text in [#"{"kind":"todo","id":"t1","version":1,"body":{"id":"t1"}}"#,
                     #"{"kind":"todo","id":"t1","seq":1,"body":{"id":"t1"}}"#,
                     #"{"kind":"todo","id":"t1","version":"1","seq":1}"#,
                     #"{"kind":"todo","id":"t1","version":1,"seq":1,"deleted":"no"}"#,
                     #"{"id":"t1","version":1,"seq":1}"#] {
            XCTAssertThrowsError(try decode(CloudRecord.self, text), text)
        }
    }

    func testABodyThatDoesNotFitItsKindIsKeptAsUndecodable() throws {
        let page = try decode(CloudRecordPage.self, """
            {"records":[{"kind":"work","id":"w1","version":1,"seq":5,"body":{"id":"w1","title":7}},
                        {"kind":"todo","id":"t1","version":1,"seq":6,"body":{"id":"t1","title":"Hi"}}],"next":6}
            """)
        XCTAssertEqual(page.records.map(\.seq), [5, 6], "one bad body does not fail the page")
        XCTAssertEqual(page.records[0].body, .undecodable(reason: "records.0.body.title: Expected to decode String but found number instead."))
        guard case .todo(let todo) = page.records[1].body else { return XCTFail("got \(String(describing: page.records[1].body))") }
        XCTAssertEqual(todo.title, "Hi")

        let missing = try record("chat", "s1/0", body: #"{"session_id":"s1"}"#)
        XCTAssertEqual(missing.body, .undecodable(reason: "body: index is missing."))
    }

    func testARecordOfAnUnknownKindStillDecodes() throws {
        XCTAssertEqual(try record("meeting", "m1", body: #"{"anything":[1,2]}"#).body, .other)
    }

    func testWork() throws {
        let rec = try record("work", "w1", body: """
            {"id":"w1","title":"Ship cloud","objective":"Sync by repo","repo_slug":"acme/app","kind":"commission",
             "phase":"building","status":"running","spend_usd":3.25,"autonomy":2,
             "plan":{"version":4,"body":"# Plan"},
             "questions":[{"entry":17,"text":"Which region?","context":"AWS","options":["us-east-2","eu-west-1"],"class":"business"}],
             "entries":[{"id":16,"at":"2026-12-21T09:59:00-05:00","kind":"message","from_role":"manager","to_role":"owner",
                         "title":"Hi","class":"note","body":"Started"},{"id":18,"kind":"checkpoint"}],
             "updated_at":"2026-12-21T10:00:00Z"}
            """)
        guard case .work(let work) = rec.body else { return XCTFail("got \(String(describing: rec.body))") }
        XCTAssertEqual(work.id, "w1")
        XCTAssertEqual(work.title, "Ship cloud")
        XCTAssertEqual(work.objective, "Sync by repo")
        XCTAssertEqual(work.repoSlug, "acme/app")
        XCTAssertEqual(work.kind, "commission")
        XCTAssertEqual(work.phase, "building")
        XCTAssertEqual(work.status, "running")
        XCTAssertEqual(work.spendUSD, 3.25)
        XCTAssertEqual(work.autonomy, 2)
        XCTAssertEqual(work.plan?.version, 4)
        XCTAssertEqual(work.plan?.body, "# Plan")
        XCTAssertEqual(work.questions.count, 1)
        XCTAssertEqual(work.questions[0].entry, 17)
        XCTAssertEqual(work.questions[0].text, "Which region?")
        XCTAssertEqual(work.questions[0].context, "AWS")
        XCTAssertEqual(work.questions[0].options, ["us-east-2", "eu-west-1"])
        XCTAssertEqual(work.questions[0].questionClass, "business")
        XCTAssertEqual(work.entries.map(\.id), [16, 18])
        let entry = work.entries[0]
        XCTAssertEqual(entry.at, time("2026-12-21T14:59:00Z"), "the offset is honoured")
        XCTAssertEqual(entry.kind, "message")
        XCTAssertEqual(entry.fromRole, "manager")
        XCTAssertEqual(entry.toRole, "owner")
        XCTAssertEqual(entry.title, "Hi")
        XCTAssertEqual(entry.entryClass, "note")
        XCTAssertEqual(entry.body, "Started")
        XCTAssertNil(work.entries[1].at, "Go leaves empty fields out")
        XCTAssertEqual(work.entries[1].fromRole, "")
        XCTAssertEqual(work.updatedAt, time("2026-12-21T10:00:00Z"))
    }

    func testWorkWithoutAPlanOrQuestions() throws {
        let work = try decode(CloudWork.self, #"{"id":"w2","plan":null,"questions":null,"entries":null}"#)
        XCTAssertNil(work.plan)
        XCTAssertEqual(work.questions, [])
        XCTAssertEqual(work.entries, [])
        XCTAssertEqual(work.spendUSD, 0)
    }

    func testWorkCarriesTheCommissionPage() throws {
        let work = try decode(CloudWork.self, """
            {"id":"w1","phase":"implementing","status":"paused","paused":true,
             "pieces":[{"id":"p1","title":"Store","state":"merged","model":"opus","cost_usd":1.5,"depends_on":["p0","p2"]},{"id":"p2"}],
             "pieces_done":1,"pieces_total":2,"cap_usd":5,
             "pull_request":{"url":"https://github.com/acme/app/pull/9","number":9,"state":"open","checks":"failing"},
             "overlaps":[{"name":"Fix login","kind":"errand","files":["a.go","b.go"]}],
             "consults":[{"entry":31,"kind":"plan_gap","question":"Which store?"}],
             "health":{"rounds":2,"restarts":1,"send_failures":0,"panics":3,"anomalies":4,"last_reconcile_at":"2026-12-21T10:00:00Z"},
             "plan_waiting":3,"budget_waiting":{"version":4,"kind":"cap","cap_usd":5},
             "final_report":{"title":"Cloud","body":"Shipped."},
             "agents":[{"session_id":"s1","role":"manager","name":"Master","model":"opus"}],
             "entries":[{"id":5,"kind":"approval","data":{"approved":true,"version":3,"kind":"handoff"}}]}
            """)
        XCTAssertTrue(work.paused)
        XCTAssertEqual(work.pieces.map(\.id), ["p1", "p2"])
        XCTAssertEqual(work.pieces[0].title, "Store")
        XCTAssertEqual(work.pieces[0].state, "merged")
        XCTAssertEqual(work.pieces[0].model, "opus")
        XCTAssertEqual(work.pieces[0].costUSD, 1.5)
        XCTAssertEqual(work.pieces[0].dependsOn, ["p0", "p2"])
        XCTAssertEqual(work.pieces[1].state, "", "missing keys decode to defaults")
        XCTAssertEqual(work.pieces[1].dependsOn, [], "a piece from a Mac too old to say waits for none")
        XCTAssertEqual(work.piecesDone, 1)
        XCTAssertEqual(work.piecesTotal, 2)
        XCTAssertEqual(work.capUSD, 5)
        XCTAssertEqual(work.pullRequest?.url, "https://github.com/acme/app/pull/9")
        XCTAssertEqual(work.pullRequest?.number, 9)
        XCTAssertEqual(work.pullRequest?.state, "open")
        XCTAssertEqual(work.pullRequest?.checks, "failing")
        XCTAssertEqual(work.overlaps.first?.name, "Fix login")
        XCTAssertEqual(work.overlaps.first?.kind, "errand")
        XCTAssertEqual(work.overlaps.first?.files, ["a.go", "b.go"])
        XCTAssertEqual(work.consults.map(\.entry), [31])
        XCTAssertEqual(work.consults.first?.kind, "plan_gap")
        XCTAssertEqual(work.consults.first?.question, "Which store?")
        let health = try XCTUnwrap(work.health, "read as the Mac reads a detail's health")
        XCTAssertEqual([health.rounds, health.restarts, health.sendFailures, health.panics], [2, 1, 0, 3])
        XCTAssertEqual(health.lines(now: time("2026-12-21T10:00:00Z")).map(\.label),
                       ["Rounds without a change", "Agent restarts", "Send failures", "Panics", "Last checked"])
        XCTAssertEqual(work.planWaitingVersion, 3)
        XCTAssertEqual(work.budgetWaiting?.version, 4)
        XCTAssertEqual(work.budgetWaiting?.kind, .cap)
        XCTAssertEqual(work.budgetWaiting?.capUSD, 5)
        XCTAssertEqual(work.finalReport?.title, "Cloud")
        XCTAssertEqual(work.finalReport?.body, "Shipped.")
        XCTAssertEqual(work.agents.map(\.sessionID), ["s1"])
        XCTAssertEqual(work.agents.first?.role, "manager")
        XCTAssertEqual(work.agents.first?.name, "Master")
        XCTAssertEqual(work.agents.first?.model, "opus")
        XCTAssertEqual(work.entries.first?.data, ["approved": .bool(true), "version": .number(3), "kind": .string("handoff")])
    }

    func testPullRequestCarriesTheMacsState() throws {
        let pr = try decode(CloudPullRequest.self, #"{"number":9,"draft":true,"merge_waiting":false,"mend_running":true}"#)
        XCTAssertEqual(pr.draft, true)
        XCTAssertEqual(pr.mergeWaiting, false)
        XCTAssertEqual(pr.mendRunning, true)
    }

    func testPullRequestFromAMacTooOldToSayItsState() throws {
        let pr = try decode(CloudPullRequest.self, #"{"number":9,"state":"open","checks":"passing"}"#)
        XCTAssertNil(pr.draft, "missing, not false, so the phone falls back to the phase")
        XCTAssertNil(pr.mergeWaiting)
        XCTAssertNil(pr.mendRunning)
    }

    func testWorkFromAMacThatSendsNoCommissionPage() throws {
        let work = try decode(CloudWork.self, #"{"id":"w1","pull_request":null,"budget_waiting":null,"final_report":null,"health":null}"#)
        XCTAssertFalse(work.paused)
        XCTAssertEqual(work.pieces, [])
        XCTAssertEqual([work.piecesDone, work.piecesTotal, work.planWaitingVersion], [0, 0, 0])
        XCTAssertEqual(work.capUSD, 0, "no cap")
        XCTAssertNil(work.pullRequest)
        XCTAssertEqual(work.overlaps, [])
        XCTAssertEqual(work.consults, [])
        XCTAssertNil(work.health)
        XCTAssertNil(work.budgetWaiting)
        XCTAssertNil(work.finalReport)
        XCTAssertEqual(work.agents, [])
        XCTAssertNil(work.dials, "a Mac too old to publish the dials")
        XCTAssertNil(try decode(CloudWork.self, #"{"id":"w1","health":{}}"#).health, "an empty health says nothing")
    }

    func testWorkCarriesTheDialsItRunsOn() throws {
        let work = try decode(CloudWork.self, """
            {"id":"w1","autonomy":6,"dials":{"discovery":5,"requirements":4,"planner_freedom":1,"plan_detail":2,
             "supervision":4,"consult_rights":3,"code_review":5,"test_level":5}}
            """)
        XCTAssertEqual(work.dials, WorkDials(values: ["discovery": 5, "requirements": 4, "planner_freedom": 1, "plan_detail": 2,
                                                     "supervision": 4, "consult_rights": 3, "code_review": 5, "test_level": 5]))
    }

    func testWorkWithoutAllEightDialsHasNone() throws {
        for dials in ["null", #"{"discovery":5}"#, "{}"] {
            XCTAssertNil(try decode(CloudWork.self, #"{"id":"w1","dials":\#(dials)}"#).dials, dials)
        }
        XCTAssertThrowsError(try decode(CloudWork.self, #"{"id":"w1","dials":[5]}"#), "dials that are not an object do not fit")
    }

    func testWorkCarriesItsBugs() throws {
        let work = try decode(CloudWork.self, """
            {"id":"w1","bugs":[
              {"id":"b2","title":"Login fails","description":"Safari only","state":"awaiting_deploy","severity":"high",
               "impact":"everyone","fix_kind_suggested":"commission","created_at":"2026-12-21T10:00:00Z",
               "deployed_at":"2026-12-22T09:30:00Z"},
              {"id":"b1","state":"open","fix_kind_suggested":"","created_at":"2026-12-20T10:00:00Z","deployed_at":null}]}
            """)
        XCTAssertEqual(work.bugs.map(\.id), ["b2", "b1"], "in the Mac's order, newest first")
        let bug = work.bugs[0]
        XCTAssertEqual(bug.title, "Login fails")
        XCTAssertEqual(bug.description, "Safari only")
        XCTAssertEqual(bug.state, "awaiting_deploy")
        XCTAssertEqual(bug.severity, "high")
        XCTAssertEqual(bug.impact, "everyone")
        XCTAssertEqual(bug.fixKindSuggested, .commission)
        XCTAssertEqual(bug.createdAt, time("2026-12-21T10:00:00Z"))
        XCTAssertEqual(bug.deployedAt, time("2026-12-22T09:30:00Z"))
        let untriaged = work.bugs[1]
        XCTAssertEqual([untriaged.title, untriaged.severity, untriaged.impact], ["", "", ""], "triage has not set them")
        XCTAssertNil(untriaged.fixKindSuggested, "empty is no suggestion")
        XCTAssertNil(untriaged.deployedAt, "not deployed")
        XCTAssertNil(try decode(CloudWork.self, #"{"id":"w1","bugs":[{"id":"b1","fix_kind_suggested":"later"}]}"#).bugs[0].fixKindSuggested,
                     "a suggestion this app does not know is none")
        XCTAssertEqual(try decode(CloudWork.self, #"{"id":"w1","bugs":null}"#).bugs, [], "a Mac that publishes no bugs")
    }

    func testABudgetWaitingToStartHasNoCap() throws {
        let start = try decode(CloudWork.self, #"{"id":"w1","budget_waiting":{"version":2,"kind":"start","cap_usd":0}}"#).budgetWaiting
        XCTAssertEqual(start?.kind, .start)
        XCTAssertEqual(start?.capUSD, 0)
        XCTAssertEqual(try decode(CloudWork.self, #"{"id":"w1","budget_waiting":{"version":2,"kind":"later"}}"#).budgetWaiting?.kind,
                       .start, "a kind this app does not know reads as going over the budget")
    }

    func testTheCommissionPageIsStrictAboutTypes() {
        for bad in [#"{"id":"w1","paused":"yes"}"#, #"{"id":"w1","pieces":[{"title":"No id"}]}"#,
                    #"{"id":"w1","budget_waiting":{"kind":"cap"}}"#, #"{"id":"w1","agents":[{"role":"manager"}]}"#,
                    #"{"id":"w1","consults":[{"question":"No entry"}]}"#, #"{"id":"w1","cap_usd":"5"}"#,
                    #"{"id":"w1","entries":[{"id":1,"data":[true]}]}"#, #"{"id":"w1","bugs":[{"title":"No id"}]}"#,
                    #"{"id":"w1","bugs":[{"id":"b1","deployed_at":"yesterday"}]}"#, #"{"id":"w1","bugs":[{"id":"b1","state":3}]}"#] {
            XCTAssertThrowsError(try decode(CloudWork.self, bad), bad)
        }
    }

    func testASessionCarriesItsStatusStrip() throws {
        let session = try decodeSession("""
            {"id":"s1","cost_usd":0.42,"context_left_pct":63,"branch":"agent/fix","pr_url":"https://github.com/acme/app/pull/3",
             "pr_state":"OPEN","closed":true,"permission_mode":"acceptEdits"}
            """)
        XCTAssertEqual(session.costUSD, 0.42)
        XCTAssertEqual(session.contextLeftPct, 63)
        XCTAssertEqual(session.branch, "agent/fix")
        XCTAssertEqual(session.prURL, "https://github.com/acme/app/pull/3")
        XCTAssertEqual(session.prState, "OPEN")
        XCTAssertTrue(session.closed)
        XCTAssertEqual(session.permissionMode, "acceptEdits")

        let sparse = try decodeSession(#"{"id":"s1","context_left_pct":null}"#)
        XCTAssertNil(sparse.contextLeftPct, "the agent has not said")
        XCTAssertEqual(sparse.costUSD, 0)
        XCTAssertFalse(sparse.closed)
        XCTAssertEqual([sparse.branch, sparse.prURL, sparse.prState, sparse.permissionMode], ["", "", "", ""])
        guard case .undecodable = try record("session", "s1", body: #"{"id":"s1","context_left_pct":"63"}"#).body else {
            return XCTFail("a percent that is not a number decoded")
        }
    }

    func testSession() throws {
        let rec = try record("session", "s1", body: """
            {"id":"s1","name":"Fix login","status":"running","agent":"claude","model":"opus","work_id":"w1",
             "updated_at":"2026-12-21T10:00:00Z"}
            """)
        guard case .session(let session) = rec.body else { return XCTFail("got \(String(describing: rec.body))") }
        XCTAssertEqual(session.id, "s1")
        XCTAssertEqual(session.name, "Fix login")
        XCTAssertEqual(session.status, "running")
        XCTAssertEqual(session.agent, "claude")
        XCTAssertEqual(session.model, "opus")
        XCTAssertEqual(session.workID, "w1")
        XCTAssertEqual(session.updatedAt, time("2026-12-21T10:00:00Z"))
        XCTAssertEqual(session.pendingPermissions, [], "a session that waits on nothing")
    }

    func testASessionCarriesThePermissionsItWaitsOn() throws {
        let rec = try record("session", "s1", body: """
            {"id":"s1","pending_permissions":[{"id":"p1","tool":"Bash","summary":"go test ./..."},{"id":"p2"}]}
            """)
        guard case .session(let session) = rec.body else { return XCTFail("got \(String(describing: rec.body))") }
        XCTAssertEqual(session.pendingPermissions.map(\.id), ["p1", "p2"])
        XCTAssertEqual(session.pendingPermissions[0].tool, "Bash")
        XCTAssertEqual(session.pendingPermissions[0].summary, "go test ./...")
        XCTAssertEqual(session.pendingPermissions[1].tool, "", "missing keys decode to defaults")
        XCTAssertEqual(try decodeSession(#"{"id":"s1","pending_permissions":null}"#).pendingPermissions, [])
    }

    func testAPermissionWithoutAnIDOrOfTheWrongTypeMakesTheBodyUndecodable() throws {
        for bad in [#"{"id":"s1","pending_permissions":[{"tool":"Bash"}]}"#, #"{"id":"s1","pending_permissions":{"id":"p1"}}"#] {
            guard case .undecodable = try record("session", "s1", body: bad).body else { return XCTFail("\(bad) decoded") }
        }
    }

    private func decodeSession(_ body: String) throws -> CloudSession {
        guard case .session(let session) = try record("session", "s1", body: body).body else { throw CocoaError(.coderReadCorrupt) }
        return session
    }

    func testChat() throws {
        let rec = try record("chat", "s1/3", body: """
            {"session_id":"s1","index":3,"role":"assistant","at":"2026-12-21T10:00:00Z",
             "parts":[{"type":"text","text":"Done."},{"type":"attachment","name":"shot.png"},{"type":"video","url":"x"}]}
            """)
        XCTAssertEqual(rec.id, "s1/3")
        guard case .chat(let message) = rec.body else { return XCTFail("got \(String(describing: rec.body))") }
        XCTAssertEqual(message.sessionID, "s1")
        XCTAssertEqual(message.index, 3)
        XCTAssertEqual(message.role, "assistant")
        XCTAssertEqual(message.at, time("2026-12-21T10:00:00Z"))
        XCTAssertEqual(message.parts, [.text("Done."), .attachment(name: "shot.png"), .other(type: "video")])
    }

    func testTodo() throws {
        let rec = try record("todo", "t1", body: """
            {"id":"t1","title":"Write docs","notes":"cloud-sync.md","done":true,"work_id":"w1","session_id":"s1",
             "issue_url":"https://github.com/acme/app/issues/9","updated_at":"2026-12-21T10:00:00Z"}
            """)
        guard case .todo(let todo) = rec.body else { return XCTFail("got \(String(describing: rec.body))") }
        XCTAssertEqual(todo.id, "t1")
        XCTAssertEqual(todo.title, "Write docs")
        XCTAssertEqual(todo.notes, "cloud-sync.md")
        XCTAssertTrue(todo.done)
        XCTAssertEqual(todo.workID, "w1")
        XCTAssertEqual(todo.sessionID, "s1")
        XCTAssertEqual(todo.issueURL, "https://github.com/acme/app/issues/9")
        XCTAssertEqual(todo.updatedAt, time("2026-12-21T10:00:00Z"))
    }

    func testMemory() throws {
        let rec = try record("memory", String(repeating: "ab", count: 32), body: """
            {"label":"Decision","key":"k1","name":"Use CloudFront","summary":"No domain","aliases":["cdn"],
             "props":{"affects":["deploy"],"weight":2,"final":true,"note":null},"status":"active","confidence":0.9,
             "created_at":"2026-12-20T10:00:00Z","updated_at":"2026-12-21T10:00:00Z","login":"octo"}
            """)
        guard case .memory(let memory) = rec.body else { return XCTFail("got \(String(describing: rec.body))") }
        XCTAssertEqual(memory.label, "Decision")
        XCTAssertEqual(memory.key, "k1")
        XCTAssertEqual(memory.name, "Use CloudFront")
        XCTAssertEqual(memory.summary, "No domain")
        XCTAssertEqual(memory.aliases, ["cdn"])
        XCTAssertEqual(memory.props, ["affects": .array([.string("deploy")]), "weight": .number(2), "final": .bool(true),
                                      "note": .null])
        XCTAssertEqual(memory.status, "active")
        XCTAssertEqual(memory.confidence, 0.9)
        XCTAssertEqual(memory.createdAt, time("2026-12-20T10:00:00Z"))
        XCTAssertEqual(memory.updatedAt, time("2026-12-21T10:00:00Z"))
        XCTAssertEqual(memory.login, "octo")
    }

    func testRepoSettings() throws {
        let rec = try record("repo_settings", "settings", body: """
            {"rubrics":[{"use":"grading","file":"risk.py","kind":"py","content":"print(1)","sha256":"aa"}],
             "skills":[{"id":"sk1","sha256":"bb","name":"Linear","description":"Issues",
                        "servers":[{"name":"linear","type":"stdio","command":"npx","env":{"TOKEN":"keychain:LINEAR"}}],
                        "projects":["acme/app"]}],
             "memory_rules":{"name":"App","aliases":["the app"],"exclude":["vendor/"]}}
            """)
        guard case .repoSettings(let settings) = rec.body else { return XCTFail("got \(String(describing: rec.body))") }
        let rubric = try XCTUnwrap(settings.rubrics.first)
        XCTAssertEqual(rubric.use, "grading")
        XCTAssertEqual(rubric.file, "risk.py")
        XCTAssertEqual(rubric.kind, "py")
        XCTAssertEqual(rubric.content, "print(1)")
        XCTAssertEqual(rubric.sha256, "aa")
        let skill = try XCTUnwrap(settings.skills.first)
        XCTAssertEqual(skill.id, "sk1")
        XCTAssertEqual(skill.sha256, "bb")
        XCTAssertEqual(skill.name, "Linear")
        XCTAssertEqual(skill.description, "Issues")
        XCTAssertEqual(skill.fields["projects"], .array([.string("acme/app")]), "the rest is kept as sent")
        guard case .array(let servers) = skill.fields["servers"], case .object(let server) = servers.first else {
            return XCTFail("servers: \(String(describing: skill.fields["servers"]))")
        }
        XCTAssertEqual(server["env"], .object(["TOKEN": .string("keychain:LINEAR")]))
        XCTAssertEqual(settings.memoryRules.name, "App")
        XCTAssertEqual(settings.memoryRules.aliases, ["the app"])
        XCTAssertEqual(settings.memoryRules.exclude, ["vendor/"])
    }

    func testEmptyRepoSettings() throws {
        let settings = try decode(CloudRepoSettings.self, "{}")
        XCTAssertEqual(settings.rubrics, [])
        XCTAssertEqual(settings.skills, [])
        XCTAssertEqual(settings.memoryRules.exclude, [])
    }

    func testAWrongTypeOrABadTimeStillFails() {
        XCTAssertThrowsError(try decode(CloudTodo.self, #"{"id":"t1","done":"yes"}"#))
        XCTAssertThrowsError(try decode(CloudTodo.self, #"{"id":"t1","updated_at":"yesterday"}"#))
        XCTAssertThrowsError(try decode(CloudWork.self, #"{"title":"no id"}"#))
    }

    func testAPageAndMachinesAndMe() throws {
        let page = try decode(CloudRecordPage.self, #"{"records":[{"kind":"todo","id":"t1","version":1,"seq":5,"body":{"id":"t1"}}],"next":5}"#)
        XCTAssertEqual(page.records.map(\.seq), [5])
        XCTAssertEqual(page.next, 5)
        XCTAssertEqual(try decode(CloudRecordPage.self, #"{"records":null,"next":9}"#).records, [])

        let machines = try decode([CloudMachine].self, """
            [{"machine_id":"mac-1","name":"Studio","repos":["acme/app"],"last_seen_at":"2026-12-21T10:00:00Z"},
             {"machine_id":"mac-2","name":"Air","repos":null,"last_seen_at":"0001-01-01T00:00:00Z"}]
            """)
        XCTAssertEqual(machines.map(\.id), ["mac-1", "mac-2"])
        XCTAssertEqual(machines[0].repos, [CloudRepo("acme/app")!])
        XCTAssertEqual(machines[0].lastSeenAt, time("2026-12-21T10:00:00Z"))
        XCTAssertEqual(machines[1].repos, [])
        XCTAssertNil(machines[1].lastSeenAt, "Go's zero time means never")

        let me = try decode(CloudMe.self, #"{"login":"octo","id":583231}"#)
        XCTAssertEqual(me.login, "octo")
        XCTAssertEqual(me.id, 583_231)
    }

    // MARK: Commands

    func testACommandDecodesWithItsAction() throws {
        let command = try decode(CloudCommand.self, """
            {"id":"c1","kind":"work","target_id":"w1","action":"work.answer",
             "args":{"entry":17,"answers":{"Which region?":"us-east-2"}},"login":"octo","status":"done",
             "message":"answered","created_at":"2026-12-21T10:00:00Z","updated_at":"2026-12-21T10:00:01.5Z"}
            """)
        XCTAssertEqual(command.id, "c1")
        XCTAssertEqual(command.kind, "work")
        XCTAssertEqual(command.targetID, "w1")
        XCTAssertEqual(command.action, "work.answer")
        XCTAssertEqual(command.request, .workAnswer(entry: 17, answers: ["Which region?": "us-east-2"]))
        XCTAssertEqual(command.login, "octo")
        XCTAssertEqual(command.status, .done)
        XCTAssertEqual(command.message, "answered")
        XCTAssertEqual(command.workID, "")
        XCTAssertEqual(command.createdAt, time("2026-12-21T10:00:00Z"))
        XCTAssertEqual(command.updatedAt, time("2026-12-21T10:00:01.5Z"))
    }

    func testAWorkCreateCommandNamesTheWorkItMade() throws {
        let command = try decode(CloudCommand.self, """
            {"id":"c2","kind":"machine","target_id":"mac-1","action":"work.create","args":{"kind":"errand","objective":"Fix it"},
             "login":"octo","status":"done","work_id":"w9"}
            """)
        XCTAssertEqual(command.request, .workCreate(kind: .errand, objective: "Fix it"))
        XCTAssertEqual(command.workID, "w9")
    }

    func testAnEntryIDBeyondDoublePrecisionSurvives() throws {
        let command = try decode(CloudCommand.self, #"{"id":"c1","kind":"work","action":"work.answer","args":{"entry":9007199254740993,"text":"y"},"status":"done"}"#)
        XCTAssertEqual(command.request, .workAnswer(entry: 9_007_199_254_740_993, text: "y"))
    }

    func testACommandWithAnUnknownActionKeepsItsName() throws {
        let command = try decode(CloudCommand.self, #"{"id":"c3","kind":"work","action":"work.rename","args":{},"status":"pending"}"#)
        XCTAssertEqual(command.action, "work.rename")
        XCTAssertNil(command.request)
        XCTAssertThrowsError(try decode(CloudCommand.self, #"{"id":"c4","kind":"work","action":"work.answer","status":"maybe"}"#))
    }

    /// Every action, its wire name and kind, and its arguments as internal/cloud/wire checks them.
    static let actions: [(CloudAction, String, String, String)] = [
        (.workAnswer(entry: 3, answers: ["Which?": "A"]), "work.answer", "work", #"{"answers":{"Which?":"A"},"entry":3}"#),
        (.workAnswer(entry: 3, text: "yes"), "work.answer", "work", #"{"entry":3,"text":"yes"}"#),
        (.workAnswer(entry: 3, youDecide: true), "work.answer", "work", #"{"entry":3,"you_decide":true}"#),
        (.workApprove(version: 1), "work.approve", "work", #"{"version":1}"#),
        (.workApprove(version: 1, reason: "fine"), "work.approve", "work", #"{"reason":"fine","version":1}"#),
        (.workReject(version: 2, reason: "too big"), "work.reject", "work", #"{"reason":"too big","version":2}"#),
        (.workMessage(text: "hi"), "work.message", "work", #"{"text":"hi"}"#),
        (.chatSend(text: "hi"), "chat.send", "session", #"{"text":"hi"}"#),
        (.chatPermission(id: "p1", allow: false), "chat.permission", "session", #"{"allow":false,"id":"p1"}"#),
        (.todoUpdate(done: false), "todo.update", "todo", #"{"done":false}"#),
        (.todoUpdate(title: "New", notes: ""), "todo.update", "todo", #"{"notes":"","title":"New"}"#),
        (.workCreate(kind: .commission, objective: "ship", title: "Ship"), "work.create", "machine",
         #"{"kind":"commission","objective":"ship","title":"Ship"}"#),
        (.workCreate(kind: .errand, objective: "fix"), "work.create", "machine", #"{"kind":"errand","objective":"fix"}"#),
        (.workCreate(kind: .errand, objective: "fix", title: "Fix", options: CloudErrandOptions(
            tool: .grok, model: "grok-4", effort: "high", branch: "fix-login", newBranch: true, mode: .terminal)), "work.create", "machine",
         #"{"branch":"fix-login","effort":"high","kind":"errand","mode":"terminal","model":"grok-4","new_branch":true,"#
             + #""objective":"fix","title":"Fix","tool":"grok"}"#),
        (.workCreate(kind: .errand, objective: "fix", options: CloudErrandOptions(tool: .auto, branch: "main", mode: .chat)),
         "work.create", "machine", #"{"branch":"main","kind":"errand","mode":"chat","objective":"fix","tool":"auto"}"#),
        (.workCreate(kind: .errand, objective: "fix", options: CloudErrandOptions(tool: .claude, model: "opus")),
         "work.create", "machine", #"{"kind":"errand","model":"opus","objective":"fix","tool":"claude"}"#),
        (.workPause, "work.pause", "work", "{}"),
        (.workResume, "work.resume", "work", "{}"),
        (.workCancel, "work.cancel", "work", "{}"),
        (.workClose, "work.close", "work", "{}"),
        (.workCap(usd: 7.5), "work.cap", "work", #"{"usd":7.5}"#),
        (.workCap(usd: 5), "work.cap", "work", #"{"usd":5}"#),
        (.workAutonomy(level: 9), "work.autonomy", "work", #"{"level":9}"#),
        (.workAutonomy(level: 0, dials: WorkDials(values: ["discovery": 1, "requirements": 2, "planner_freedom": 4, "plan_detail": 5,
                                                           "supervision": 3, "consult_rights": 2, "code_review": 5, "test_level": 5])),
         "work.autonomy", "work",
         #"{"dials":{"code_review":5,"consult_rights":2,"discovery":1,"plan_detail":5,"planner_freedom":4,"requirements":2,"#
             + #""supervision":3,"test_level":5},"level":0}"#),
        (.workAutonomy(level: 4, dials: WorkDials()), "work.autonomy", "work",
         #"{"dials":{"code_review":3,"consult_rights":3,"discovery":3,"plan_detail":3,"planner_freedom":3,"requirements":3,"#
             + #""supervision":3,"test_level":3},"level":4}"#),
        (.chatInterrupt, "chat.interrupt", "session", "{}"),
        (.sessionClose, "session.close", "session", "{}"),
        (.todoCreate(title: "Buy milk"), "todo.create", "machine", #"{"title":"Buy milk"}"#),
        (.todoCreate(title: "Buy milk", notes: "Oat"), "todo.create", "machine", #"{"notes":"Oat","title":"Buy milk"}"#),
        (.todoRun(as: .errand), "todo.run", "todo", #"{"as":"errand"}"#),
        (.todoRun(as: .commission), "todo.run", "todo", #"{"as":"commission"}"#),
        (.analyticsReport(view: .overview, period: .month), "analytics.report", "machine", #"{"period":"month","view":"overview"}"#),
        (.analyticsReport(view: .delivery, period: .week, page: 2), "analytics.report", "machine",
         #"{"page":2,"period":"week","view":"delivery"}"#),
        (.analyticsReport(view: .schema), "analytics.report", "machine", #"{"view":"schema"}"#),
        (.analyticsReport(view: .questions), "analytics.report", "machine", #"{"view":"questions"}"#),
        (.analyticsReport(view: .explore, period: .quarter, explore: ExploreQuery(
            dataset: "activity", by: ["repo"], measures: ["cost"],
            wheres: [.init(dim: "model", values: ["opus", "sonnet"], not: true), .init(dim: "repo", values: ["api"])],
            sort: "-cost", limit: 10, facets: ["model"])), "analytics.report", "machine",
         #"{"explore":{"by":["repo"],"dataset":"activity","facets":["model"],"limit":10,"measures":["cost"],"sort":"-cost","#
             + #""where":[{"dim":"model","not":true,"values":["opus","sonnet"]},{"dim":"repo","values":["api"]}]},"#
             + #""period":"quarter","view":"explore"}"#),
        (.analyticsReport(view: .explore, period: .day, explore: ExploreQuery(dataset: "")), "analytics.report", "machine",
         #"{"explore":{},"period":"day","view":"explore"}"#),
        (.sessionShip(CloudShip(commit: true, message: "Fix login", push: true, openPR: true, title: "Fix login", body: "Why",
                                draft: true)), "session.ship", "session",
         #"{"body":"Why","commit":true,"draft":true,"message":"Fix login","open_pr":true,"push":true,"title":"Fix login"}"#),
        (.sessionShip(CloudShip(commit: true, push: false, openPR: false)), "session.ship", "session",
         #"{"commit":true,"open_pr":false,"push":false}"#),
        (.sessionShipText, "session.ship_text", "session", "{}"),
        (.sessionMerge, "session.merge", "session", "{}"),
        (.sessionReopen, "session.reopen", "session", "{}"),
        (.workPRReady, "work.pr.ready", "work", "{}"),
        (.workPRMerge, "work.pr.merge", "work", "{}"),
        (.workPRMergeCancel, "work.pr.merge_cancel", "work", "{}"),
        (.workPRRetry, "work.pr.retry", "work", "{}"),
        (.workMend(), "work.mend", "work", #"{"fix":"both"}"#),
        (.workMend(fix: .ci, note: "Flaky test"), "work.mend", "work", #"{"fix":"ci","note":"Flaky test"}"#),
        (.workMend(model: "sonnet"), "work.mend", "work", #"{"fix":"both","model":"sonnet"}"#),
        (.mendStart(pr: 12, fix: .comments), "mend.start", "machine", #"{"fix":"comments","pr":12}"#),
        (.mendStart(pr: 12, note: "Keep the API"), "mend.start", "machine", #"{"fix":"both","note":"Keep the API","pr":12}"#),
        (.mendStart(pr: 12, fix: .ci, model: "grok-4"), "mend.start", "machine", #"{"fix":"ci","model":"grok-4","pr":12}"#),
        (.bugFile(description: "Login fails on Safari"), "bug.file", "work", #"{"description":"Login fails on Safari"}"#),
        (.bugStart(bugID: "b1"), "bug.start", "work", #"{"bug_id":"b1"}"#),
        (.bugStart(bugID: "b1", as: .commission), "bug.start", "work", #"{"as":"commission","bug_id":"b1"}"#),
        (.bugReopen(bugID: "b1"), "bug.reopen", "work", #"{"bug_id":"b1"}"#),
        (.bugDeployed(bugID: "b1"), "bug.deployed", "work", #"{"bug_id":"b1"}"#),
        (.workCompare(objective: "Speed up the build"), "work.compare", "machine", #"{"objective":"Speed up the build"}"#),
        (.workCompare(objective: "Speed up the build", title: "Faster build", branch: "main"), "work.compare", "machine",
         #"{"branch":"main","objective":"Speed up the build","title":"Faster build"}"#),
        (.workCompare(objective: "Speed up", claude: CloudModelChoice(model: "opus", effort: "high"),
                      grok: CloudModelChoice(model: "grok-4", effort: "low")), "work.compare", "machine",
         #"{"claude_effort":"high","claude_model":"opus","grok_effort":"low","grok_model":"grok-4","objective":"Speed up"}"#),
        (.workCompare(objective: "Speed up", grok: CloudModelChoice(model: "grok-4")), "work.compare", "machine",
         #"{"grok_model":"grok-4","objective":"Speed up"}"#),
        (.workCompare(objective: "Speed up", claude: CloudModelChoice(effort: "low")), "work.compare", "machine",
         #"{"claude_effort":"low","objective":"Speed up"}"#),
        (.workCompare(objective: "Speed up", claude: CloudModelChoice(model: "opus")), "work.compare", "machine",
         #"{"claude_model":"opus","objective":"Speed up"}"#),
        (.workPieceRoute(piece: "p1", model: "opus"), "work.piece.route", "work", #"{"model":"opus","piece":"p1"}"#),
        (.workPieceRoute(piece: "p1", model: "opus", effort: "high"), "work.piece.route", "work",
         #"{"effort":"high","model":"opus","piece":"p1"}"#),
        (.workPieceRetry(piece: "p1"), "work.piece.retry", "work", #"{"piece":"p1"}"#),
        (.workPieceSkip(piece: "p2"), "work.piece.skip", "work", #"{"piece":"p2"}"#),
        (.workRestart(.manager), "work.restart", "work", #"{"role":"manager"}"#),
        (.workRestart(.worker()), "work.restart", "work", #"{"role":"worker"}"#),
        (.workRestart(.worker(piece: "p1")), "work.restart", "work", #"{"piece":"p1","role":"worker"}"#),
        (.sessionForget, "session.forget", "session", "{}"),
        (.machineOptions(), "machine.options", "machine", "{}"),
        (.machineOptions(repo: CloudRepo("octo/app")), "machine.options", "machine", #"{"repo":"octo\/app"}"#),
    ]

    func testEveryActionEncodesAsTheServiceChecksItAndRoundTrips() throws {
        for (action, name, kind, args) in Self.actions {
            XCTAssertEqual(action.name, name)
            XCTAssertEqual(action.targetKind, kind, name)
            let encoded = try action.encodedArgs()
            XCTAssertEqual(String(decoding: encoded, as: UTF8.self), args)
            let command = try decode(CloudCommand.self, """
                {"id":"c1","kind":"\(kind)","action":"\(name)","args":\(args),"status":"pending"}
                """)
            XCTAssertEqual(command.request, action)
        }
    }

    func testArgsTheServiceLeavesOutReadAsTheirDefaults() throws {
        func request(_ action: String, _ kind: String, _ args: String) throws -> CloudAction? {
            try decode(CloudCommand.self, #"{"id":"c1","kind":"\#(kind)","action":"\#(action)","args":\#(args),"status":"done"}"#).request
        }
        XCTAssertEqual(try request("work.mend", "work", "{}"), .workMend(fix: .both), "no focus is both")
        XCTAssertEqual(try request("mend.start", "machine", #"{"pr":3}"#), .mendStart(pr: 3, fix: .both))
        XCTAssertEqual(try request("analytics.report", "machine", #"{"view":"overview","period":"year"}"#),
                       .analyticsReport(view: .overview, period: .year, page: 0))
        XCTAssertEqual(try request("analytics.report", "machine", #"{"view":"explore","period":"day","explore":{"where":[{"dim":"repo"}]}}"#),
                       .analyticsReport(view: .explore, period: .day, explore: ExploreQuery(dataset: "", wheres: [.init(dim: "repo", values: [])])))
        XCTAssertEqual(try request("session.ship", "session", #"{"open_pr":true}"#),
                       .sessionShip(CloudShip(commit: false, push: false, openPR: true)))
        XCTAssertEqual(try request("work.create", "machine", #"{"kind":"errand","objective":"fix","new_branch":false}"#),
                       .workCreate(kind: .errand, objective: "fix"), "no option is every default")
        XCTAssertEqual(try request("work.autonomy", "work", #"{"level":0,"dials":{"discovery":2}}"#),
                       .workAutonomy(level: 0, dials: WorkDials(values: ["discovery": 2])), "a dial left out is the middle")
    }

    func testANegativePageIsSentSoTheServiceRefusesIt() throws {
        let args = try CloudAction.analyticsReport(view: .overview, period: .month, page: -1).encodedArgs()
        XCTAssertEqual(String(decoding: args, as: UTF8.self), #"{"page":-1,"period":"month","view":"overview"}"#)
    }

    func testArgsOutsideTheServicesListsAreRefused() {
        let bad: [(String, String, String)] = [
            ("analytics.report", "machine", #"{"view":"weekly","period":"week"}"#),
            ("analytics.report", "machine", #"{"view":"overview","period":"fortnight"}"#),
            ("analytics.report", "machine", #"{"period":"week"}"#),
            ("analytics.report", "machine", #"{"view":"explore","period":"day","explore":{"where":[{"values":["a"]}]}}"#),
            ("work.mend", "work", #"{"fix":"everything"}"#),
            ("mend.start", "machine", #"{"fix":"ci"}"#),
            ("bug.start", "work", #"{"bug_id":"b1","as":"task"}"#),
            ("bug.reopen", "work", "{}"),
            ("bug.file", "work", "{}"),
            ("work.create", "machine", #"{"kind":"errand","objective":"fix","tool":"gpt"}"#),
            ("work.create", "machine", #"{"kind":"errand","objective":"fix","mode":"tmux"}"#),
            ("work.create", "machine", #"{"kind":"errand","objective":"fix","new_branch":"yes"}"#),
            ("work.compare", "machine", #"{"title":"No objective"}"#),
            ("work.compare", "machine", #"{"objective":"x","claude_model":7}"#),
            ("work.compare", "machine", #"{"objective":"x","grok_effort":["high"]}"#),
            ("work.piece.route", "work", #"{"piece":"p1"}"#),
            ("work.piece.retry", "work", "{}"),
            ("work.piece.skip", "work", #"{"piece":7}"#),
            ("work.restart", "work", #"{"role":"reviewer"}"#),
            ("work.restart", "work", "{}"),
            ("work.restart", "work", #"{"role":"manager","piece":"p1"}"#),
            ("work.autonomy", "work", #"{"level":3,"dials":{"discovery":"high"}}"#),
            ("machine.options", "machine", #"{"repo":"not a repo"}"#),
        ]
        for (action, kind, args) in bad {
            XCTAssertThrowsError(try decode(CloudCommand.self, #"{"id":"c1","kind":"\#(kind)","action":"\#(action)","args":\#(args),"status":"done"}"#),
                                 "\(action) \(args)")
        }
    }

    func testAReplyCarriesTheMacsAnswer() throws {
        let reply = try decode(CloudReply.self, """
            {"command_id":"c1","kind":"analytics.report","status":"ok","body":{"spend_usd":4.5,"rows":[1,2]},
             "machine_id":"mac-1","updated_at":"2026-12-22T10:00:00Z"}
            """)
        XCTAssertEqual(reply.commandID, "c1")
        XCTAssertEqual(reply.kind, .analytics)
        XCTAssertEqual(reply.status, .ok)
        XCTAssertEqual(reply.error, "")
        XCTAssertEqual(reply.body, .object(["spend_usd": .number(4.5), "rows": .array([.number(1), .number(2)])]))
        XCTAssertEqual((reply.body.any as? JSON)?.double("spend_usd"), 4.5, "the Mac's JSON readers read the body")
        XCTAssertEqual(reply.machineID, "mac-1")
        XCTAssertEqual(reply.updatedAt, time("2026-12-22T10:00:00Z"))
    }

    func testAnErrorReplySaysWhyAndHasNoBody() throws {
        let reply = try decode(CloudReply.self, #"{"command_id":"c2","kind":"ship.text","status":"error","error":"No changes to ship"}"#)
        XCTAssertEqual(reply.kind, .shipText)
        XCTAssertEqual(reply.status, .error)
        XCTAssertEqual(reply.error, "No changes to ship")
        XCTAssertEqual(reply.body, .null)
        XCTAssertNil(reply.updatedAt)
    }

    func testAMachineOptionsReplyCarriesTheMacsChoices() throws {
        let reply = try decode(CloudReply.self, """
            {"command_id":"c3","kind":"machine.options","status":"ok","body":{
             "tools":["claude","grok"],
             "models":[{"id":"opus","name":"Opus","tool":"claude","default":true},{"id":"sonnet","name":"Sonnet","tool":"claude"},
                       {"id":"grok-4","name":"Grok 4","tool":"grok","source":"grok"}],
             "efforts":{"claude":["low","medium","high"],"grok":["low","high"]},
             "branches":["main","fix-login"]}}
            """)
        XCTAssertEqual(reply.kind, .machineOptions)
        let options = try XCTUnwrap(try CloudMachineOptions(reply))
        XCTAssertEqual(options.tools, ["claude", "grok"])
        XCTAssertEqual(options.models.map(\.id), ["opus", "sonnet", "grok-4"])
        XCTAssertEqual(options.models.map(\.name), ["Opus", "Sonnet", "Grok 4"])
        XCTAssertEqual(options.models.map(\.tool), ["claude", "claude", "grok"])
        XCTAssertEqual(options.models.map(\.isDefault), [true, false, false])
        XCTAssertEqual(options.models.map(\.source), ["", "", "grok"])
        XCTAssertEqual(options.efforts, ["claude": ["low", "medium", "high"], "grok": ["low", "high"]])
        XCTAssertEqual(options.branches, ["main", "fix-login"])
    }

    func testMachineOptionsWithoutARepoHaveNoBranches() throws {
        let reply = try decode(CloudReply.self, #"{"command_id":"c3","kind":"machine.options","status":"ok","body":{"tools":[],"models":[],"efforts":{}}}"#)
        let options = try XCTUnwrap(try CloudMachineOptions(reply))
        XCTAssertEqual(options.branches, [])
        XCTAssertEqual(options.models, [])
        XCTAssertNil(options.policy, "a Mac too old to send its policy")
    }

    func testAMachineOptionsReplyCarriesTheMacsPolicy() throws {
        let reply = try decode(CloudReply.self, """
            {"command_id":"c3","kind":"machine.options","status":"ok","body":{"tools":[],"models":[],"efforts":{},"policy":{
             "default":5,
             "presets":[{"level":6,"name":"Careful","groups":{"asks_first":["The plan"]},
                         "policy":{"discovery":"thorough","dials":{"discovery":4,"requirements":4,"planner_freedom":2,
                                   "plan_detail":4,"supervision":4,"consult_rights":3,"code_review":5,"test_level":5}}},
                        {"level":5,"name":"Balanced"}],
             "dials":[{"id":"discovery","label":"Investigation","description":"How much the planner looks first",
                       "levels":[{"level":5,"label":"Exhaustive","description":"Reads everything"},
                                 {"level":1,"label":"Minimal","description":"Starts at once"}]}]}}}
            """)
        let policy = try XCTUnwrap(try CloudMachineOptions(reply)?.policy, "read as the Mac reads GET /v1/work/policy")
        XCTAssertEqual(policy.defaultLevel, 5)
        XCTAssertEqual(policy.presets.map(\.level), [5, 6])
        XCTAssertEqual(policy.presets.map(\.name), ["Balanced", "Careful"])
        XCTAssertEqual(policy.preset(6)?.asksFirst, ["The plan"])
        XCTAssertEqual(policy.dialDefinitions.map(\.id), ["discovery"])
        let dial = try XCTUnwrap(policy.dialDefinitions.first)
        XCTAssertEqual(dial.label, "Investigation")
        XCTAssertEqual(dial.description, "How much the planner looks first")
        XCTAssertEqual(dial.positions.map(\.label), ["Minimal", "Exhaustive"])
        XCTAssertEqual(dial.position(5)?.description, "Reads everything")

        let preset = try XCTUnwrap(policy.presetDials(6))
        XCTAssertEqual(policy.title(6, preset), "Careful")
        var tuned = preset
        tuned["discovery"] = 5
        XCTAssertEqual(policy.title(6, tuned), "Custom (from Careful)")
        XCTAssertNil(policy.customDials(6, preset), "dials at the preset are not sent")
    }

    func testAPolicyThatIsNotAnObjectLeavesTheOtherOptions() throws {
        let reply = try decode(CloudReply.self, """
            {"command_id":"c3","kind":"machine.options","status":"ok","body":{"tools":["claude"],"models":[],"efforts":{},
             "branches":["main"],"policy":"Balanced"}}
            """)
        let options = try XCTUnwrap(try CloudMachineOptions(reply))
        XCTAssertNil(options.policy)
        XCTAssertEqual(options.tools, ["claude"])
        XCTAssertEqual(options.branches, ["main"])
    }

    func testOnlyAnOkMachineOptionsReplyCarriesOptions() throws {
        let failed = try decode(CloudReply.self, #"{"command_id":"c3","kind":"machine.options","status":"error","error":"no models"}"#)
        XCTAssertNil(try CloudMachineOptions(failed))
        let shipText = try decode(CloudReply.self, #"{"command_id":"c3","kind":"ship.text","status":"ok","body":{"tools":["claude"]}}"#)
        XCTAssertNil(try CloudMachineOptions(shipText))
    }

    func testMachineOptionsThatDoNotFitThrow() throws {
        for body in [#"{"tools":"claude"}"#, #"{"models":[{"name":"No id"}]}"#, #"{"efforts":{"claude":"high"}}"#, #"["main"]"#] {
            let reply = try decode(CloudReply.self, #"{"command_id":"c3","kind":"machine.options","status":"ok","body":\#(body)}"#)
            XCTAssertThrowsError(try CloudMachineOptions(reply), body)
        }
    }

    func testACompareNamesTheClaudeAndGrokErrands() throws {
        let both = try decode(CloudCommand.self, """
            {"id":"c5","kind":"machine","action":"work.compare","args":{"objective":"Speed up"},"status":"done","work_id":"s1,s2"}
            """)
        XCTAssertEqual(both.comparedSessions, CloudComparedSessions(workID: "s1,s2"))
        XCTAssertEqual(both.comparedSessions?.claude, "s1")
        XCTAssertEqual(both.comparedSessions?.grok, "s2")
    }

    func testACompareWhoseGrokCouldNotStartNamesClaudesErrandAlone() throws {
        let claudeOnly = try decode(CloudCommand.self, """
            {"id":"c5","kind":"machine","action":"work.compare","args":{"objective":"Speed up"},"status":"failed",
             "message":"Grok could not start: no grok. The Claude errand started.","work_id":"s1"}
            """)
        XCTAssertEqual(claudeOnly.comparedSessions?.claude, "s1")
        XCTAssertNil(claudeOnly.comparedSessions?.grok)
    }

    func testAWorkIDAloneNamesTheComparedErrands() {
        XCTAssertEqual(CloudComparedSessions(workID: "s1,s2")?.grok, "s2")
        XCTAssertEqual(CloudComparedSessions(workID: "s1")?.claude, "s1")
        XCTAssertNil(CloudComparedSessions(workID: "s1")?.grok)
        XCTAssertNil(CloudComparedSessions(workID: ""))
    }

    func testOnlyAnAnsweredCompareNamesErrands() throws {
        let pending = try decode(CloudCommand.self, #"{"id":"c5","kind":"machine","action":"work.compare","args":{"objective":"x"},"status":"pending"}"#)
        XCTAssertNil(pending.comparedSessions)
        let create = try decode(CloudCommand.self, """
            {"id":"c6","kind":"machine","action":"work.create","args":{"kind":"errand","objective":"x"},"status":"done","work_id":"s1,s2"}
            """)
        XCTAssertNil(create.comparedSessions, "a work.create names its work item, not two errands")
    }

    func testThePhoneTunesEveryDialButCodeReviewAndTestLevel() {
        XCTAssertEqual(WorkDials.tunableIDs, ["discovery", "requirements", "planner_freedom", "plan_detail", "supervision", "consult_rights"])
    }

    func testAReplyIsStrictAboutItsKindAndStatus() {
        for bad in [#"{"kind":"ship.text","status":"ok"}"#, #"{"command_id":"c1","kind":"diff","status":"ok"}"#,
                    #"{"command_id":"c1","kind":"ship.text","status":"maybe"}"#, #"{"command_id":"c1","kind":"ship.text"}"#] {
            XCTAssertThrowsError(try decode(CloudReply.self, bad), bad)
        }
    }

    // MARK: Repos

    func testARepoIsLowercasedOwnerSlashName() throws {
        let repo = try XCTUnwrap(CloudRepo("Acme/App"))
        XCTAssertEqual(repo.slug, "acme/app")
        XCTAssertEqual(repo.owner, "acme")
        XCTAssertEqual(repo.name, "app")
        XCTAssertEqual(CloudRepo("a-b/x.y_z")?.slug, "a-b/x.y_z")
        XCTAssertEqual(CloudRepo("acme/.github")?.slug, "acme/.github")
        for bad in ["", "acme", "acme/", "/app", "acme/app/x", ".acme/app", "acme/.", "acme/..", "ac me/app", "acme/a$b",
                    "acmé/app", "acme/app?x=1", String(repeating: "a", count: 40) + "/app",
                    "acme/" + String(repeating: "a", count: 101)] {
            XCTAssertNil(CloudRepo(bad), bad)
        }
    }

    func testARepoCodesAsItsSlug() throws {
        let encoded = try JSONEncoder().encode([CloudRepo("Acme/App")!])
        XCTAssertEqual(String(decoding: encoded, as: UTF8.self), #"["acme\/app"]"#)
        XCTAssertEqual(try JSONDecoder().decode([CloudRepo].self, from: encoded), [CloudRepo("acme/app")!])
        XCTAssertThrowsError(try decode([CloudRepo].self, #"["not a repo"]"#))
    }
}
