package factory

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func scriptGraph() Graph {
	return Graph{Pieces: []Piece{piece("a"), piece("b", "a")}}
}

func TestEstimatingInputHasEveryFactAndPiece(t *testing.T) {
	g := scriptGraph()
	in := NewEstimatingInput("/repo", g, DefaultGrading())
	n := 0
	for _, c := range DefaultGrading().Categories {
		n += len(c.Facts)
	}
	if in.Repo != "/repo" || len(in.Facts) != n || len(in.Pieces) != 2 {
		t.Fatalf("%+v", in)
	}
	if f := in.Facts[0]; f.ID != "small_choices_only" || f.Category != "ambiguity" || f.Level != 2 || f.Question == "" {
		t.Fatalf("first fact: %+v", f)
	}
	raw, _ := json.Marshal(in)
	var back map[string]any
	_ = json.Unmarshal(raw, &back)
	p := back["pieces"].([]any)[0].(map[string]any)
	// An estimating script runs before grading: it sees no grade, and lists are arrays, never null.
	if _, has := p["grade"]; has || p["depends_on"] == nil || p["scope"] == nil {
		t.Fatalf("estimating piece: %v", p)
	}
	if want := []string{"id", "title", "kind", "scope", "depends_on"}; len(p) != len(want) {
		t.Fatalf("estimating piece keys: %v", p)
	}
}

func TestRoutingInputHasTheGrades(t *testing.T) {
	g := scriptGraph()
	g.Pieces[0].Facts["handles_untrusted_input"] = FactAnswer{Yes: true, Evidence: "e"}
	g.Pieces[0].Facts["several_files"] = FactAnswer{Yes: true, Evidence: "e"} // code sets it too
	g.Pieces[0].Kind = KindInfra
	grades, _ := GradeGraph(g, DefaultGrading(), nil)
	in := NewRoutingInput("/repo", g, grades, nil)
	if !reflect.DeepEqual(in.Models, PlannerModels) || len(in.Pieces) != 2 {
		t.Fatalf("%+v", in)
	}
	if got := NewRoutingInput("/repo", g, grades, []string{"haiku"}).Models; !reflect.DeepEqual(got, []string{"haiku"}) {
		t.Fatalf("the models that can run are what the script is given: %v", got)
	}
	a := in.Pieces[0]
	tier, _ := DeriveTier(Request{Kind: KindInfra, Grade: grades[0].Final, Risk: grades[0].Risk, Context: grades[0].Context})
	if a.Grade != grades[0].Final || a.Tier != tier || a.Risk != grades[0].Risk || a.Context != grades[0].Context {
		t.Fatalf("a: %+v (grade %+v)", a, grades[0])
	}
	// The true facts, the planner's and code's (the scope is a folder), each once.
	if !reflect.DeepEqual(a.Facts, []string{"several_files", "handles_untrusted_input"}) {
		t.Fatalf("the true facts: %v", a.Facts)
	}
	if b := in.Pieces[1]; !reflect.DeepEqual(b.Facts, []string{"several_files"}) || !reflect.DeepEqual(b.DependsOn, []string{"a"}) {
		t.Fatalf("b: %+v", b)
	}
}

func TestParseEstimatingOutput(t *testing.T) {
	g, r := scriptGraph(), DefaultGrading()
	for _, empty := range []string{"", "  \n", "null"} {
		if got, err := ParseEstimatingOutput([]byte(empty), g, r); err != nil || len(got) != 0 {
			t.Fatalf("%q: %v %v", empty, got, err)
		}
	}
	got, err := ParseEstimatingOutput([]byte(`{"b": ["new_mechanism", "on_hot_path"]}`), g, r)
	if err != nil || !reflect.DeepEqual(got, map[string][]string{"b": {"new_mechanism", "on_hot_path"}}) {
		t.Fatalf("%v %v", got, err)
	}
	for out, want := range map[string]string{
		`{"b": ["new_mechanism"`:              "did not print valid JSON",
		`["new_mechanism"]`:                   "did not print valid JSON",
		`{"b": "new_mechanism"}`:              "did not print valid JSON",
		`{} {}`:                               "more than one JSON value",
		`{"ghost": ["new_mechanism"]}`:        `unknown piece "ghost"`,
		`{"a": ["new_mechanism", "made_up"]}`: `unknown fact "made_up" for piece "a"`,
	} {
		if got, err := ParseEstimatingOutput([]byte(out), g, r); err == nil || got != nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v %v, want %q", out, got, err, want)
		}
	}
}

func TestParseRoutingOutput(t *testing.T) {
	g := scriptGraph()
	got, err := ParseRoutingOutput([]byte(`{"a": {"builder": "opus", "effort": "high"}, "b": {"reviewer": "haiku", "reviewer_effort": "low"}}`), g)
	if err != nil || !reflect.DeepEqual(got, map[string]ScriptModels{"a": {Builder: "opus", Effort: "high"}, "b": {Reviewer: "haiku", ReviewerEffort: "low"}}) {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := ParseRoutingOutput(nil, g); err != nil || got != nil {
		t.Fatalf("empty: %v %v", got, err)
	}
	for out, want := range map[string]string{
		`not json`:                        "did not print valid JSON",
		`{"a": {"bilder": "opus"}}`:       "did not print valid JSON",
		`{"ghost": {"builder": "opus"}}`:  `unknown piece "ghost"`,
		`{"a": {"builder": "gpt-9"}}`:     `unknown model "gpt-9" for piece "a" (use one of haiku, sonnet, opus, fable)`,
		`{"a": {"reviewer": "claude-x"}}`: `unknown model "claude-x"`,
		`{"a": {"effort": "extreme"}}`:    `unknown effort "extreme" for piece "a" (use one of low, medium, high, xhigh, max)`,
		`{"a": {"reviewer_effort": "x"}}`: `unknown effort "x"`,
	} {
		if got, err := ParseRoutingOutput([]byte(out), g); err == nil || got != nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v %v, want %q", out, got, err, want)
		}
	}
}

func TestAddScriptFactsKeepsTheFirstReason(t *testing.T) {
	g := scriptGraph()
	AddScriptFacts(&g, "first", map[string][]string{"b": {"new_mechanism"}})
	AddScriptFacts(&g, "second", map[string][]string{"b": {"new_mechanism", "on_hot_path"}})
	if len(g.Pieces[0].ScriptFacts) != 0 {
		t.Fatalf("a was not named: %+v", g.Pieces[0].ScriptFacts)
	}
	want := []CodeFact{{ID: "new_mechanism", Reason: "script first"}, {ID: "on_hot_path", Reason: "script second"}}
	if !reflect.DeepEqual(g.Pieces[1].ScriptFacts, want) {
		t.Fatalf("%+v", g.Pieces[1].ScriptFacts)
	}
	ClearScriptResults(&g)
	if g.Pieces[1].ScriptFacts != nil {
		t.Fatal("cleared")
	}
}

// Per field, the first script by file name that names a model wins.
func TestAddScriptRoutesFirstScriptWinsPerField(t *testing.T) {
	g := scriptGraph()
	AddScriptRoutes(&g, "a-first", map[string]ScriptModels{"a": {Builder: "opus", Effort: "high"}, "b": {Effort: "low"}})
	AddScriptRoutes(&g, "b-second", map[string]ScriptModels{"a": {Builder: "haiku", Reviewer: "sonnet", ReviewerEffort: "medium"}})
	want := &ScriptRoute{Builder: "opus", BuilderEffort: "high", BuilderScript: "a-first", Reviewer: "sonnet", ReviewerEffort: "medium", ReviewerScript: "b-second"}
	if !reflect.DeepEqual(g.Pieces[0].ScriptRoute, want) {
		t.Fatalf("%+v", g.Pieces[0].ScriptRoute)
	}
	if g.Pieces[1].ScriptRoute != nil {
		t.Fatalf("an empty choice sets nothing: %+v", g.Pieces[1].ScriptRoute)
	}
	ClearScriptResults(&g)
	if g.Pieces[0].ScriptRoute != nil {
		t.Fatal("cleared")
	}
}
