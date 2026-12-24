package work

import (
	"fmt"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// ToolSpec is one MCP tool of the work server.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type props = map[string]any

func tStr(desc string) props  { return props{"type": "string", "description": desc} }
func tBool(desc string) props { return props{"type": "boolean", "description": desc} }
func tEnum(desc string, vals ...string) props {
	return props{"type": "string", "description": desc, "enum": vals}
}

func object(p props, required ...string) map[string]any {
	out := map[string]any{"type": "object", "properties": p}
	if len(required) > 0 {
		out["required"] = required
	}
	return out
}

func classEnum(desc string) props {
	names := make([]string, len(Classes))
	for i, c := range Classes {
		names[i] = string(c)
	}
	return tEnum(desc, names...)
}

func classEnumOrNone(desc string) props {
	names := []string{ClassNone}
	for _, c := range Classes {
		names = append(names, string(c))
	}
	return tEnum(desc, names...)
}

// ManagerTools are the tools a work item's manager has under the shipped rubrics.
func ManagerTools() []ToolSpec { return ManagerToolsFor(factory.DefaultRubrics()) }

// ManagerToolsFor are the tools of a manager whose work item uses these rubrics: the schema of
// submit_plan_graph lists the facts of its grading rubric.
func ManagerToolsFor(r factory.Rubrics) []ToolSpec { return ManagerToolsWith(r, nil) }

// ManagerToolsWith is ManagerToolsFor for a work item whose project may use these skills: a piece of
// the graph may list their ids.
func ManagerToolsWith(r factory.Rubrics, skills []SkillInfo) []ToolSpec {
	return []ToolSpec{
		{
			Name:        "get_work_state",
			Description: "The current state of this work item: objective, shape, phase, the autonomy policy in force, the current plan, a proposed plan if one waits for the owner, the items waiting on the owner and the latest ledger entries. Call it after a pause, a restart or whenever you are unsure what is current.",
			InputSchema: object(props{}),
		},
		{
			Name:        "related_work",
			Description: "Lists the other open commissions and running errands in the same repo: what each is for, its phase, an excerpt of its plan, its declared scopes and the files it changed (committed or not), and where they overlap this work item. It also lists linked work (builds on, built on by, related to), including finished items, with their objective, status, pull request and plan excerpt. Call it while planning, again before submit_plan_graph, and before accept_piece and complete_work. Read-only.",
			InputSchema: object(props{}),
		},
		{
			Name:        "post_checkpoint",
			Description: "Tell the owner something worth their attention: a finding, hypothesis, risk or alternative, or record a decision. Not for narrating tool use. With kind \"decision\" (or \"direction\", for challenging the owner's solution) the result is \"proceed\" or \"ask\" according to the autonomy policy for the class: on \"ask\" the decision is put to the owner as a question and you must not act on it until the answer arrives. kind \"shape\" records what kind of objective this is (title: solution, outcome, experiment or exploratory).",
			InputSchema: object(props{
				"kind":      tEnum("What this is.", checkpointKinds...),
				"class":     classEnum("Decision class, for kind decision or direction. Defaults to approach (scope for direction)."),
				"title":     tStr("One line: what the owner should take from this."),
				"body":      tStr("The detail and the evidence."),
				"important": tBool("For a decision: mark it important, which some autonomy levels treat as needing the owner."),
			}, "kind", "title", "body"),
		},
		{
			Name:        "ask_owner",
			Description: "Ask the owner one or more questions. It records an open question and returns at once; the answer arrives later as a message that names the question's id. Keep working on what does not depend on it, or end your turn. Ask only what the code cannot answer.",
			InputSchema: object(props{
				"questions": props{"type": "array", "description": "The questions, each a string or an object.", "items": props{"anyOf": []any{
					props{"type": "string"},
					props{"type": "object", "properties": props{
						"question":     tStr("The question."),
						"header":       tStr("A short label."),
						"multi_select": tBool("Whether several options may be picked."),
						"options": props{"type": "array", "items": props{"type": "object", "properties": props{
							"label": tStr("The choice."), "description": tStr("What it means."),
						}, "required": []string{"label"}}},
					}, "required": []string{"question"}},
				}}},
				"context":    tStr("What the owner needs to know to answer well: what you found and why you are asking."),
				"class":      classEnum("The decision class this question belongs to, if any."),
				"consult_id": props{"type": "integer", "description": "When you are putting a worker's consult to the owner because it is beyond your authority: that consult's id."},
			}, "questions", "context"),
		},
		{
			Name:        "request_errand",
			Description: "Ask the owner to start an errand: one agent, working at once on its own, for side work that is not part of this plan (an unrelated bug you found, a cleanup, a question to look into). Nothing starts until the owner approves; this returns at once and their decision arrives later as a message. Never use it for this plan's own pieces.",
			InputSchema: object(props{
				"prompt": tStr("What the errand's agent is asked to do, with the context it needs: it has not seen this commission."),
				"reason": tStr("Why it is worth doing now and why it is not a piece of this plan, in plain words for the owner."),
				"title":  tStr("A short name for the errand."),
			}, "prompt", "reason"),
		},
		{
			Name:        "reply_owner",
			Description: "Answer a message the owner sent you in the chat, like a chat message: short and plain. It reaches only the owner. It changes nothing else: a change to what is being built still goes through update_plan, a decision through post_checkpoint and a question for the owner through ask_owner.",
			InputSchema: object(props{
				"text":     tStr("Your answer."),
				"reply_to": props{"type": "integer", "description": "The ledger id (the number after \"ledger #\") of the owner's message you answer."},
			}, "text"),
		},
		{
			Name:        "update_plan",
			Description: "Write the plan: the whole plan as free-form text for another AI agent, not a diff. Every call is a new version; the same text as the latest version is not. Before handoff a revision is simply the new current plan. After handoff, a revision whose class the policy makes the owner approve is only proposed until they do. While the pull request is open a revision is the current plan but changes nothing until submit_plan starts a tweak round.",
			InputSchema: object(props{
				"body":         tStr("The whole plan."),
				"change_note":  tStr("What changed since the previous version and why, in a sentence or two."),
				"change_class": classEnum("What kind of change this is (plan_revision unless it changes scope or approach)."),
			}, "body", "change_note"),
		},
		{
			Name:        "submit_plan_graph",
			Description: submitPlanGraphDescription,
			InputSchema: object(props{"graph": graphSchema(r.Grading, skills)}, "graph"),
		},
		{
			Name:        "submit_plan",
			Description: "Declare the current plan execution-ready. Depending on the autonomy policy it is handed off at once or waits for the owner's approval (their decision arrives as a message). While the pull request is open it starts a tweak round: builders make the graph's new pieces on the pull request's branch. Idempotent.",
			InputSchema: object(props{}),
		},
	}
}

// SupervisionTools are the manager's tools for running the worker under the shipped rubrics.
func SupervisionTools() []ToolSpec { return SupervisionToolsFor(factory.DefaultRubrics()) }

// answerWorkerSchema is the schema of answer_worker, generated from the question rubric.
func answerWorkerSchema(q factory.QuestionRubric) map[string]any {
	fp := props{}
	for _, f := range q.Facts {
		fp[f.ID] = tBool(f.Question)
	}
	return object(props{
		"consult_id": props{"type": "integer", "description": "The consult's id."},
		"answer":     tStr("The answer: a decision and what the worker should do."),
		"class":      classEnumOrNone("The decision class the question falls under, or none for a pure fact lookup with no decision in it."),
		"facts":      object(fp, q.FactIDs()...),
	}, "consult_id", "answer", "class", "facts")
}

func answerWorkerDescription(q factory.QuestionRubric) string {
	return "Answer one of the worker's consults. This is the only way the answer reaches the worker: chat text does not. consult_id is the id in the consult message. " +
		fmt.Sprintf("State honestly what kind of question it is: class (the decision class, or none for a pure fact lookup with no decision in it) and %d yes/no facts (%s). The daemon, not you, decides from them and from the autonomy policy whether the owner must be asked. ", len(q.Facts), questionFactsText(q)) +
		questionRulesText(q) + " " +
		"When the policy says ask, your answer is NOT delivered: it is held as your recommendation, a question goes to the owner, and you get {status: held}. When the owner has answered you are told; call answer_worker again for the same consult and it is delivered. Calling again before that changes nothing."
}

// SupervisionToolsFor are the manager's tools for running the worker, under the rubrics of its
// work item: answer_worker asks for the facts of its question rubric.
func SupervisionToolsFor(r factory.Rubrics) []ToolSpec {
	return []ToolSpec{
		{
			Name:        "answer_worker",
			Description: answerWorkerDescription(r.Question),
			InputSchema: answerWorkerSchema(r.Question),
		},
		{
			Name:        "instruct_worker",
			Description: "Send the worker instructions: what to do next after it went idle, or exactly what is missing after you verified its report. Sending it back after it reported done returns the work to implementing. For a piece, after a review: the SAME builder session picks up the fixes you agree with (never a new builder) and works on until it reports done again, which starts the next review round.",
			InputSchema: object(props{"message": tStr("The instructions."), "piece": tStr("When the work is built by several builders: the id of the piece whose builder you are instructing. Required then.")}, "message"),
		},
		{
			Name:        "accept_piece",
			Description: "Accept a piece after its independent review (only when work is built by pieces). It is refused until the reviewer has reported on the piece's current round. The daemon then merges the piece's branch into the integration branch; if that conflicts, the builder is told to resolve it. When the review asked for changes you may still accept, but only with waive: your reason, which is recorded and shown to the owner. If the piece is not right, use instruct_worker(piece, message) instead: a piece sent back as many times as work_review_rounds allows moves to a stronger builder.",
			InputSchema: object(props{"piece": tStr("The piece's id."), "note": tStr("What you verified and how. Required when the review lists required items the reviewer could not check: say how you covered them (it may say you rely on the builder's reported output)."), "waive": tStr("Required when the latest review asked for changes: why you accept the piece anyway.")}, "piece"),
		},
		{
			Name:        "message_reviewer",
			Description: "Send a message to the reviewer of a piece, or of the whole change, while its review is open: a clarification, a check you want it to make, or a nudge when it went quiet. Use instruct_worker for builders. If the reviewer is stuck or gone, use manage_session.",
			InputSchema: object(props{"message": tStr("What the reviewer should know or do."), "piece": tStr("The piece whose reviewer you are messaging."), "integration": props{"type": "boolean", "description": "true for the reviewer of the whole integrated change (instead of piece)."}}, "message"),
		},
		{
			Name: "manage_session",
			Description: "Take charge of a builder or reviewer you started when it does not work: it is stuck, gone, going in circles or on the wrong model. restart relaunches the same session on a fresh conversation built from the plan and the ledger. replace closes it (a builder's uncommitted work is saved on its branch) and starts a new one that continues on the same branch or the same open review; model and effort choose the new session. " +
				"When the owner's policy asks first, the call returns {status: held} and puts a question to them; when they say go ahead, call it again with the same arguments. Otherwise it is queued and the daemon tells you the result as a message.",
			InputSchema: object(props{
				"action":      tEnum("restart or replace.", actionRestart, actionReplace),
				"role":        tEnum("Whose session: the builder of a piece, or its reviewer.", "builder", "reviewer"),
				"piece":       tStr("The piece the session serves."),
				"integration": props{"type": "boolean", "description": "true with role reviewer for the reviewer of the whole integrated change (instead of piece)."},
				"reason":      tStr("What is wrong. The owner reads it."),
				"model":       tStr("replace only: the model of the new session."),
				"effort":      tStr("replace only: its effort; with model."),
			}, "action", "role", "reason"),
		},
		{
			Name:        "retry_piece",
			Description: "Run a piece that failed or is blocked again: a new builder starts on its branch, and its review rounds keep counting. model and effort choose it. The same asking rules as manage_session apply. Dropping a piece (skip) is the owner's, not yours.",
			InputSchema: object(props{"piece": tStr("The failed or blocked piece."), "reason": tStr("Why it should run again. The owner reads it."), "model": tStr("Optional: the model of the new builder."), "effort": tStr("Optional: its effort; with model.")}, "piece", "reason"),
		},
		{
			Name:        "refresh_workspace",
			Description: "Check the worker's branch tip (or ref, a commit or branch) out into your own scratch folder, detached and clean, so you can run its tests and builds against its committed work. The daemon does it; you never run git checkout. Uncommitted changes in the worker's tree are not included: read those with read-only git in its worktree. Refused while the tripwire has an unreported change in your folder.",
			InputSchema: object(props{"ref": tStr("A commit or branch to check out instead of the worker's branch tip."), "piece": tStr("When the work is built by pieces: a piece id, to check out that piece's branch. With no ref and no piece the INTEGRATION branch is checked out: use that to verify the integrated result."), "repo": tStr("Optional, when the work spans several projects: the project whose scratch folder to refresh (get_work_state lists them under repos). Leave it out for the main project; with piece, the piece's project is used.")}),
		},
		{
			Name:        "complete_work",
			Description: "Declare the work done after you verified it against the plan's acceptance criteria. Your report goes to the owner and into ONE draft pull request the daemon opens for the whole request (after a tweak round: the branch is pushed to that same pull request and its description rewritten from your report); the builders are closed. You stay open until the pull request is merged or closed: you are told about its CI, Mend runs, comments and merge, and you answer the owner. When the work was built by two or more pieces it is refused until the whole integrated change has been reviewed; if that review asked for changes you must give waive.",
			InputSchema: object(props{"report": tStr("What was done, how you verified it, what the owner should know or decide next."), "waive": tStr("Required when the review of the whole change asked for changes: why you complete the work anyway."), "unverified_note": tStr("Required when the review of the whole change lists required items the reviewer could not check: how you covered them."), "type": tEnum("What this request turned out to be, judged from what was actually delivered, not from how it was asked: feature (new capability people can use), fix (something broken now works), improvement (existing behaviour made better, faster or clearer), maintenance (refactoring, tests, docs, dependencies, infrastructure with no change in behaviour), investigation (the deliverable is findings, not a change).", store.WorkTypeKeys...), "type_reason": tStr("Optional: one line on why you chose that type."), "labels": strList("Optional: the labels for the pull request, chosen by the repository's own rules (CLAUDE.md, CONTRIBUTING, its workflows). Leave it out when the repository has no such rules.")}, "report", "type"),
		},
	}
}

// WorkerTools are the tools a work item's worker has. It has nothing that reaches the owner.
func WorkerTools() []ToolSpec {
	return []ToolSpec{
		{
			Name:        "get_plan",
			Description: "The current plan, as the manager last wrote it. Call it after a context compaction and whenever a message says the plan changed.",
			InputSchema: object(props{}),
		},
		{
			Name:        "consult_manager",
			Description: "Ask the manager when something is ambiguous, an assumption of the plan is wrong, the plan has a gap, you see an improvement, you are blocked, or you want to change the approach. Say what you found and what you would do. It waits about 100 seconds for the answer; if it returns \"pending\", carry on with work that does not depend on it, or end your turn: the answer arrives as a message. Never ask the owner: you cannot.",
			InputSchema: object(props{
				"kind":     tEnum("What this is about.", ConsultKinds...),
				"question": tStr("The question or proposal."),
				"context":  tStr("What you found, with paths and names, and what you would do."),
			}, "kind", "question"),
		},
		{
			Name:        "report_progress",
			Description: "Tell the manager a real milestone was reached. Not for narrating what you are doing.",
			InputSchema: object(props{"milestone": tStr("The milestone."), "summary": tStr("What it means for the plan.")}, "milestone"),
		},
		{
			Name:        "report_done",
			Description: "Report the work done. Only when the acceptance criteria hold and the tests pass. The manager verifies it and either sends you back with instructions or completes the work.",
			InputSchema: object(props{
				"summary":      tStr("What you changed, and anything you did differently from the plan and why."),
				"verification": tStr("The commands you ran and what they showed."),
			}, "summary"),
		},
	}
}

// ReviewerTools are the tools of a reviewer session: it reads the plan and what it must check,
// can ask the planner, and reports its review. It has nothing that reaches the owner or a builder.
func ReviewerTools() []ToolSpec {
	finding := object(props{
		"severity":    tEnum("blocker: the change is wrong or unsafe; major: it must change before it is merged; minor: worth a note.", "blocker", "major", "minor"),
		"file":        tStr("The file the finding is about."),
		"line":        props{"type": "integer", "description": "The line, when there is one."},
		"requirement": tStr("The id of the review item or planner requirement (for example acceptance_met or req-1) this finding belongs to."),
		"what":        tStr("What is wrong, specifically."),
		"fix":         tStr("What would fix it."),
	}, "severity", "what")
	item := object(props{
		"id":       tStr("The id of the item."),
		"result":   tEnum("pass, fail, unverified (you could not check it, for example the read-only guard refused the command; allowed for any item) or na (not allowed for a required item).", "pass", "fail", "unverified", "na"),
		"evidence": tStr("The command you ran and what it showed, or the code you read."),
	}, "id", "result", "evidence")
	return []ToolSpec{
		{
			Name:        "get_plan",
			Description: "The plan, the piece you review (or the whole change), the review items you must answer with the planner's requirements for the piece, and the findings of earlier rounds. Call it after a context compaction and when a message says the plan changed.",
			InputSchema: object(props{}),
		},
		{
			Name:        "consult_manager",
			Description: "Ask the planner when the plan or the acceptance criteria are unclear and the code cannot tell you. It waits about 100 seconds for the answer; if it returns \"pending\", carry on with the checks that do not depend on it, or end your turn: the answer arrives as a message. You cannot ask the owner or the builder.",
			InputSchema: object(props{
				"kind":     tEnum("What this is about.", ConsultKinds...),
				"question": tStr("The question."),
				"context":  tStr("What you found, with paths and names."),
			}, "kind", "question"),
		},
		{
			Name: "submit_review",
			Description: "Report your review. Give a result (pass, fail, unverified or na) with evidence for EVERY item and requirement of the review, and a finding for everything wrong. Code computes the verdict from them: a failed required item, or any blocker or major finding, asks for changes; unverified does not, but the planner is told. " +
				"An incomplete review is refused with every problem listed: fix them all and call again.",
			InputSchema: object(props{
				"items":    props{"type": "array", "items": item, "description": "One entry per item and per planner requirement (req-1, req-2, ...) of this review."},
				"findings": props{"type": "array", "items": finding, "description": "Everything you found wrong or worth noting. Empty when there is nothing."},
				"summary":  tStr("Two or three sentences for the planner: what you checked and what you conclude."),
			}, "items", "summary"),
		},
	}
}

// ToolsFor is the tool list of a session role under the shipped rubrics; an unknown role has none.
func ToolsFor(role string) []ToolSpec { return ToolsForRubrics(role, factory.DefaultRubrics()) }

// ToolsForRubrics is the tool list of a session role whose work item uses these rubrics.
func ToolsForRubrics(role string, r factory.Rubrics) []ToolSpec { return ToolsForWork(role, r, nil) }

// ToolsForWork is ToolsForRubrics for a work item whose project may use these skills.
func ToolsForWork(role string, r factory.Rubrics, skills []SkillInfo) []ToolSpec {
	switch role {
	case RoleManager:
		return append(ManagerToolsWith(r, skills), SupervisionToolsFor(r)...)
	case RoleWorker:
		return WorkerTools()
	case RoleReviewer:
		return ReviewerTools()
	}
	return nil
}

// ToolAllowed reports whether the role may call the tool.
func ToolAllowed(role, name string) bool {
	for _, t := range ToolsFor(role) {
		if t.Name == name {
			return true
		}
	}
	return false
}

// Instructions are what the work MCP server tells a session on initialize.
const Instructions = "Tools of the guild work item you belong to. Anything that must reach the owner or the plan goes through these tools, not through chat text."
