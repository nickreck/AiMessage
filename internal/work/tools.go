package work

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

// ManagerTools are the tools a work item's manager has.
func ManagerTools() []ToolSpec {
	return []ToolSpec{
		{
			Name:        "get_work_state",
			Description: "The current state of this work item: objective, shape, phase, the autonomy policy in force, the current plan, a proposed plan if one waits for the owner, the items waiting on the owner and the latest ledger entries. Call it after a pause, a restart or whenever you are unsure what is current.",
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
			Name:        "update_plan",
			Description: "Write the plan: the whole plan as free-form text for another AI agent, not a diff. Every call is a new version; the same text as the latest version is not. Before handoff a revision is simply the new current plan. After handoff, a revision whose class the policy makes the owner approve is only proposed until they do.",
			InputSchema: object(props{
				"body":         tStr("The whole plan."),
				"change_note":  tStr("What changed since the previous version and why, in a sentence or two."),
				"change_class": classEnum("What kind of change this is (plan_revision unless it changes scope or approach)."),
			}, "body", "change_note"),
		},
		{
			Name:        "submit_plan_graph",
			Description: submitPlanGraphDescription,
			InputSchema: object(props{"graph": graphSchema()}, "graph"),
		},
		{
			Name:        "submit_plan",
			Description: "Declare the current plan execution-ready. Depending on the autonomy policy it is handed off at once or waits for the owner's approval (their decision arrives as a message). Idempotent.",
			InputSchema: object(props{}),
		},
	}
}

// SupervisionTools are the manager's tools for running the worker.
func SupervisionTools() []ToolSpec {
	return []ToolSpec{
		{
			Name: "answer_worker",
			Description: "Answer one of the worker's consults. This is the only way the answer reaches the worker: chat text does not. consult_id is the id in the consult message. " +
				"State honestly what kind of question it is: class (the decision class, or none for a pure fact lookup with no decision in it) and five yes/no facts. The daemon, not you, decides from them and from the autonomy policy whether the owner must be asked: " +
				"irreversible_or_external or security_relevant force class risky, changes_acceptance_or_scope forces scope, any true fact makes it important. " +
				"When the policy says ask, your answer is NOT delivered: it is held as your recommendation, a question goes to the owner, and you get {status: held}. When the owner has answered you are told; call answer_worker again for the same consult and it is delivered. Calling again before that changes nothing.",
			InputSchema: object(props{
				"consult_id": props{"type": "integer", "description": "The consult's id."},
				"answer":     tStr("The answer: a decision and what the worker should do."),
				"class":      classEnumOrNone("The decision class the question falls under, or none for a pure fact lookup with no decision in it."),
				"facts": object(props{
					"changes_acceptance_or_scope": tBool("The answer changes the acceptance criteria or the scope of the work."),
					"irreversible_or_external":    tBool("The answer commits to something that cannot be undone or that reaches outside the repository."),
					"security_relevant":           tBool("The answer touches security, secrets, permissions or sandbox limits."),
					"adds_cost":                   tBool("The answer adds meaningful cost (money, time, or a larger change)."),
					"owner_preference_only":       tBool("The answer is a matter of the owner's taste, not of fact or engineering."),
				}, AnswerFacts...),
			}, "consult_id", "answer", "class", "facts"),
		},
		{
			Name:        "instruct_worker",
			Description: "Send the worker instructions: what to do next after it went idle, or exactly what is missing after you verified its report. Sending it back after it reported done returns the work to implementing.",
			InputSchema: object(props{"message": tStr("The instructions."), "piece": tStr("When the work is built by several builders: the id of the piece whose builder you are instructing. Required then.")}, "message"),
		},
		{
			Name:        "accept_piece",
			Description: "Accept a piece after you verified it against ITS acceptance criteria (only when work is built by pieces). The daemon then merges the piece's branch into the integration branch; if that conflicts, the builder is told to resolve it. If the piece is not right, use instruct_worker(piece, message) instead: a piece sent back twice moves to a stronger builder.",
			InputSchema: object(props{"piece": tStr("The piece's id."), "note": tStr("What you verified and how.")}, "piece"),
		},
		{
			Name:        "refresh_workspace",
			Description: "Check the worker's branch tip (or ref, a commit or branch) out into your own scratch folder, detached and clean, so you can run its tests and builds against its committed work. The daemon does it; you never run git checkout. Uncommitted changes in the worker's tree are not included: read those with read-only git in its worktree. Refused while the tripwire has an unreported change in your folder.",
			InputSchema: object(props{"ref": tStr("A commit or branch to check out instead of the worker's branch tip."), "piece": tStr("When the work is built by pieces: a piece id, to check out that piece's branch. With no ref and no piece the INTEGRATION branch is checked out: use that to verify the integrated result.")}),
		},
		{
			Name:        "complete_work",
			Description: "Declare the work done after you verified it against the plan's acceptance criteria. Your report goes to the owner; both sessions are closed and the worker's branch is left for the owner to review and merge.",
			InputSchema: object(props{"report": tStr("What was done, how you verified it, what the owner should know or decide next.")}, "report"),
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

// ToolsFor is the tool list of a session role; an unknown role has none.
func ToolsFor(role string) []ToolSpec {
	switch role {
	case RoleManager:
		return append(ManagerTools(), SupervisionTools()...)
	case RoleWorker:
		return WorkerTools()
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
const Instructions = "Tools of the aimessage work item you belong to. Anything that must reach the owner or the plan goes through these tools, not through chat text."
