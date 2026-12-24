package work

import (
	"github.com/nickreck/guild/internal/factory"
)

const submitPlanGraphDescription = "Slice the stable plan into pieces and submit the plan graph. Code validates it (it returns every problem at once: fix them all and call again), grades every piece from the rubric facts you answer (code scores them, adds the facts it can see itself such as sensitive paths and how many pieces depend on one, and derives risk and context), routes every piece to a builder model and stores the graph against the current plan version; the owner then sees the estimated cost range and how long it should take when they approve. You never choose grades; you may name a preferred model per piece and a reviewer_model for its reviewer (code applies them only when they fit). Calling it again with a corrected or revised graph replaces the stored one for the same plan version (the same graph is a no-op). Independent pieces must have disjoint scopes and any two pieces that touch the same paths must be ordered by depends_on (in work that spans several projects, only pieces of the same project can overlap). A small change is ONE piece. submit_plan refuses until a graph exists for the plan version."

func strList(desc string) props {
	return props{"type": "array", "items": props{"type": "string"}, "description": desc}
}

func kindNames() []string {
	out := make([]string, len(factory.Kinds))
	for i, k := range factory.Kinds {
		out[i] = string(k)
	}
	return out
}

// factsSchema is the schema of a piece's facts, generated from the grading rubric so the two cannot drift.
func factsSchema(r factory.GradingRubric) props {
	fp := props{}
	var required []string
	for _, c := range r.Categories {
		for _, f := range c.Facts {
			fp[f.ID] = object(props{
				"yes":      tBool(f.Question + "?"),
				"evidence": tStr("What in the repository or the plan shows it. Required when yes is true."),
			}, "yes")
			required = append(required, f.ID)
		}
	}
	return props{"type": "object", "description": "Your answer to every fact of the rubric (yes or no, with evidence for each yes). Code scores them.", "properties": fp, "required": required}
}

// graphSchema is the input schema of the graph argument of submit_plan_graph.
func graphSchema(r factory.GradingRubric, skills []SkillInfo) props {
	pp := props{
		"id":             tStr("A short unique id (a-z, 0-9, dashes) other pieces use in depends_on."),
		"title":          tStr("What the piece delivers, one line."),
		"kind":           tEnum("What kind of work it is.", kindNames()...),
		"repo":           tStr("Optional: the project the piece changes, when the work spans several: the project's name as listed in get_work_state (under repos); empty means the main project. Its scope is relative to that project."),
		"scope":          strList("The paths the piece may touch: path prefixes or globs such as internal/store/** or apps/mac/Sources/Guild/Rail.swift. Pieces of the same project that are not ordered by depends_on must have disjoint scopes."),
		"acceptance":     strList("Criteria a builder can verify itself (a test passes, a command's output, a behaviour). At least one."),
		"depends_on":     strList("Ids of pieces that must be merged before this one starts. Must form a DAG."),
		"facts":          factsSchema(r),
		"review":         strList("Requirements for the reviewer of this piece: what to check beyond the acceptance criteria. Optional."),
		"model":          tEnum("Optional: the builder model you think fits this piece best (haiku for mechanical or small edits, sonnet for ordinary work, opus or fable for hard, subtle or risky work). It is used when none of the owner's routing scripts chose a builder, and then as it is: if that model is not installed or is over budget, or you leave it out and nothing else chooses, the piece waits for the owner. Follow the owner's written rules for choosing models, if there are any.", factory.PlannerModels...),
		"reviewer_model": tEnum("Optional: the model of this piece's reviewer (a cheaper one for simple pieces, a stronger one for subtle or risky ones). It is used when that model is installed and priced; otherwise, and when you leave it out, the built-in reviewer (sonnet, medium effort) is used.", factory.PlannerModels...),
		"rationale":      tStr("One line note for the owner. It never changes a grade."),
	}
	if len(skills) > 0 {
		pp["skills"] = props{"type": "array", "uniqueItems": true, "items": props{"type": "string", "enum": skillIDs(skills)},
			"description": "Ids of the skills this piece's builder needs (and only this piece's builder; its reviewer gets the read-only ones). Optional: leave it out when the piece needs none. A skill that can change things raises the piece's grade and may need the owner's approval of the plan."}
	}
	piece := object(pp, "id", "title", "kind", "scope", "acceptance", "facts")
	return props{"type": "object", "description": "The plan graph.", "properties": props{
		"pieces": props{"type": "array", "minItems": 1, "maxItems": factory.MaxPieces, "items": piece},
	}, "required": []string{"pieces"}}
}
