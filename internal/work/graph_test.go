package work

import (
	"strings"
	"testing"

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
	p := ManagerPrompt(store.Work{Autonomy: 3}, Resolve(3))
	for _, want := range []string{
		"submit_plan_graph", "breadth:", "ambiguity:", "risk_score:", "novelty:", "verifiability:", "5 = hard to verify",
		"1 = one function or one file", "5 = it cuts across most of the system", "When NOT to slice", "a small change is ONE piece",
		"Disjoint scopes", "depends_on", "never choose models", "code routes",
	} {
		if !strings.Contains(p, want) && !strings.Contains(strings.ToLower(p), strings.ToLower(want)) {
			t.Errorf("manager prompt lacks %q", want)
		}
	}
}
