package work

import (
	"fmt"
	"strings"

	"github.com/nickreck/aimessage/internal/factory"
)

const submitPlanGraphDescription = "Slice the stable plan into pieces and submit the plan graph. Code validates it (it returns every problem at once: fix them all and call again), grades every piece from the rubric facts you answer (code scores them, adds the facts it can see itself such as sensitive paths and how many pieces depend on one, and derives risk and context), routes every piece to a builder model and stores the graph against the current plan version; the owner then sees the estimated cost range when they approve. You never choose models or grades. Calling it again with a corrected or revised graph replaces the stored one for the same plan version (the same graph is a no-op). Independent pieces must have disjoint scopes and any two pieces that touch the same paths must be ordered by depends_on. A small change is ONE piece. submit_plan refuses until a graph exists for the plan version."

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

// factsSchema is the schema of a piece's facts, generated from the rubric so the two cannot drift.
func factsSchema() props {
	fp := props{}
	var required []string
	for _, c := range factory.Rubric() {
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
func graphSchema() props {
	piece := object(props{
		"id":         tStr("A short unique id (a-z, 0-9, dashes) other pieces use in depends_on."),
		"title":      tStr("What the piece delivers, one line."),
		"kind":       tEnum("What kind of work it is.", kindNames()...),
		"scope":      strList("The paths the piece may touch: path prefixes or globs such as internal/store/** or apps/mac/Sources/AiMessage/Rail.swift. Pieces that are not ordered by depends_on must have disjoint scopes."),
		"acceptance": strList("Criteria a builder can verify itself (a test passes, a command's output, a behaviour). At least one."),
		"depends_on": strList("Ids of pieces that must be merged before this one starts. Must form a DAG."),
		"facts":      factsSchema(),
		"review":     strList("Requirements for the reviewer of this piece: what to check beyond the acceptance criteria. Optional."),
		"rationale":  tStr("One line note for the owner. It never changes a grade."),
	}, "id", "title", "kind", "scope", "acceptance", "facts")
	return props{"type": "object", "description": "The plan graph.", "properties": props{
		"pieces": props{"type": "array", "minItems": 1, "maxItems": factory.MaxPieces, "items": piece},
	}, "required": []string{"pieces"}}
}

// RubricText defines the rubric for the planner's prompt. It is generated from factory.Rubric(),
// as the tool schema is, so neither can drift from the rubric code grades with.
var RubricText = rubricText()

func rubricText() string {
	var b strings.Builder
	b.WriteString("Answer every fact below for every piece: yes or no, and for every yes the evidence (what in the repository or the plan shows it). Code turns your answers into scores, adds the facts it can see itself (how many files and areas the scope covers, how many pieces depend on this one, sensitive paths) and derives risk and context. You give no scores, no risk, no context and no grade. Answer honestly: a yes you cannot back with evidence is a no. A true fact raises its category to the level shown; a category with no true fact scores 1.\n")
	for _, c := range factory.Rubric() {
		fmt.Fprintf(&b, "\n%s (%s):\n", c.ID, c.Summary)
		for _, f := range c.Facts {
			fmt.Fprintf(&b, "- %s (level %d): %s\n", f.ID, f.Level, f.Question)
		}
	}
	b.WriteString("\nAlso give each piece a kind (ui, backend, refactor, test, docs, investigation, infra, other), and optionally review: requirements for the reviewer of that piece.")
	return b.String()
}
