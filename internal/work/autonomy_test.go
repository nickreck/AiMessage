package work

import (
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/store"
)

// matrix is the plan's decision-class by level table, one cell each: the base disposition and, for
// the cells that depend on importance, what an important decision becomes.
var matrix = map[Class][5]struct{ base, important Disposition }{
	ClassApproach:     {{Decide, Decide}, {Decide, Decide}, {Inform, Inform}, {Ask, Ask}, {Ask, Ask}},
	ClassAssumption:   {{Decide, Decide}, {Inform, Inform}, {Inform, Ask}, {Ask, Ask}, {Ask, Ask}},
	ClassHandoff:      {{Inform, Inform}, {Inform, Inform}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}},
	ClassPlanRevision: {{Decide, Decide}, {Inform, Inform}, {Inform, Inform}, {Ask, Ask}, {Ask, Ask}},
	ClassScope:        {{Inform, Inform}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}},
	ClassRisky:        {{Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}},
}

func TestEveryCellOfTheMatrix(t *testing.T) {
	if len(matrix) != len(Classes) {
		t.Fatalf("the table covers %d classes, there are %d", len(matrix), len(Classes))
	}
	for class, row := range matrix {
		for i, want := range row {
			level := i + 1
			p := Resolve(level)
			if got := p.Disposition(class); got != want.base {
				t.Errorf("level %d %s: %s, want %s", level, class, got, want.base)
			}
			if got := p.DispositionFor(class, false); got != want.base {
				t.Errorf("level %d %s unimportant: %s, want %s", level, class, got, want.base)
			}
			if got := p.DispositionFor(class, true); got != want.important {
				t.Errorf("level %d %s important: %s, want %s", level, class, got, want.important)
			}
		}
	}
}

func TestEveryPresetHasItsDials(t *testing.T) {
	names := map[string]bool{}
	for l := MinLevel; l <= MaxLevel; l++ {
		p := Resolve(l)
		if p.Level != l || p.Name == "" || names[p.Name] {
			t.Errorf("level %d: %+v", l, p)
		}
		names[p.Name] = true
		for _, d := range []string{p.Discovery, p.Questions, p.PlanDetail, p.Supervision} {
			if strings.TrimSpace(d) == "" {
				t.Errorf("level %d has an empty dial", l)
			}
		}
		if len(p.Gates) != len(Classes) {
			t.Errorf("level %d has %d gates", l, len(p.Gates))
		}
	}
	if Resolve(0).Level != 1 || Resolve(9).Level != 5 {
		t.Error("levels clamp to 1..5")
	}
	if Resolve(3).Name != "Balanced" || DefaultLevel != 3 {
		t.Error("the default is Balanced")
	}
	if Resolve(1).Discovery == Resolve(5).Discovery || Resolve(1).Supervision == Resolve(5).Supervision {
		t.Error("the dials differ between the ends")
	}
}

func TestUnknownClassIsAlwaysAsked(t *testing.T) {
	if got := Resolve(1).Disposition("whatever"); got != Ask {
		t.Fatalf("got %s", got)
	}
	if ValidClass("whatever") || !ValidClass("scope") {
		t.Fatal("class validation")
	}
}

func TestGroupsSortEveryClassIntoThree(t *testing.T) {
	for l := MinLevel; l <= MaxLevel; l++ {
		g := Resolve(l).Groups()
		n := len(g.DecidesAlone) + len(g.DecidesAndTells) + len(g.AsksFirst)
		want := len(Classes)
		if l == 3 {
			want++ // Balanced splits assumptions into minor (tells) and important (asks)
		}
		if n != want {
			t.Errorf("level %d: %d labels, want %d: %+v", l, n, want, g)
		}
	}
	g := Resolve(3).Groups()
	if len(g.DecidesAlone) != 0 || len(g.AsksFirst) != 4 || len(g.DecidesAndTells) != 3 {
		t.Errorf("Balanced groups: %+v", g)
	}
	if g := Resolve(1).Groups(); len(g.DecidesAlone) != 3 || len(g.AsksFirst) != 1 {
		t.Errorf("Free rein groups: %+v", g)
	}
}

func TestPolicyRoundTripsAndFallsBack(t *testing.T) {
	p := Resolve(4)
	got := ParsePolicy(p.Marshal(), 2)
	if got.Level != 4 || got.Disposition(ClassApproach) != Ask {
		t.Fatalf("%+v", got)
	}
	if ParsePolicy("", 2).Level != 2 || ParsePolicy("{not json", 5).Level != 5 {
		t.Fatal("an unreadable stored policy resolves from the level")
	}
}

func TestPresetsEndpointShape(t *testing.T) {
	ps := Presets()
	if len(ps) != 5 || ps[0].Level != 1 || ps[4].Name != "Strict" {
		t.Fatalf("%+v", ps)
	}
}

func TestManagerPromptHasEverySectionAndThePolicy(t *testing.T) {
	w := store.Work{Title: "t", Objective: "make it fast", Shape: ShapeExperiment}
	for _, level := range []int{1, 3, 5} {
		p := Resolve(level)
		prompt := ManagerPrompt(w, p)
		for _, want := range []string{
			"manager", "read-only", "Investigate before you ask", "challenge", "once", "direction",
			"experiment", "Exploratory", "Checkpoints", "never narrate", "free-form", "another AI agent",
			"subagents", "accountable", "ask_owner", "post_checkpoint", "update_plan", "submit_plan", "get_work_state",
			p.Name, p.Discovery, p.Supervision,
		} {
			if !strings.Contains(strings.ToLower(prompt), strings.ToLower(want)) {
				t.Errorf("level %d prompt lacks %q", level, want)
			}
		}
	}
	if !strings.Contains(ManagerPrompt(w, Resolve(1)), "Free rein") || strings.Contains(ManagerPrompt(w, Resolve(1)), "Strict") {
		t.Error("the prompt renders only its own level")
	}
}

func TestPolicyMessageCarriesTheNewPolicy(t *testing.T) {
	m := PolicyMessage(Resolve(5))
	if !strings.Contains(m, "Strict") || !strings.Contains(m, "Autonomy level 5") || !strings.Contains(m, "stay open") {
		t.Fatal(m)
	}
}
