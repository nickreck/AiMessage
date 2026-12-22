package config

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
)

func TestRoutingConfigDefaultsAndOverrides(t *testing.T) {
	var c Config
	if got := c.RoutingConfig(); !reflect.DeepEqual(got.Grading.Weights(), factory.DefaultWeights()) || len(got.Estimates.Grade) != 5 {
		t.Fatalf("defaults: %+v", got)
	}
	if err := SetKey(&c, "work_routing_weights", `{"ambiguity":0,"blast_radius":1,"security":0,"external_impact":0,"cost":0,"latency":0,"novelty":0,"verifiability":0}`); err != nil {
		t.Fatal(err)
	}
	got := c.RoutingConfig()
	if got.Grading.Weights()["blast_radius"] != 1 || got.Grading.Weights()["ambiguity"] != 0 {
		t.Fatalf("overrides: %+v", got)
	}
	if v, _ := GetKey(c, "work_routing_weights"); !strings.Contains(v, `"blast_radius":1`) {
		t.Fatalf("%s", v)
	}
	// null clears an override.
	if err := SetKey(&c, "work_routing_weights", "null"); err != nil || c.WorkRoutingWeights != nil {
		t.Fatalf("%v %v", err, c.WorkRoutingWeights)
	}
}

func TestRoutingSettingsAreValidated(t *testing.T) {
	var c Config
	for key, value := range map[string]string{
		"work_routing_weights": `{"blast_radius":-1}`,
		"work_sensitive_paths": `{"":"cross_cutting"}`,
		"work_planner_effort":  "extreme",
	} {
		if err := SetKey(&c, key, value); err == nil {
			t.Errorf("%s = %s must be rejected", key, value)
		}
	}
	if err := SetKey(&c, "work_sensitive_paths", `{"a/**":"no_such_fact"}`); err == nil || !strings.Contains(err.Error(), "no_such_fact") {
		t.Fatalf("an unknown fact: %v", err)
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

func TestSensitivePathsSettingAndOldWeights(t *testing.T) {
	var c Config
	if got := c.RoutingConfig().Sensitive; len(got) != len(factory.DefaultSensitivePaths()) || got["internal/readonly/**"] != "changes_sandbox_or_readonly_limits" {
		t.Fatalf("null is the shipped defaults: %v", got)
	}
	if err := SetKey(&c, "work_sensitive_paths", `{"docs/**":"changes_public_api_or_cli"}`); err != nil {
		t.Fatal(err)
	}
	if got := c.RoutingConfig().Sensitive; len(got) != 1 || got["docs/**"] != "changes_public_api_or_cli" {
		t.Fatalf("set: %v", got)
	}
	if err := SetKey(&c, "work_sensitive_paths", `{}`); err != nil || len(c.RoutingConfig().Sensitive) != 0 {
		t.Fatalf("{} means no sensitive paths: %v %v", err, c.RoutingConfig().Sensitive)
	}
	if err := SetKey(&c, "work_sensitive_paths", `null`); err != nil || len(c.RoutingConfig().Sensitive) != len(factory.DefaultSensitivePaths()) {
		t.Fatalf("null resets: %v", err)
	}
	// A stored value with the old five keys falls back to the defaults.
	if err := SetKey(&c, "work_routing_weights", `{"breadth":1,"ambiguity":0,"risk_score":0,"novelty":0,"verifiability":0}`); err != nil {
		t.Fatal(err)
	}
	if got := c.RoutingConfig().Grading.Weights(); !reflect.DeepEqual(got, factory.DefaultWeights()) {
		t.Fatalf("old weights: %+v", got)
	}
}
