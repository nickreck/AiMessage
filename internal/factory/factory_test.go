package factory

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestScopesOverlap(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{
		{"internal/store/**", "internal/store/work.go", true},
		{"internal/store", "internal/store/work.go", true},
		{"internal/store/", "./internal/store", true},
		{"internal/store/**", "internal/work/**", false},
		{"internal/store", "internal/store2", false},
		{"apps/mac/Sources/AiMessage/Rail.swift", "apps/mac/Sources/AiMessage/Rail.swift", true},
		{"apps/mac/Sources/AiMessage/Rail.swift", "apps/mac/Sources/AiMessage/Detail.swift", false},
		{"apps/mac/**", "apps/mac/Sources/AiMessage/Rail.swift", true},
		{"apps/mac/**/*.swift", "apps/mac/Sources/AiMessage/Rail.swift", true},
		{"apps/mac/**/*.swift", "apps/mac/Sources/AiMessage/Rail.go", false},
		{"internal/*/work.go", "internal/store/work.go", true},
		{"internal/*/work.go", "internal/store/plan.go", false},
		{"internal/*/work*.go", "internal/*/work_*.go", true}, // both patterns: conservative
		{"internal/*/work.go", "internal/*/work_*.go", false},
		{"docs/**", "internal/**", false},
		{"**", "anything/at/all", true},
		{".", "anything", true},
		{"", "anything", true},
		{"**/*.md", "docs/work.md", true},
		{"**/*.md", "docs/work.go", false},
		{"a/b", "a", true},
		{"a", "b", false},
	}
	for _, c := range cases {
		if got := ScopesOverlap(c.a, c.b); got != c.want {
			t.Errorf("ScopesOverlap(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
		if got := ScopesOverlap(c.b, c.a); got != c.want {
			t.Errorf("ScopesOverlap(%q, %q) = %v, want %v (symmetry)", c.b, c.a, got, c.want)
		}
	}
}

func piece(id string, deps ...string) Piece {
	return Piece{
		ID: id, Title: "Piece " + id, Kind: KindBackend, Scope: []string{"pkg/" + id + "/**"}, Acceptance: []string{"it works"},
		DependsOn: deps, Facts: NoFacts(),
	}
}

func TestValidateAcceptsAGoodGraph(t *testing.T) {
	g := Graph{Pieces: []Piece{piece("a"), piece("b", "a"), piece("c", "a", "b")}}
	if errs := Validate(g, DefaultGrading()); len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
}

func TestValidateReportsEveryProblem(t *testing.T) {
	bad := piece("bad")
	bad.Acceptance = nil
	bad.Facts = map[string]FactAnswer{"new_mechanism": {Yes: true}, "made_up": {}}
	bad.Kind = "weird"
	bad.Risk, bad.Grade = RiskHigh, 7
	dup := piece("dup")
	dup2 := piece("dup")
	unknown := piece("u", "ghost")
	self := piece("s", "s")
	g := Graph{Pieces: []Piece{bad, dup, dup2, unknown, self}}
	errs := strings.Join(Validate(g, DefaultGrading()), "\n")
	for _, want := range []string{
		"acceptance is empty", "kind \"weird\"", "are gone", "fact new_mechanism is yes but has no evidence",
		"\"made_up\" is not a fact", "fact(s) are not answered", "no_precedent", "duplicate id \"dup\"", "unknown piece \"ghost\"", "depends on itself",
	} {
		if !strings.Contains(errs, want) {
			t.Errorf("missing %q in:\n%s", want, errs)
		}
	}
}

func TestValidateCycles(t *testing.T) {
	g := Graph{Pieces: []Piece{piece("a", "c"), piece("b", "a"), piece("c", "b")}}
	errs := strings.Join(Validate(g, DefaultGrading()), "\n")
	if !strings.Contains(errs, "cycle") {
		t.Fatalf("no cycle error: %s", errs)
	}
	if Order(g) != nil {
		t.Fatal("Order of a cyclic graph must be nil")
	}
}

func TestValidatePieceCountBounds(t *testing.T) {
	if errs := Validate(Graph{}, DefaultGrading()); len(errs) != 1 || !strings.Contains(errs[0], "no pieces") {
		t.Fatalf("empty: %v", errs)
	}
	var g Graph
	for i := 0; i < MaxPieces+1; i++ {
		g.Pieces = append(g.Pieces, piece(string(rune('a'+i%26))+strings.Repeat("x", i/26)))
	}
	if errs := strings.Join(Validate(g, DefaultGrading()), "\n"); !strings.Contains(errs, "41 pieces") {
		t.Fatalf("41 pieces: %s", errs)
	}
	g.Pieces = g.Pieces[:MaxPieces]
	if errs := Validate(g, DefaultGrading()); len(errs) != 0 {
		t.Fatalf("40 pieces: %v", errs)
	}
}

func TestValidateScopeOverlapNeedsADependency(t *testing.T) {
	a, b := piece("a"), piece("b")
	a.Scope = []string{"internal/store/**"}
	b.Scope = []string{"internal/store/work.go"}
	errs := strings.Join(Validate(Graph{Pieces: []Piece{a, b}}, DefaultGrading()), "\n")
	if !strings.Contains(errs, "scopes overlap") {
		t.Fatalf("expected overlap error: %s", errs)
	}
	// A dependency, direct or through a third piece, orders them.
	b.DependsOn = []string{"a"}
	if errs := Validate(Graph{Pieces: []Piece{a, b}}, DefaultGrading()); len(errs) != 0 {
		t.Fatalf("direct dependency: %v", errs)
	}
	mid := piece("mid", "a")
	mid.Scope = []string{"pkg/mid/**"}
	b.DependsOn = []string{"mid"}
	if errs := Validate(Graph{Pieces: []Piece{a, mid, b}}, DefaultGrading()); len(errs) != 0 {
		t.Fatalf("transitive dependency: %v", errs)
	}
}

func TestValidateScopeRules(t *testing.T) {
	p := piece("a")
	p.Scope = nil
	if errs := strings.Join(Validate(Graph{Pieces: []Piece{p}}, DefaultGrading()), "\n"); !strings.Contains(errs, "scope is empty") {
		t.Fatalf("scope: %s", errs)
	}
	p.Kind = KindInvestigation
	if errs := Validate(Graph{Pieces: []Piece{p}}, DefaultGrading()); len(errs) != 0 {
		t.Fatalf("an investigation may have no scope: %v", errs)
	}
}

func TestParseGraphRejectsUnknownFields(t *testing.T) {
	_, errs := ParseGraph([]byte(`{"pieces":[{"id":"a","colour":"red"}]}`))
	if len(errs) == 0 || !strings.Contains(errs[0], "colour") {
		t.Fatalf("errs: %v", errs)
	}
	g, errs := ParseGraph([]byte(`{"pieces":[{"id":"a","breadth":3}]}`))
	if len(errs) != 0 || g.Pieces[0].Breadth != 3 {
		t.Fatalf("old sub-scores must still decode: %+v %v", g, errs)
	}
	if v := Validate(Graph{Pieces: []Piece{g.Pieces[0]}}, DefaultGrading()); !strings.Contains(strings.Join(v, "\n"), "are gone") {
		t.Fatalf("a new graph must not carry old sub-scores: %v", v)
	}
	raw, _ := json.Marshal(piece("a"))
	if strings.Contains(string(raw), "breadth") || !strings.Contains(string(raw), `"facts"`) {
		t.Fatalf("new pieces carry facts only: %s", raw)
	}
}

func TestGradePlan(t *testing.T) {
	mk := func(n int, deps ...string) Graph {
		var g Graph
		for i := 0; i < n; i++ {
			g.Pieces = append(g.Pieces, piece(string(rune('a'+i))))
		}
		g.Pieces[n-1].DependsOn = deps
		return g
	}
	cases := []struct {
		name  string
		g     Graph
		final []int
		want  int
	}{
		{"max of pieces", mk(2), []int{2, 3}, 3},
		{"six pieces no bump", mk(6), []int{2, 2, 2, 2, 2, 2}, 2},
		{"seven pieces bump", mk(7), []int{2, 2, 2, 2, 2, 2, 2}, 3},
		{"bump capped at 5", mk(7), []int{5, 1, 1, 1, 1, 1, 1}, 5},
		{"two deps no bump", mk(3, "a", "b"), []int{2, 2, 2}, 2},
		{"three deps bump", mk(4, "a", "b", "c"), []int{2, 2, 2, 2}, 3},
		{"both reasons bump once", mk(8, "a", "b", "c"), []int{3, 1, 1, 1, 1, 1, 1, 1}, 4},
	}
	for _, c := range cases {
		if got := GradePlan(c.g, c.final).Grade; got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}
	grades, plan := GradeGraph(Graph{Pieces: []Piece{piece("a"), piece("b")}}, DefaultGrading(), nil)
	if len(grades) != 2 || plan.Grade != 1 {
		t.Fatalf("GradeGraph: %+v %+v", grades, plan)
	}
}
