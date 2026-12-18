package factory

import (
	"encoding/json"
	"math/rand"
	"reflect"
	"strings"
	"testing"
)

// yes builds a piece with a single-file scope (no code facts) answering the given facts yes and
// every other fact no.
// weighted is the shipped rubric with these category weights (the others 0).
func weighted(w Weights) GradingRubric {
	r, _ := DefaultGrading().WithWeights(w)
	return r
}

func yes(ids ...string) Piece {
	p := Piece{ID: "p", Scope: []string{"x/y.go"}, Facts: NoFacts()}
	for _, id := range ids {
		p.Facts[id] = FactAnswer{Yes: true, Evidence: "seen in the code"}
	}
	return p
}

func TestRubricShape(t *testing.T) {
	cats := Rubric()
	want := []string{"ambiguity", "blast_radius", "security", "external_impact", "cost", "latency", "novelty", "verifiability"}
	var got []string
	seen := map[string]bool{}
	for _, c := range cats {
		got = append(got, c.ID)
		prev := 0
		for _, f := range c.Facts {
			if seen[f.ID] {
				t.Errorf("fact %s appears twice", f.ID)
			}
			seen[f.ID] = true
			if f.Level < 2 || f.Level > 5 || f.Level < prev || strings.TrimSpace(f.Question) == "" {
				t.Errorf("%s: bad fact %+v", c.ID, f)
			}
			prev = f.Level
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("categories %v, want %v", got, want)
	}
	if RubricVersion != 2 {
		t.Fatalf("rubric version %d", RubricVersion)
	}
	cats[0].Facts[0].ID = "mutated"
	if Rubric()[0].Facts[0].ID == "mutated" {
		t.Fatal("Rubric() must return a copy")
	}
	if len(DefaultWeights()) != len(cats) {
		t.Fatal("one weight per category")
	}
}

func TestEveryFactRaisesItsCategoryToItsLevel(t *testing.T) {
	for _, c := range Rubric() {
		for _, f := range c.Facts {
			g := GradePiece(yes(f.ID), 0, DefaultGrading(), nil)
			for _, cs := range g.Categories {
				want := 1
				if cs.ID == c.ID {
					want = f.Level
				}
				if cs.Score != want {
					t.Errorf("fact %s: category %s scored %d, want %d", f.ID, cs.ID, cs.Score, want)
				}
			}
		}
	}
}

func TestCategoryScoreIsTheHighestYes(t *testing.T) {
	g := GradePiece(yes("small_choices_only", "design_choices_remain", "details_need_judgement"), 0, DefaultGrading(), nil)
	if g.Score("ambiguity") != 4 {
		t.Fatalf("ambiguity %d", g.Score("ambiguity"))
	}
	if cs := g.Categories[0]; len(cs.Yes) != 3 || len(cs.Code) != 0 {
		t.Fatalf("yes/code lists: %+v", cs)
	}
}

func TestGradeTable(t *testing.T) {
	cases := []struct {
		name  string
		p     Piece
		w     GradingRubric
		final int
		floor int
		comp  int
	}{
		{"nothing", yes(), DefaultGrading(), 1, 0, 1},
		{"untrusted input alone", yes("handles_untrusted_input"), DefaultGrading(), 1, 0, 1},
		{"ambiguity 5 alone", yes("goal_has_open_questions"), DefaultGrading(), 2, 0, 2},
		{"secrets raise the floor to 4", yes("handles_secrets_or_credentials"), DefaultGrading(), 4, 4, 2},
		{"sandbox raises the floor to 4", yes("changes_sandbox_or_readonly_limits"), DefaultGrading(), 4, 4, 2},
		{"irreversible raises the floor to 4", yes("irreversible_or_publishes_outside"), DefaultGrading(), 4, 4, 1},
		{"auth raises the floor to 3", yes("touches_auth_or_permissions"), DefaultGrading(), 3, 3, 1},
		{"schema raises the floor to 3", yes("changes_stored_data_or_schema"), DefaultGrading(), 3, 3, 1},
		{"a high mean beats the floor", yes("goal_has_open_questions", "cross_cutting", "no_precedent", "only_manual_or_judgement", "touches_auth_or_permissions"), DefaultGrading(), 4, 3, 4},
		{"halves round up", yes("details_need_judgement", "needs_new_tests"), weighted(Weights{"ambiguity": 1, "verifiability": 1}), 3, 0, 3},
		{"just under a half", yes("small_choices_only"), weighted(Weights{"ambiguity": 1, "verifiability": 2}), 1, 0, 1},
		{"one weight only", yes("no_precedent"), weighted(Weights{"novelty": 1}), 5, 0, 5},
		{"zero weights count every category alike", yes("goal_has_open_questions"), weighted(Weights{}), 2, 0, 2},
	}
	for _, c := range cases {
		g := GradePiece(c.p, 0, c.w, nil)
		if g.Final != c.final || g.Floor != c.floor || g.Computed != c.comp {
			t.Errorf("%s: final %d floor %d computed %d (mean %.3f), want %d %d %d", c.name, g.Final, g.Floor, g.Computed, g.Mean, c.final, c.floor, c.comp)
		}
	}
	all := yes()
	for id := range all.Facts {
		all.Facts[id] = FactAnswer{Yes: true, Evidence: "x"}
	}
	if g := GradePiece(all, 0, DefaultGrading(), nil); g.Final != 5 || g.Mean != 4.95 {
		t.Fatalf("everything yes: %+v", g)
	}
}

func TestDerivedRiskAndContext(t *testing.T) {
	risk := []struct {
		facts []string
		want  Risk
	}{
		{nil, RiskLow},
		{[]string{"several_files"}, RiskLow},
		{[]string{"handles_untrusted_input"}, RiskMedium},
		{[]string{"touches_shared_code"}, RiskMedium},
		{[]string{"calls_network_or_third_party"}, RiskMedium},
		{[]string{"spans_layers"}, RiskMedium}, // radius 4: at least 3, not 5
		{[]string{"touches_auth_or_permissions"}, RiskHigh},
		{[]string{"changes_stored_data_or_schema"}, RiskHigh},
		{[]string{"cross_cutting"}, RiskHigh},
	}
	for _, c := range risk {
		if got := GradePiece(yes(c.facts...), 0, DefaultGrading(), nil).Risk; got != c.want {
			t.Errorf("%v: risk %q, want %q", c.facts, got, c.want)
		}
	}
	ctx := []struct {
		facts   []string
		entries int
		want    Context
	}{
		{nil, 1, ContextSmall},
		{nil, 3, ContextSmall},
		{nil, 4, ContextMedium},
		{nil, 8, ContextMedium},
		{nil, 9, ContextLarge},
		{[]string{"touches_shared_code"}, 1, ContextMedium},
		{[]string{"spans_layers"}, 1, ContextLarge},
		{[]string{"cross_cutting"}, 1, ContextLarge},
	}
	for _, c := range ctx {
		p := yes(c.facts...)
		p.Scope = nil
		for i := 0; i < c.entries; i++ {
			p.Scope = append(p.Scope, "a/f"+strings.Repeat("x", i)+".go")
		}
		if got := GradePiece(p, 0, DefaultGrading(), nil).Context; got != c.want {
			t.Errorf("%v/%d entries: context %q, want %q", c.facts, c.entries, got, c.want)
		}
	}
}

func TestCodeFactsBlastRadius(t *testing.T) {
	ids := func(p Piece, dependents int) []string {
		var out []string
		for _, c := range CodeFacts(p, dependents, DefaultGrading(), nil) {
			out = append(out, c.ID)
		}
		return out
	}
	mk := func(scope ...string) Piece { return Piece{Scope: scope} }
	cases := []struct {
		name       string
		p          Piece
		dependents int
		want       []string
	}{
		{"one file", mk("internal/store/work.go"), 0, nil},
		{"two files", mk("internal/store/work.go", "internal/store/pieces.go"), 0, []string{"several_files"}},
		{"a folder", mk("internal/store"), 0, []string{"several_files"}},
		{"a glob", mk("internal/store/*.go"), 0, []string{"several_files"}},
		{"three dependents", mk("a/b.go"), 3, []string{"touches_shared_code"}},
		{"two dependents", mk("a/b.go"), 2, nil},
		{"three areas", mk("internal/store/a.go", "internal/work/b.go", "apps/mac/c.swift"), 0, []string{"several_files", "spans_layers"}},
		{"two areas in one pair of folders", mk("internal/store/a.go", "internal/store/sub/b.go"), 0, []string{"several_files"}},
		{"five areas", mk("a/a/x.go", "b/b/x.go", "c/c/x.go", "d/d/x.go", "e/e/x.go"), 0, []string{"several_files", "spans_layers", "cross_cutting"}},
		{"whole repo", mk("**"), 0, []string{"several_files", "cross_cutting"}},
		{"dot", mk("."), 0, []string{"several_files", "cross_cutting"}},
		{"empty entry", mk(""), 0, []string{"several_files", "cross_cutting"}},
	}
	for _, c := range cases {
		if got := ids(c.p, c.dependents); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	if got := areaOf("internal/store/schema.go"); got != "internal/store" {
		t.Errorf("area %q", got)
	}
	if got := areaOf("docs/factory.md"); got != "docs" {
		t.Errorf("area %q", got)
	}
	if got := areaOf("go.mod"); got != "." {
		t.Errorf("area %q", got)
	}
	if got := areaOf("apps/mac/Sources/**"); got != "apps/mac" {
		t.Errorf("area %q", got)
	}
}

func TestSensitivePaths(t *testing.T) {
	def := DefaultSensitivePaths()
	set := func(scope ...string) []string {
		var out []string
		for _, c := range CodeFacts(Piece{Scope: scope}, 0, DefaultGrading(), def) {
			switch c.ID {
			case "several_files", "spans_layers", "cross_cutting":
			default:
				out = append(out, c.ID)
			}
		}
		return out
	}
	cases := []struct {
		name  string
		scope []string
		want  []string
	}{
		{"plain file", []string{"internal/store/work.go"}, nil},
		{"a plain folder is not sensitive by name patterns", []string{"internal/store"}, []string{"changes_stored_data_or_schema"}},
		{"auth folder", []string{"internal/auth/login.go"}, []string{"touches_auth_or_permissions"}},
		{"auth folder as scope", []string{"internal/auth"}, []string{"touches_auth_or_permissions"}},
		{"token file", []string{"internal/foo/token_store.go"}, []string{"touches_auth_or_permissions"}},
		{"secret file", []string{"internal/foo/secrets.go"}, []string{"handles_secrets_or_credentials"}},
		{"credential file", []string{"x/credentials.json"}, []string{"handles_secrets_or_credentials"}},
		{"readonly", []string{"internal/readonly/**"}, []string{"changes_sandbox_or_readonly_limits"}},
		{"a parent of readonly", []string{"internal"}, []string{"changes_sandbox_or_readonly_limits", "changes_stored_data_or_schema", "changes_billing_budget_or_pricing"}},
		{"schema", []string{"internal/store/schema.go"}, []string{"changes_stored_data_or_schema"}},
		{"openapi", []string{"api/openapi.json"}, []string{"changes_public_api_or_cli"}},
		{"workflows", []string{".github/workflows/ci.yml"}, []string{"irreversible_or_publishes_outside"}},
		{"pricing", []string{"internal/pricing/catalog.go"}, []string{"changes_billing_budget_or_pricing"}},
		{"a sibling of a sensitive file", []string{"internal/store/work.go"}, nil},
	}
	for _, c := range cases {
		if got := set(c.scope...); !sameSet(got, c.want) {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	// A custom map replaces the defaults, and nil has no sensitive paths.
	custom := map[string]string{"docs/**": "changes_public_api_or_cli"}
	got := CodeFacts(Piece{Scope: []string{"docs/a.md"}}, 0, DefaultGrading(), custom)
	if len(got) != 1 || got[0].ID != "changes_public_api_or_cli" || !strings.Contains(got[0].Reason, "docs/**") {
		t.Fatalf("custom: %+v", got)
	}
	if got := CodeFacts(Piece{Scope: []string{"internal/auth/x.go"}}, 0, DefaultGrading(), nil); len(got) != 0 {
		t.Fatalf("nil map: %+v", got)
	}
	// The grade records the code fact with its reason.
	g := GradePiece(yes(), 0, DefaultGrading(), def)
	if g.Final != 1 {
		t.Fatal("setup")
	}
	p := yes()
	p.Scope = []string{"internal/readonly/guard.go"}
	g = GradePiece(p, 0, DefaultGrading(), def)
	if g.Final != 4 || g.Floor != 4 || g.Score("security") != 5 {
		t.Fatalf("readonly piece: %+v", g)
	}
	var found bool
	for _, f := range g.Facts {
		if f.ID == "changes_sandbox_or_readonly_limits" && f.SetBy == "code" && f.Reason != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("facts: %+v", g.Facts)
	}
}

func sameSet(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	m := map[string]bool{}
	for _, x := range a {
		m[x] = true
	}
	for _, x := range b {
		if !m[x] {
			return false
		}
	}
	return true
}

func TestValidateSensitivePaths(t *testing.T) {
	if errs := ValidateSensitivePaths(DefaultSensitivePaths(), DefaultGrading()); len(errs) != 0 {
		t.Fatalf("defaults: %v", errs)
	}
	errs := strings.Join(ValidateSensitivePaths(map[string]string{"": "cross_cutting", "a/**": "not_a_fact"}, DefaultGrading()), "\n")
	if !strings.Contains(errs, "empty glob") || !strings.Contains(errs, "not_a_fact") {
		t.Fatalf("errs: %s", errs)
	}
	if errs := ValidateSensitivePaths(nil, DefaultGrading()); len(errs) != 0 {
		t.Fatalf("nil: %v", errs)
	}
}

func TestValidateFactsListsEveryProblem(t *testing.T) {
	p := Piece{ID: "a", Title: "A", Kind: KindBackend, Scope: []string{"a/b.go"}, Acceptance: []string{"ok"}}
	errs := strings.Join(Validate(Graph{Pieces: []Piece{p}}, DefaultGrading()), "\n")
	total := 0
	for _, c := range Rubric() {
		for _, f := range c.Facts {
			total++
			if !strings.Contains(errs, f.ID) {
				t.Errorf("unanswered fact %s is not listed in:\n%s", f.ID, errs)
			}
		}
	}
	if !strings.Contains(errs, "are not answered") && !strings.Contains(errs, "not answered") {
		t.Fatalf("errs: %s", errs)
	}
	// One answer short.
	p.Facts = NoFacts()
	delete(p.Facts, "no_precedent")
	errs = strings.Join(Validate(Graph{Pieces: []Piece{p}}, DefaultGrading()), "\n")
	if !strings.Contains(errs, "1 fact(s) are not answered: no_precedent") {
		t.Fatalf("errs: %s", errs)
	}
	// A yes needs evidence, an unknown id is rejected, and all of it is reported at once.
	p.Facts = NoFacts()
	p.Facts["cross_cutting"] = FactAnswer{Yes: true, Evidence: "  "}
	p.Facts["bogus"] = FactAnswer{}
	errs = strings.Join(Validate(Graph{Pieces: []Piece{p}}, DefaultGrading()), "\n")
	if !strings.Contains(errs, "cross_cutting is yes but has no evidence") || !strings.Contains(errs, `"bogus" is not a fact`) {
		t.Fatalf("errs: %s", errs)
	}
	p.Facts["cross_cutting"] = FactAnswer{Yes: true, Evidence: "touches every package"}
	delete(p.Facts, "bogus")
	if errs := Validate(Graph{Pieces: []Piece{p}}, DefaultGrading()); len(errs) != 0 {
		t.Fatalf("valid piece: %v", errs)
	}
}

// TestGradingIsDeterministicAndCodeFactsOnlyRaise: for random answers the same input always
// grades the same, and adding code facts (a wider scope, dependents, a sensitive path) never
// lowers a grade or a category.
func TestGradingIsDeterministicAndCodeFactsOnlyRaise(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	var ids []string
	for _, c := range Rubric() {
		for _, f := range c.Facts {
			ids = append(ids, f.ID)
		}
	}
	wide := []string{"internal/auth/a.go", "internal/store/schema.go", "apps/mac/x.swift", "docs/a.md", "cmd/x/main.go", "b.go"}
	for i := 0; i < 300; i++ {
		p := yes()
		for _, id := range ids {
			if rng.Intn(4) == 0 {
				p.Facts[id] = FactAnswer{Yes: true, Evidence: "e"}
			}
		}
		w := DefaultGrading()
		for i := range w.Categories {
			w.Categories[i].Weight = rng.Float64()
		}
		base := GradePiece(p, 0, w, DefaultSensitivePaths())
		again := GradePiece(p, 0, w, DefaultSensitivePaths())
		if !reflect.DeepEqual(base, again) {
			t.Fatalf("the same input graded twice differently:\n%+v\n%+v", base, again)
		}
		q := p
		q.Scope = wide[:1+rng.Intn(len(wide))]
		raised := GradePiece(q, rng.Intn(5), w, DefaultSensitivePaths())
		if raised.Final < base.Final || raised.Mean < base.Mean-1e-9 {
			t.Fatalf("code facts lowered a grade: %+v -> %+v", base, raised)
		}
		for j, cs := range raised.Categories {
			if cs.Score < base.Categories[j].Score {
				t.Fatalf("code facts lowered %s", cs.ID)
			}
		}
	}
}

func TestWeightsDecodeFallsBackForOldKeys(t *testing.T) {
	var w Weights
	for _, raw := range []string{
		`{"breadth":1,"ambiguity":0,"risk_score":0,"novelty":0,"verifiability":0}`,
	} {
		w = Weights{}
		if err := json.Unmarshal([]byte(raw), &w); err != nil || !reflect.DeepEqual(w, DefaultWeights()) {
			t.Errorf("%s: %+v %v", raw, w, err)
		}
	}
	if err := json.Unmarshal([]byte(`{"ambiguity":1,"security":2}`), &w); err != nil || w["ambiguity"] != 1 || w["security"] != 2 || w["novelty"] != 0 {
		t.Fatalf("new keys: %+v %v", w, err)
	}
	if err := json.Unmarshal([]byte(`{"danger":1}`), &w); err != nil || !reflect.DeepEqual(w, Weights{"danger": 1}) {
		t.Fatalf("ids of a configured rubric are kept: %+v %v", w, err)
	}
	raw, _ := json.Marshal(DefaultWeights())
	var back Weights
	if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(back, DefaultWeights()) {
		t.Fatalf("round trip: %+v %v", back, err)
	}
	if err := json.Unmarshal([]byte(`[1]`), &w); err == nil {
		t.Fatal("not an object must fail")
	}
}

// An old graph (no rubric_version, five sub-scores, risk and est_context) still decodes and keeps
// every old field when stored again.
func TestOldGraphJSONStillDecodes(t *testing.T) {
	old := `{"pieces":[{"id":"a","title":"A","kind":"backend","scope":["x/y.go"],"acceptance":["ok"],"risk":"high","est_context":"large",` +
		`"breadth":3,"ambiguity":2,"risk_score":4,"novelty":1,"verifiability":5,"grade":4,"rationale":"r"}]}`
	var g Graph
	if err := json.Unmarshal([]byte(old), &g); err != nil {
		t.Fatal(err)
	}
	p := g.Pieces[0]
	if g.RubricVersion != 0 || p.Risk != RiskHigh || p.EstContext != ContextLarge || p.Breadth != 3 || p.RiskScore != 4 || p.Verifiability != 5 || p.Grade != 4 || p.Facts != nil {
		t.Fatalf("decoded: %+v", g)
	}
	if _, errs := ParseGraph([]byte(old)); len(errs) != 0 {
		t.Fatalf("parse: %v", errs)
	}
	if v := strings.Join(Validate(g, DefaultGrading()), "\n"); !strings.Contains(v, "are gone") {
		t.Fatalf("an old-form graph must not validate as a new submission: %s", v)
	}
	out, _ := json.Marshal(g)
	var back Graph
	if err := json.Unmarshal(out, &back); err != nil || !reflect.DeepEqual(back, g) {
		t.Fatalf("round trip: %v %+v", err, back)
	}
}
