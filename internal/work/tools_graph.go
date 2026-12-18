package work

import "github.com/nickreck/aimessage/internal/factory"

const submitPlanGraphDescription = "Slice the stable plan into pieces and submit the plan graph. Code validates it (it returns every problem at once: fix them all and call again), grades every piece from your sub-scores, routes every piece to a builder model and stores the graph against the current plan version; the owner then sees the estimated cost range when they approve. You never choose models. Calling it again with a corrected or revised graph replaces the stored one for the same plan version (the same graph is a no-op). Independent pieces must have disjoint scopes and any two pieces that touch the same paths must be ordered by depends_on. A small change is ONE piece."

func intScore(desc string) props {
	return props{"type": "integer", "minimum": 1, "maximum": 5, "description": desc}
}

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

// graphSchema is the input schema of the graph argument of submit_plan_graph.
func graphSchema() props {
	piece := object(props{
		"id":            tStr("A short unique id (a-z, 0-9, dashes) other pieces use in depends_on."),
		"title":         tStr("What the piece delivers, one line."),
		"kind":          tEnum("What kind of work it is.", kindNames()...),
		"scope":         strList("The paths the piece may touch: path prefixes or globs such as internal/store/** or apps/mac/Sources/AiMessage/Rail.swift. Pieces that are not ordered by depends_on must have disjoint scopes."),
		"acceptance":    strList("Criteria a builder can verify itself (a test passes, a command's output, a behaviour). At least one."),
		"depends_on":    strList("Ids of pieces that must be merged before this one starts. Must form a DAG."),
		"risk":          tEnum("How much damage a mistake here could do.", "low", "medium", "high"),
		"est_context":   tEnum("How much the builder must read to do it.", "small", "medium", "large"),
		"breadth":       intScore("1 one file or function, 5 many packages or layers."),
		"ambiguity":     intScore("1 fully specified, 5 open design questions remain."),
		"risk_score":    intScore("1 trivially reversible, 5 touches data, security, concurrency or public contracts."),
		"novelty":       intScore("1 copies an existing pattern, 5 a new design with no precedent in the repository."),
		"verifiability": intScore("1 an existing automated check proves it, 5 hard to verify (needs judgement or manual checking)."),
		"grade":         intScore("Your own holistic grade for the piece. It can only raise the computed grade, never lower it. Optional."),
		"rationale":     tStr("One line: why these scores."),
	}, "id", "title", "kind", "scope", "acceptance", "risk", "est_context", "breadth", "ambiguity", "risk_score", "novelty", "verifiability")
	return props{"type": "object", "description": "The plan graph.", "properties": props{
		"pieces": props{"type": "array", "minItems": 1, "maxItems": factory.MaxPieces, "items": piece},
	}, "required": []string{"pieces"}}
}

// RubricText defines the five sub-scores exactly, for the planner's prompt.
const RubricText = `Score every piece 1 to 5 on five sub-scores. A higher score always means harder or riskier; for verifiability, 5 means hard to verify.

- breadth: how much of the system the piece touches. 1 = one function or one file. 2 = a few files of one package. 3 = several packages or one vertical slice. 4 = many packages or several layers (store, API, UI). 5 = it cuts across most of the system.
- ambiguity: how much is still undecided. 1 = fully specified: you could give the builder the exact edits. 2 = clear goal, a few small choices. 3 = the approach is clear but details need judgement. 4 = real design choices remain. 5 = the goal itself is unclear or contested.
- risk_score: the cost of getting it wrong. 1 = trivially reversible, nothing depends on it. 2 = isolated behaviour with tests around it. 3 = shared behaviour many callers rely on. 4 = persistent data, concurrency, performance or a public contract. 5 = security, data loss, billing or something that cannot be rolled back.
- novelty: how much precedent the repository has. 1 = copy an existing pattern almost exactly. 2 = a variation of an existing pattern. 3 = combines existing patterns in a new way. 4 = a new mechanism the repository does not have. 5 = a new design with no precedent in the repository or its dependencies.
- verifiability: how hard it is to prove the piece is right. 1 = an existing automated check proves it. 2 = a new automated test is straightforward. 3 = needs a test harness, fixtures or several scenarios. 4 = needs integration with real processes, timing or the network. 5 = hard to verify: only judgement or manual checking can tell.

Also give each piece a kind (ui, backend, refactor, test, docs, investigation, infra, other), a risk (low, medium, high), and est_context (small, medium, large: how much a builder must read). Optionally give your own holistic grade 1 to 5: it can only raise the piece's grade, never lower it.`
