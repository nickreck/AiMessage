//go:build integration

package work

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

func TestSubmitPlanGraphIsAManagerToolOnly(t *testing.T) {
	if !ToolAllowed(RoleManager, "submit_plan_graph") {
		t.Fatal("the manager submits the graph")
	}
	if ToolAllowed(RoleWorker, "submit_plan_graph") || ToolAllowed("", "submit_plan_graph") {
		t.Fatal("no one else may")
	}
	var spec ToolSpec
	for _, tl := range ToolsFor(RoleManager) {
		if tl.Name == "submit_plan_graph" {
			spec = tl
		}
	}
	if spec.Name == "" || spec.InputSchema["required"] == nil || !strings.Contains(spec.Description, "preferred model") {
		t.Fatalf("%+v", spec)
	}
}

func TestManagerPromptSpellsOutTheRubricAndTheSlicingRules(t *testing.T) {
	p := ManagerPrompt(store.Work{Autonomy: 5}, Resolve(5))
	want := []string{"submit_plan_graph", "When NOT to slice", "a small change is ONE piece", "Disjoint scopes", "depends_on", "\"model\" field", "code routes",
		"submit_plan refuses until a graph exists"}
	for _, c := range factory.Rubric() {
		want = append(want, c.ID)
		for _, f := range c.Facts {
			want = append(want, f.ID, f.Question)
		}
	}
	for _, w := range want {
		if !strings.Contains(p, w) && !strings.Contains(strings.ToLower(p), strings.ToLower(w)) {
			t.Errorf("manager prompt lacks %q", w)
		}
	}
	for _, gone := range []string{"risk_score", "breadth", "holistic grade"} {
		if strings.Contains(p, gone) {
			t.Errorf("the prompt still mentions %q", gone)
		}
	}
}

func TestGraphSchemaFactsAreGeneratedFromTheRubric(t *testing.T) {
	piece := graphSchema(factory.DefaultGrading(), nil)["properties"].(props)["pieces"].(props)["items"].(map[string]any)
	facts := piece["properties"].(props)["facts"].(props)
	fp := facts["properties"].(props)
	required := facts["required"].([]string)
	n := 0
	for _, c := range factory.Rubric() {
		for _, f := range c.Facts {
			n++
			spec, ok := fp[f.ID].(map[string]any)
			if !ok || !strings.Contains(spec["properties"].(props)["yes"].(props)["description"].(string), f.Question) {
				t.Errorf("schema lacks fact %s", f.ID)
			}
		}
	}
	if len(fp) != n || len(required) != n {
		t.Errorf("schema has %d facts (%d required), rubric %d", len(fp), len(required), n)
	}
	for _, old := range []string{"breadth", "ambiguity", "risk_score", "risk", "est_context", "grade"} {
		if _, ok := piece["properties"].(props)[old]; ok {
			t.Errorf("the schema still has %s", old)
		}
	}
}

func TestReviewerModelIsInTheSchemaAndThePrompt(t *testing.T) {
	piece := graphSchema(factory.DefaultGrading(), nil)["properties"].(props)["pieces"].(props)["items"].(map[string]any)
	rm, ok := piece["properties"].(props)["reviewer_model"].(props)
	if !ok || strings.Join(rm["enum"].([]string), ",") != strings.Join(factory.PlannerModels, ",") || !strings.Contains(rm["description"].(string), "built-in reviewer") {
		t.Fatalf("reviewer_model: %+v", piece["properties"].(props)["reviewer_model"])
	}
	for _, r := range piece["required"].([]string) {
		if r == "reviewer_model" {
			t.Fatal("reviewer_model is optional")
		}
	}
	if p := ManagerPrompt(store.Work{Autonomy: 5}, Resolve(5)); !strings.Contains(p, `"reviewer_model"`) {
		t.Fatal("the planner prompt does not mention reviewer_model")
	}
}

// A reviewer_model that is not a planner model is refused with the rest of the graph's problems.
func TestSubmitPlanGraphRejectsAnUnknownReviewerModel(t *testing.T) {
	f := newSvc(t, 5)
	f.Routing = func(store.Work) RoutingEnv { return newTestEnv(factory.Budget{}) }
	f.call(t, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, "")
	args := graphArgs("a", answers(factory.DefaultGrading().FactIDs()), "pkg/a.go")
	args["graph"].(map[string]any)["pieces"].([]any)[0].(map[string]any)["reviewer_model"] = "gpt-9"
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", args, ""); err == nil || !strings.Contains(err.Error(), `reviewer_model "gpt-9" is not one of`) {
		t.Fatalf("%v", err)
	}
	args["graph"].(map[string]any)["pieces"].([]any)[0].(map[string]any)["reviewer_model"] = "haiku"
	f.call(t, "submit_plan_graph", args, "")
	if gv, _ := f.Graph("w1"); gv == nil || len(gv.Pieces) != 1 {
		t.Fatalf("stored: %+v", gv)
	}
}
