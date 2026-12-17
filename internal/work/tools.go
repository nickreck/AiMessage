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
				"context": tStr("What the owner needs to know to answer well: what you found and why you are asking."),
				"class":   classEnum("The decision class this question belongs to, if any."),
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
			Name:        "submit_plan",
			Description: "Declare the current plan execution-ready. Depending on the autonomy policy it is handed off at once or waits for the owner's approval (their decision arrives as a message). Idempotent.",
			InputSchema: object(props{}),
		},
	}
}

// ToolsFor is the tool list of a session role; an unknown role has none.
func ToolsFor(role string) []ToolSpec {
	switch role {
	case RoleManager:
		return ManagerTools()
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
