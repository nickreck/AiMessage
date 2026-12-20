package work

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/store"
)

// matrix is the plan's decision-class by level table, one cell each, for the nine positions: the
// base disposition and, for the cells that depend on importance, what an important decision becomes.
// Levels 1, 3, 5, 7 and 9 are the original five presets; 2, 4, 6 and 8 sit between them. Level 2's
// plan revision became inform when the presets became dial vectors (planner freedom 2).
var matrix = map[Class][9]struct{ base, important Disposition }{
	ClassApproach:     {{Decide, Decide}, {Decide, Decide}, {Decide, Decide}, {Decide, Decide}, {Inform, Inform}, {Inform, Inform}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}},
	ClassAssumption:   {{Decide, Decide}, {Decide, Decide}, {Inform, Inform}, {Inform, Inform}, {Inform, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}},
	ClassHandoff:      {{Inform, Inform}, {Inform, Inform}, {Inform, Inform}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}},
	ClassPlanRevision: {{Decide, Decide}, {Inform, Inform}, {Inform, Inform}, {Inform, Inform}, {Inform, Inform}, {Inform, Inform}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}},
	ClassScope:        {{Inform, Inform}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}},
	ClassRisky:        {{Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}, {Ask, Ask}},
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
	if MinLevel != 1 || MaxLevel != 9 {
		t.Error("the slider has nine positions")
	}
	if Resolve(0).Level != 1 || Resolve(10).Level != 9 || Resolve(-4).Level != 1 {
		t.Error("levels clamp to 1..9")
	}
	if Resolve(5).Name != "Balanced" || DefaultLevel != 5 {
		t.Error("the default is Balanced, in the middle")
	}
	if Resolve(1).Discovery == Resolve(9).Discovery || Resolve(1).Supervision == Resolve(9).Supervision {
		t.Error("the dials differ between the ends")
	}
}

// The five original presets keep their names on the odd levels.
func TestOddLevelsAreTheOriginalFivePresets(t *testing.T) {
	for level, name := range map[int]string{1: "Free rein", 3: "Light touch", 5: "Balanced", 7: "Close", 9: "Strict"} {
		if got := Resolve(level).Name; got != name {
			t.Errorf("level %d is %q, want %q", level, got, name)
		}
	}
	if Resolve(2).Name != "Hands off" || Resolve(4).Name != "Plan check" || Resolve(6).Name != "Careful" || Resolve(8).Name != "Very close" {
		t.Error("the in-between names")
	}
}

// Each position is at least as strict as the one before, gate by gate, and risky always asks.
func TestEachLevelIsAtLeastAsStrictAsTheOneBefore(t *testing.T) {
	rank := map[Disposition]int{Decide: 0, Inform: 1, Ask: 2}
	for l := MinLevel + 1; l <= MaxLevel; l++ {
		prev, cur := Resolve(l-1), Resolve(l)
		for _, c := range Classes {
			if rank[cur.Disposition(c)] < rank[prev.Disposition(c)] {
				t.Errorf("level %d %s is looser (%s) than level %d (%s)", l, c, cur.Disposition(c), l-1, prev.Disposition(c))
			}
		}
	}
	for l := MinLevel; l <= MaxLevel; l++ {
		if g := Resolve(l).Gates[string(ClassRisky)]; g.Disposition != Ask || g.IfImportant != "" {
			t.Errorf("level %d risky: %+v", l, g)
		}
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
		if l == 5 {
			want++ // Balanced splits assumptions into minor (tells) and important (asks)
		}
		if n != want {
			t.Errorf("level %d: %d labels, want %d: %+v", l, n, want, g)
		}
	}
	g := Resolve(5).Groups()
	if len(g.DecidesAlone) != 0 || len(g.AsksFirst) != 4 || len(g.DecidesAndTells) != 3 {
		t.Errorf("Balanced groups: %+v", g)
	}
	if g := Resolve(1).Groups(); len(g.DecidesAlone) != 3 || len(g.AsksFirst) != 1 {
		t.Errorf("Free rein groups: %+v", g)
	}
}

func TestPolicyRoundTripsAndFallsBack(t *testing.T) {
	p := Resolve(7)
	got := ParsePolicy(p.Marshal(), 2)
	if got.Level != 7 || got.Disposition(ClassApproach) != Ask {
		t.Fatalf("%+v", got)
	}
	if ParsePolicy("", 2).Level != 2 || ParsePolicy("{not json", 9).Level != 9 {
		t.Fatal("an unreadable stored policy resolves from the level")
	}
}

func TestPresetsEndpointShape(t *testing.T) {
	ps := Presets()
	if len(ps) != 9 || ps[0].Level != 1 || ps[4].Name != "Balanced" || ps[8].Name != "Strict" {
		t.Fatalf("%+v", ps)
	}
}

func TestManagerPromptHasEverySectionAndThePolicy(t *testing.T) {
	w := store.Work{Title: "t", Objective: "make it fast", Shape: ShapeExperiment}
	for _, level := range []int{1, 5, 9} {
		p := Resolve(level)
		prompt := ManagerPrompt(w, p)
		for _, want := range []string{
			"manager", "read-only", "Investigate before you ask", "challenge", "once", "direction",
			"experiment", "Exploratory", "Checkpoints", "never narrate", "free-form", "another AI agent",
			"subagents", "accountable", "ask_owner", "post_checkpoint", "update_plan", "submit_plan", "get_work_state",
			"related_work", "Other work in the same repo", "Overlapping work", "risk checkpoint",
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
	m := PolicyMessage(Resolve(9))
	if !strings.Contains(m, "Strict") || !strings.Contains(m, "Autonomy level 9 of 9") || !strings.Contains(m, "stay open") {
		t.Fatal(m)
	}
}
