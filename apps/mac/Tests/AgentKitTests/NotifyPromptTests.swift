import XCTest
@testable import AgentKit

final class NotifyPromptTests: XCTestCase {
    private func perm(tool: String = "Bash", summary: String = "rm -rf build", questions: [JSON] = []) -> ChatPermission {
        ChatPermission(["id": "p1", "tool": tool, "summary": summary, "questions": questions])!
    }

    private func question(_ text: String = "Which database?", options: [String] = ["Postgres", "SQLite"], multi: Bool = false, header: String = "") -> JSON {
        ["question": text, "header": header, "multi_select": multi, "options": options.map { ["label": $0, "description": ""] }]
    }

    private func entry(kind: String, data: JSON = [:], title: String = "", body: String = "", resolved: String = "") -> WorkEntry {
        WorkEntry(["id": 7, "kind": kind, "title": title, "body": body, "resolved_at": resolved, "data": data])!
    }

    // MARK: Chat

    func testChatToolApproval() throws {
        let p = try XCTUnwrap(NotifyPrompt.chat(sessionID: "s1", perm()))
        XCTAssertEqual(p.body, "Bash: rm -rf build")
        XCTAssertEqual(p.actions.map(\.label), ["Allow", "Deny"])
        XCTAssertEqual(p.answer(action: "allow"), .chatAllow(session: "s1", permission: "p1", allow: true))
        XCTAssertEqual(p.answer(action: "deny"), .chatAllow(session: "s1", permission: "p1", allow: false))
        XCTAssertNil(p.answer(action: "reply", text: "x"))
        XCTAssertEqual(p.fixedCategory, "aimessage.chat-approval")
    }

    func testChatSingleQuestionOffersOptionsAndReply() throws {
        let p = try XCTUnwrap(NotifyPrompt.chat(sessionID: "s1", perm(questions: [question()])))
        XCTAssertEqual(p.body, "Which database?")
        XCTAssertEqual(p.actions.map(\.label), ["Postgres", "SQLite", "Reply…"])
        XCTAssertEqual(p.actions.last?.takesText, true)
        XCTAssertEqual(p.answer(action: "opt1"), .chatAnswers(session: "s1", permission: "p1", answers: ["Which database?": "SQLite"]))
        XCTAssertEqual(p.answer(action: "reply", text: "  MySQL "), .chatAnswers(session: "s1", permission: "p1", answers: ["Which database?": "MySQL"]))
        XCTAssertNil(p.answer(action: "reply", text: "   "))
        XCTAssertNil(p.answer(action: "reply"))
        XCTAssertNil(p.answer(action: "opt9"))
        XCTAssertNil(p.fixedCategory)
    }

    func testChatSeveralOrPickManyQuestionsStayPlain() {
        let two = perm(questions: [question("One?"), question("Two?")])
        XCTAssertNil(NotifyPrompt.chat(sessionID: "s1", two))
        XCTAssertEqual(NotifyPrompt.plainBody(two), "One?")
        let multi = perm(questions: [question("Pick some", multi: true)])
        XCTAssertNil(NotifyPrompt.chat(sessionID: "s1", multi))
        XCTAssertEqual(NotifyPrompt.plainBody(multi), "Pick some")
        XCTAssertNil(NotifyPrompt.plainBody(perm()))
    }

    func testChatQuestionWithoutOptionsStaysPlain() {
        XCTAssertNil(NotifyPrompt.chat(sessionID: "s1", perm(questions: [question(options: [])])))
    }

    func testChatOptionsCappedAtFourAndReplyKept() throws {
        let p = try XCTUnwrap(NotifyPrompt.chat(sessionID: "s1", perm(questions: [question(options: ["a", "b", "c", "d", "e", "f"])])))
        XCTAssertEqual(p.actions.map(\.label), ["a", "b", "c", "d", "Reply…"])
        XCTAssertNil(p.answer(action: "opt4"))
    }

    func testLongLabelsAndBodiesAreShortened() throws {
        let long = String(repeating: "word ", count: 80)
        let p = try XCTUnwrap(NotifyPrompt.chat(sessionID: "s1", perm(questions: [question(long, options: [long])])))
        XCTAssertLessThanOrEqual(p.body.count, NotifyPrompt.maxBody)
        XCTAssertLessThanOrEqual(p.actions[0].label.count, 40)
        // The answer still carries the full option.
        guard case .chatAnswers(_, _, let answers) = p.answer(action: "opt0") else { return XCTFail() }
        XCTAssertEqual(answers[long], long)
    }

    // MARK: Jobs

    func testJobQuestionWithOptions() throws {
        let q = entry(kind: "owner_question", data: ["questions": [question("Ship it?", options: ["Yes", "No"], header: "Release")]])
        let p = try XCTUnwrap(NotifyPrompt.work(workID: "w1", q))
        XCTAssertEqual(p.body, "Release: Ship it?")
        XCTAssertEqual(p.actions.map(\.label), ["Yes", "No", "Reply…", "You decide"])
        XCTAssertEqual(p.answer(action: "opt0"), .workAnswer(work: "w1", entry: 7, answers: ["Ship it?": "Yes"], text: "", youDecide: false))
        XCTAssertEqual(p.answer(action: "reply", text: "Later"), .workAnswer(work: "w1", entry: 7, answers: ["Ship it?": "Later"], text: "", youDecide: false))
        XCTAssertEqual(p.answer(action: "decide"), .workAnswer(work: "w1", entry: 7, answers: [:], text: "", youDecide: true))
        XCTAssertNil(p.answer(action: "reply", text: ""))
    }

    func testJobQuestionWithoutOptionsOffersReplyAndYouDecide() throws {
        let q = entry(kind: "owner_question", data: ["kind": "consult", "questions": [question("What now?", options: [])]])
        let p = try XCTUnwrap(NotifyPrompt.work(workID: "w1", q))
        XCTAssertEqual(p.actions.map(\.label), ["Reply…", "You decide"])
        XCTAssertEqual(p.fixedCategory, "aimessage.job-reply")
    }

    func testJobQuestionOfOtherKindsStaysPlain() {
        for kind in ["session_closed", "loop_guard", "piece_failed", "piece_stuck", "merge_conflict", "pr_failed"] {
            let q = entry(kind: "owner_question", data: ["kind": kind, "questions": [question()]])
            XCTAssertNil(NotifyPrompt.work(workID: "w1", q), kind)
            XCTAssertNil(NotifyPrompt.plainBody(q), kind)
        }
    }

    func testJobSeveralQuestionsStayPlainWithFirstText() {
        let q = entry(kind: "owner_question", data: ["questions": [question("First?"), question("Second?")]])
        XCTAssertNil(NotifyPrompt.work(workID: "w1", q))
        XCTAssertEqual(NotifyPrompt.plainBody(q), "First?")
    }

    func testAnsweredQuestionStaysPlain() {
        let q = entry(kind: "owner_question", data: ["questions": [question()]], resolved: "2026-12-19T10:00:00Z")
        XCTAssertNil(NotifyPrompt.work(workID: "w1", q))
    }

    func testPlanApproval() throws {
        let e = entry(kind: "approval_request", data: ["kind": "handoff", "version": 3, "estimate_low_usd": 1.5, "estimate_high_usd": 4.25],
                      title: "Approve plan version 3")
        let p = try XCTUnwrap(NotifyPrompt.work(workID: "w1", e))
        XCTAssertEqual(p.body, "Approve plan version 3 · Estimated cost $1.50–$4.25")
        XCTAssertEqual(p.actions.map(\.label), ["Approve", "Send back…"])
        XCTAssertEqual(p.answer(action: "approve"), .approve(work: "w1", version: 3))
        XCTAssertEqual(p.answer(action: "sendback", text: " too big "), .sendBack(work: "w1", version: 3, reason: "too big"))
        XCTAssertNil(p.answer(action: "sendback", text: "  "))
        XCTAssertNil(p.answer(action: "sendback"))
        XCTAssertEqual(p.fixedCategory, "aimessage.plan-approval")
    }

    func testPlanRevisionUsesChangeNote() throws {
        let e = entry(kind: "approval_request", data: ["kind": "plan_revision", "version": 4], title: "Approve plan version 4",
                      body: "Split the work into two pieces")
        let p = try XCTUnwrap(NotifyPrompt.work(workID: "w1", e))
        XCTAssertEqual(p.body, "Split the work into two pieces")
        XCTAssertEqual(p.answer(action: "approve"), .approve(work: "w1", version: 4))
    }

    func testBudgetApprovalsStayPlain() {
        for data: JSON in [["kind": "budget", "version": 1], ["kind": "budget", "cost_cap": true, "version": 1]] {
            XCTAssertNil(NotifyPrompt.work(workID: "w1", entry(kind: "approval_request", data: data)))
        }
    }

    func testOtherEntriesStayPlain() {
        for kind in ["stalled", "violation", "checkpoint", "progress"] {
            XCTAssertNil(NotifyPrompt.work(workID: "w1", entry(kind: kind)), kind)
        }
    }

    // MARK: Keeping it with the notification

    func testUserInfoRoundTrip() throws {
        let p = try XCTUnwrap(NotifyPrompt.chat(sessionID: "s1", perm(questions: [question()])))
        let back = try XCTUnwrap(NotifyPrompt(userInfo: p.userInfo))
        XCTAssertEqual(back, p)
        XCTAssertNil(NotifyPrompt(userInfo: ["session": "s1"]))
        let plan = try XCTUnwrap(NotifyPrompt.work(workID: "w1", entry(kind: "approval_request", data: ["kind": "handoff", "version": 2])))
        XCTAssertEqual(NotifyPrompt(userInfo: plan.userInfo), plan)
    }
}
