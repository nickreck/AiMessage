package work

import (
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/factory"
	"github.com/nickreck/aimessage/internal/store"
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
	if spec.Name == "" || spec.InputSchema["required"] == nil || !strings.Contains(spec.Description, "never choose models") && !strings.Contains(spec.Description, "You never choose models") {
		t.Fatalf("%+v", spec)
	}
}

func TestManagerPromptSpellsOutTheRubricAndTheSlicingRules(t *testing.T) {
	p := ManagerPrompt(store.Work{Autonomy: 5}, Resolve(5))
	want := []string{"submit_plan_graph", "When NOT to slice", "a small change is ONE piece", "Disjoint scopes", "depends_on", "never choose models", "code routes",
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
