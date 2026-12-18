package config

import (
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/factory"
)

func TestRoutingConfigDefaultsAndOverrides(t *testing.T) {
	var c Config
	if got := c.RoutingConfig(); len(got.Table) != 5 || got.Weights != factory.DefaultWeights() || len(got.Estimates.Grade) != 5 {
		t.Fatalf("defaults: %+v", got)
	}
	if err := SetKey(&c, "work_routing", `{"1":[{"model":"sonnet","effort":"low"}],"2":[{"model":"haiku"}],"3":[{"model":"haiku"}],"4":[{"model":"opus"}],"5":[{"model":"opus"}]}`); err != nil {
		t.Fatal(err)
	}
	if err := SetKey(&c, "work_routing_weights", `{"breadth":1,"ambiguity":0,"risk_score":0,"novelty":0,"verifiability":0}`); err != nil {
		t.Fatal(err)
	}
	got := c.RoutingConfig()
	if got.Table[1][0].Model != "sonnet" || got.Weights.Breadth != 1 || got.Weights.Ambiguity != 0 {
		t.Fatalf("overrides: %+v", got)
	}
	if v, _ := GetKey(c, "work_routing_weights"); !strings.Contains(v, `"breadth":1`) {
		t.Fatalf("%s", v)
	}
	// null clears an override.
	if err := SetKey(&c, "work_routing", "null"); err != nil || c.WorkRouting != nil {
		t.Fatalf("%v %v", err, c.WorkRouting)
	}
}

func TestRoutingSettingsAreValidated(t *testing.T) {
	var c Config
	for key, value := range map[string]string{
		"work_routing":         `{"1":[{"model":"no-such-model"}]}`,
		"work_routing_weights": `{"breadth":-1}`,
		"work_token_estimates": `{"grade":{"1":{"input":1,"output":1,"requests":1}}}`,
		"work_planner_effort":  "extreme",
	} {
		if err := SetKey(&c, key, value); err == nil {
			t.Errorf("%s = %s must be rejected", key, value)
		}
	}
	if err := SetKey(&c, "work_routing", `{"7":[{"model":"haiku"}]}`); err == nil || !strings.Contains(err.Error(), "tier 7") {
		t.Fatalf("an unknown tier: %v", err)
	}
}

func TestPlannerSettingsFallBackToTheManagerSettings(t *testing.T) {
	c := Config{WorkManagerModel: "haiku", WorkManagerEffort: "low"}
	if c.PlannerModel() != "haiku" || c.PlannerEffort() != "low" {
		t.Fatalf("%q %q", c.PlannerModel(), c.PlannerEffort())
	}
	c.WorkPlannerModel, c.WorkPlannerEffort = "opus", "high"
	if c.PlannerModel() != "opus" || c.PlannerEffort() != "high" {
		t.Fatalf("%q %q", c.PlannerModel(), c.PlannerEffort())
	}
}
