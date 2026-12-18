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
		DependsOn: deps, Risk: RiskLow, EstContext: ContextMedium,
		Rubric: Rubric{Breadth: 2, Ambiguity: 2, RiskScore: 2, Novelty: 2, Verifiability: 2},
	}
}

func TestValidateAcceptsAGoodGraph(t *testing.T) {
	g := Graph{Pieces: []Piece{piece("a"), piece("b", "a"), piece("c", "a", "b")}}
	if errs := Validate(g); len(errs) != 0 {
		t.Fatalf("errors: %v", errs)
	}
}

func TestValidateReportsEveryProblem(t *testing.T) {
	bad := piece("bad")
	bad.Acceptance = nil
	bad.Breadth, bad.Novelty = 0, 9
	bad.Kind, bad.Risk, bad.EstContext = "weird", "huge", "vast"
	bad.Grade = 7
	dup := piece("dup")
	dup2 := piece("dup")
	unknown := piece("u", "ghost")
	self := piece("s", "s")
	g := Graph{Pieces: []Piece{bad, dup, dup2, unknown, self}}
	errs := strings.Join(Validate(g), "\n")
	for _, want := range []string{
		"acceptance is empty", "sub-score breadth is missing", "sub-score novelty is 9", "kind \"weird\"", "risk \"huge\"",
		"est_context \"vast\"", "grade is 7", "duplicate id \"dup\"", "unknown piece \"ghost\"", "depends on itself",
	} {
		if !strings.Contains(errs, want) {
			t.Errorf("missing %q in:\n%s", want, errs)
		}
	}
}

func TestValidateCycles(t *testing.T) {
	g := Graph{Pieces: []Piece{piece("a", "c"), piece("b", "a"), piece("c", "b")}}
	errs := strings.Join(Validate(g), "\n")
	if !strings.Contains(errs, "cycle") {
		t.Fatalf("no cycle error: %s", errs)
	}
	if Order(g) != nil {
		t.Fatal("Order of a cyclic graph must be nil")
	}
}

func TestValidatePieceCountBounds(t *testing.T) {
	if errs := Validate(Graph{}); len(errs) != 1 || !strings.Contains(errs[0], "no pieces") {
		t.Fatalf("empty: %v", errs)
	}
	var g Graph
	for i := 0; i < MaxPieces+1; i++ {
		g.Pieces = append(g.Pieces, piece(string(rune('a'+i%26))+strings.Repeat("x", i/26)))
	}
	if errs := strings.Join(Validate(g), "\n"); !strings.Contains(errs, "41 pieces") {
		t.Fatalf("41 pieces: %s", errs)
	}
	g.Pieces = g.Pieces[:MaxPieces]
	if errs := Validate(g); len(errs) != 0 {
		t.Fatalf("40 pieces: %v", errs)
	}
}

func TestValidateScopeOverlapNeedsADependency(t *testing.T) {
	a, b := piece("a"), piece("b")
	a.Scope = []string{"internal/store/**"}
	b.Scope = []string{"internal/store/work.go"}
	errs := strings.Join(Validate(Graph{Pieces: []Piece{a, b}}), "\n")
	if !strings.Contains(errs, "scopes overlap") {
		t.Fatalf("expected overlap error: %s", errs)
	}
	// A dependency, direct or through a third piece, orders them.
	b.DependsOn = []string{"a"}
	if errs := Validate(Graph{Pieces: []Piece{a, b}}); len(errs) != 0 {
		t.Fatalf("direct dependency: %v", errs)
	}
	mid := piece("mid", "a")
	mid.Scope = []string{"pkg/mid/**"}
	b.DependsOn = []string{"mid"}
	if errs := Validate(Graph{Pieces: []Piece{a, mid, b}}); len(errs) != 0 {
		t.Fatalf("transitive dependency: %v", errs)
	}
}

func TestValidateScopeRules(t *testing.T) {
	p := piece("a")
	p.Scope = nil
	if errs := strings.Join(Validate(Graph{Pieces: []Piece{p}}), "\n"); !strings.Contains(errs, "scope is empty") {
		t.Fatalf("scope: %s", errs)
	}
	p.Kind = KindInvestigation
	if errs := Validate(Graph{Pieces: []Piece{p}}); len(errs) != 0 {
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
		t.Fatalf("flat sub-scores: %+v %v", g, errs)
	}
	raw, _ := json.Marshal(piece("a"))
	if !strings.Contains(string(raw), `"breadth":2`) || strings.Contains(string(raw), `"Rubric"`) {
		t.Fatalf("sub-scores must be flat in JSON: %s", raw)
	}
}

func TestGradePieceTable(t *testing.T) {
	w := DefaultWeights()
	mk := func(b, a, r, n, v, planner int) Piece {
		return Piece{Rubric: Rubric{Breadth: b, Ambiguity: a, RiskScore: r, Novelty: n, Verifiability: v}, Grade: planner}
	}
	cases := []struct {
		name string
		p    Piece
		want int
	}{
		{"all ones", mk(1, 1, 1, 1, 1, 0), 1},
		{"all fives", mk(5, 5, 5, 5, 5, 0), 5},
		{"all threes", mk(3, 3, 3, 3, 3, 0), 3},
		{"1.5 rounds up to 2", mk(2, 2, 1, 1, 1, 0), 2},         // .5+.5+.2+.15+.15 = 1.5
		{"just under 1.5 rounds to 1", mk(1, 2, 1, 1, 1, 0), 1}, // 1.25
		{"2.5 rounds up to 3", mk(3, 3, 2, 2, 2, 0), 3},         // .75+.75+.4+.3+.3 = 2.5
		{"just under 2.5", mk(3, 2, 3, 2, 2, 0), 2},             // .75+.5+.6+.3+.3 = 2.45
		{"4.5 rounds up to 5", mk(5, 5, 4, 4, 4, 0), 5},         // 1.25+1.25+.8+.6+.6 = 4.5
		{"4.4 rounds to 4", mk(5, 4, 4, 4, 4, 0), 4},            // 1.25+1+.8+.6+.6=4.25
		{"planner raises", mk(1, 1, 1, 1, 1, 4), 4},
		{"planner cannot lower", mk(5, 5, 5, 5, 5, 1), 5},
		{"planner equal", mk(3, 3, 3, 3, 3, 3), 3},
		{"planner lower than mean ignored", mk(4, 4, 4, 4, 4, 2), 4},
	}
	for _, c := range cases {
		if got := GradePiece(c.p, w).Final; got != c.want {
			t.Errorf("%s: final %d, want %d (%+v)", c.name, got, c.want, GradePiece(c.p, w))
		}
	}
	g := GradePiece(mk(5, 5, 5, 5, 5, 1), w)
	if g.Computed != 5 || g.Planner != 1 || g.Final != 5 {
		t.Fatalf("breakdown: %+v", g)
	}
}

func TestGradePieceCustomWeights(t *testing.T) {
	p := Piece{Rubric: Rubric{Breadth: 5, Ambiguity: 1, RiskScore: 1, Novelty: 1, Verifiability: 1}}
	if got := GradePiece(p, Weights{Breadth: 1}).Final; got != 5 {
		t.Fatalf("breadth only: %d", got)
	}
	if got := GradePiece(p, Weights{Ambiguity: 3}).Final; got != 1 {
		t.Fatalf("ambiguity only: %d", got)
	}
	if got := GradePiece(p, Weights{}).Final; got != GradePiece(p, DefaultWeights()).Final {
		t.Fatalf("all-zero weights fall back to the defaults: %d", got)
	}
	if errs := (Weights{}).Validate(); len(errs) == 0 {
		t.Fatal("all-zero weights must not validate")
	}
	if errs := (Weights{Breadth: -1, Ambiguity: 1}).Validate(); len(errs) == 0 {
		t.Fatal("negative weight must not validate")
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
	grades, plan := GradeGraph(Graph{Pieces: []Piece{piece("a"), piece("b")}}, DefaultWeights())
	if len(grades) != 2 || plan.Grade != 2 {
		t.Fatalf("GradeGraph: %+v %+v", grades, plan)
	}
}
