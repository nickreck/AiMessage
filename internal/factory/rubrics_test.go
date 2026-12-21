package factory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestShippedRubricsAreValidAndHashStably(t *testing.T) {
	r := DefaultRubrics()
	if errs := r.Validate(); len(errs) != 0 {
		t.Fatalf("the shipped rubrics are invalid: %v", errs)
	}
	if r.Hash() != DefaultRubrics().Hash() || len(r.Hash()) != 12 {
		t.Fatalf("hash %q is not stable", r.Hash())
	}
	back, err := ParseRubrics(r.JSON())
	if err != nil || !reflect.DeepEqual(back, r) || back.Hash() != r.Hash() {
		t.Fatalf("round trip: %v", err)
	}
	if empty, err := ParseRubrics(""); err != nil || empty.Hash() != r.Hash() {
		t.Fatalf("empty text must be the shipped rubrics: %v", err)
	}
	r.Grading.Categories[0].Weight = 0.9
	if r.Hash() == DefaultRubrics().Hash() {
		t.Fatal("a changed rubric must change the hash")
	}
	if _, err := ParseRubrics(`{"grading":{},"mystery":1}`); err == nil {
		t.Fatal("unknown fields are an error")
	}
}

func TestGradingValidationListsEveryProblem(t *testing.T) {
	r := DefaultGrading()
	r.Categories[0].ID = "Bad Id"
	r.Categories[1].ID = "security" // duplicate of the third
	r.Categories[1].Label = ""
	r.Categories[2].Weight = -1
	r.Categories[3].Facts[0].Level = 1
	r.Categories[3].Facts[1].Level = 6
	r.Categories[4].Facts[0].ID = "on_hot_path" // duplicate of a latency fact
	r.Categories[5].Facts[0].Question = " "
	r.Floors = append(r.Floors, Floor{Category: "ghost", AtLeast: 9, Grade: 1})
	r.Risk.High = append(r.Risk.High, LevelRule{Category: "ghost", AtLeast: 3})
	r.Context.Large.Rules = append(r.Context.Large.Rules, LevelRule{Category: "ghost2", AtLeast: 3})
	r.Context.Medium.ScopeEntriesOver = -1
	r.CodeFacts.SpansLayers = "no_such_fact"
	r.CodeFacts.LayerAreas = 0
	got := strings.Join(r.Validate(), "\n")
	for _, want := range []string{
		`id "Bad Id"`, `category "security" appears twice`, "the label must be", "the weight must be a number of 0 or more",
		"the level must be 2 to 5, not 1", "the level must be 2 to 5, not 6", `fact "on_hot_path" appears twice`, "needs a question",
		`floor 5: "ghost" is not a category`, "floor 5: at_least must be 1 to 5", "floor 5: the grade must be 2 to 5",
		`risk.high rule 4: "ghost" is not a category`, `context.large rule 2: "ghost2" is not a category`, "context.medium.scope_entries_over",
		`code_facts.spans_layers names "no_such_fact"`, "code_facts.layer_areas must be 1 to 100",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestGradingValidationBasics(t *testing.T) {
	if errs := (GradingRubric{}).Validate(); len(errs) == 0 || !strings.Contains(strings.Join(errs, "\n"), "at least one category") {
		t.Fatalf("an empty rubric: %v", errs)
	}
	r := DefaultGrading()
	for i := range r.Categories {
		r.Categories[i].Weight = 0
	}
	if errs := strings.Join(r.Validate(), "\n"); !strings.Contains(errs, "must not all be zero") {
		t.Fatalf("zero weights: %s", errs)
	}
	r = DefaultGrading()
	for i := range r.Categories {
		r.Categories[i].Facts = nil
	}
	r.CodeFacts = CodeFactBindings{SharedCodeDependents: 1, LayerAreas: 1, CrossCuttingAreas: 1}
	if errs := strings.Join(r.Validate(), "\n"); !strings.Contains(errs, "at least one fact") {
		t.Fatalf("no facts: %s", errs)
	}
	r = DefaultGrading()
	r.CodeFacts.SeveralFiles, r.CodeFacts.CrossCutting = "", ""
	if errs := r.Validate(); len(errs) != 0 {
		t.Fatalf("an empty binding turns the code fact off: %v", errs)
	}
}

func TestRubricsValidationChecksEveryReference(t *testing.T) {
	r := DefaultRubrics()
	r.Grading.Categories = r.Grading.Categories[2:] // drops ambiguity and blast_radius
	r.Review = append(r.Review, ReviewItem{ID: "extra", Question: "q", When: "ambiguity >= 3"})
	r.Question.Facts[0].ForcesClass = "nonsense"
	r.Question.NoneRule.ByFact = append(r.Question.NoneRule.ByFact, NoneFactClass{Fact: "ghost", Class: "none"})
	r.Sensitive = map[string]string{"x/**": "several_files"}
	got := strings.Join(r.Validate(), "\n")
	for _, want := range []string{
		`risk.high rule 3: "blast_radius" is not a category`, `code_facts.several_files names "several_files"`,
		`item "extra": when "ambiguity >= 3": "ambiguity" is not a category of the grading rubric`,
		`forces_class "nonsense"`, `none_rule.by_fact 2 names "ghost"`, `none_rule.by_fact 2: class "none"`,
		`sensitive path "x/**" names the unknown fact "several_files"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestQuestionRubricDecide(t *testing.T) {
	q := DefaultQuestionRubric()
	if errs := q.Validate(); len(errs) != 0 {
		t.Fatalf("shipped question rubric: %v", errs)
	}
	f := func(ids ...string) map[string]bool {
		m := map[string]bool{}
		for _, id := range q.FactIDs() {
			m[id] = false
		}
		for _, id := range ids {
			m[id] = true
		}
		return m
	}
	cases := []struct {
		class     string
		facts     map[string]bool
		want      string
		important bool
	}{
		{"none", f(), "none", false},
		{"approach", f(), "approach", false},
		{"approach", f("changes_acceptance_or_scope"), "scope", true},
		{"scope", f("changes_acceptance_or_scope", "irreversible_or_external"), "risky", true},
		{"approach", f("security_relevant"), "risky", true},
		{"none", f("adds_cost"), "approach", true},
		{"none", f("owner_preference_only"), "assumption", true},
		{"none", f("adds_cost", "owner_preference_only"), "assumption", true},
		{"risky", f("changes_acceptance_or_scope"), "scope", true},
	}
	for _, c := range cases {
		if got, imp := q.Decide(c.class, c.facts); got != c.want || imp != c.important {
			t.Errorf("%s %v: %s important=%v, want %s %v", c.class, c.facts, got, imp, c.want, c.important)
		}
	}
	// A configured rubric: a fact that is not important, another that forces a class, a none rule.
	custom := QuestionRubric{
		Facts: []QuestionFact{
			{ID: "touches_prod", Question: "Touches production?", ForcesClass: "risky", Important: true},
			{ID: "nice_to_have", Question: "Nice to have only?"},
		},
		NoneRule: NoneRule{DefaultClass: "assumption"},
	}
	if errs := custom.Validate(); len(errs) != 0 {
		t.Fatal(errs)
	}
	if got, imp := custom.Decide("none", map[string]bool{"nice_to_have": true}); got != "assumption" || imp {
		t.Errorf("nice_to_have on a lookup: %s %v", got, imp)
	}
	if got, imp := custom.Decide("approach", map[string]bool{"touches_prod": true}); got != "risky" || !imp {
		t.Errorf("touches_prod: %s %v", got, imp)
	}
}

func TestQuestionValidationListsEveryProblem(t *testing.T) {
	q := QuestionRubric{
		Facts:    []QuestionFact{{ID: "A b", Question: "q"}, {ID: "x", Question: ""}, {ID: "x", Question: "q", ForcesClass: "none"}},
		NoneRule: NoneRule{DefaultClass: "none", ByFact: []NoneFactClass{{Fact: "x", Class: "scope"}, {Fact: "x", Class: "scope"}}},
	}
	got := strings.Join(q.Validate(), "\n")
	for _, want := range []string{`id "A b"`, `question fact "x" appears twice`, "needs a question", `forces_class "none"`, `default_class "none"`, `names "x" twice`} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if errs := (QuestionRubric{NoneRule: NoneRule{DefaultClass: "approach"}}).Validate(); len(errs) != 1 || !strings.Contains(errs[0], "at least one fact") {
		t.Fatalf("no facts: %v", errs)
	}
}

// A custom rubric changes the grade, risk and context of a piece, and a code fact bound to another
// fact sets that one.
func TestCustomGradingRubricChangesTheGrade(t *testing.T) {
	r := GradingRubric{
		Categories: []Category{
			{ID: "danger", Label: "Danger", Weight: 3, Facts: []Fact{{"bites", "Does it bite?", 4}, {"kills", "Does it kill?", 5}}},
			{ID: "size", Label: "Size", Weight: 1, Facts: []Fact{{"big", "Is it big?", 3}, {"wide", "Is it wide?", 2}}},
		},
		Floors:    []Floor{{"danger", 4, 5}},
		Risk:      RiskRules{High: []LevelRule{{"danger", 5}}, Medium: []LevelRule{{"danger", 4}, {"size", 3}}},
		Context:   ContextRules{Large: ContextRule{Rules: []LevelRule{{"size", 3}}}, Medium: ContextRule{ScopeEntriesOver: 1}},
		CodeFacts: CodeFactBindings{SeveralFiles: "wide", SharedCodeDependents: 2, LayerAreas: 3, CrossCuttingAreas: 5, TouchesSharedCode: "big"},
	}
	if errs := r.Validate(); len(errs) != 0 {
		t.Fatal(errs)
	}
	p := Piece{ID: "p", Scope: []string{"a/x.go", "b/y.go"}, Facts: r.NoFacts()}
	g := GradePiece(p, 0, r, nil)
	if g.Categories[1].Score != 2 || g.Categories[0].Score != 1 || g.Risk != RiskLow || g.Context != ContextMedium || g.Final != 1 {
		t.Fatalf("code fact wide should score size 2, two entries is medium context: %+v", g)
	}
	g = GradePiece(p, 2, r, nil) // two dependents: touches_shared_code is bound to big (3)
	if g.Categories[1].Score != 3 || g.Risk != RiskMedium || g.Context != ContextLarge {
		t.Fatalf("shared code: %+v", g)
	}
	p.Facts["bites"] = FactAnswer{Yes: true, Evidence: "e"}
	g = GradePiece(p, 0, r, nil)
	if g.Floor != 5 || g.Final != 5 || g.Risk != RiskMedium {
		t.Fatalf("the floor: %+v", g)
	}
	if errs := Validate(Graph{Pieces: []Piece{{ID: "a", Title: "A", Kind: KindBackend, Scope: []string{"x/y.go"}, Acceptance: []string{"ok"}, Facts: DefaultGrading().NoFacts()}}}, r); len(errs) == 0 {
		t.Fatal("a graph answering the shipped facts must not validate against another rubric")
	}
}

func TestWeightsFoldIntoACategoryRubric(t *testing.T) {
	r, unknown := DefaultGrading().WithWeights(Weights{"ambiguity": 2, "novelty": 1})
	if len(unknown) != 0 || r.Categories[0].Weight != 2 || r.Categories[1].Weight != 0 || r.Categories[6].Weight != 1 {
		t.Fatalf("%+v %v", r.Weights(), unknown)
	}
	if _, unknown := DefaultGrading().WithWeights(Weights{"ghost": 1}); !reflect.DeepEqual(unknown, []string{"ghost"}) {
		t.Fatalf("%v", unknown)
	}
	raw, _ := json.Marshal(DefaultGrading())
	var back GradingRubric
	if err := json.Unmarshal(raw, &back); err != nil || !reflect.DeepEqual(back, DefaultGrading()) {
		t.Fatalf("round trip: %v", err)
	}
}

func TestReviewWhenUsesTheConfiguredCategories(t *testing.T) {
	items := []ReviewItem{{ID: "perf", Question: "q", When: "latency_budget >= 3"}, {ID: "always", Question: "q"}}
	if errs := ValidateReviewItems(items, []string{"latency_budget"}); len(errs) != 0 {
		t.Fatal(errs)
	}
	if errs := strings.Join(ValidateReviewItems(items, []string{"security"}), "\n"); !strings.Contains(errs, `"latency_budget" is not a category`) {
		t.Fatalf("%s", errs)
	}
	low := Grade{Categories: []CategoryScore{{ID: "latency_budget", Score: 2}}}
	high := Grade{Categories: []CategoryScore{{ID: "latency_budget", Score: 4}}}
	if got := ReviewItemsFor(items, low); len(got) != 1 || got[0].ID != "always" {
		t.Fatalf("low: %+v", got)
	}
	if got := ReviewItemsFor(items, high); len(got) != 2 {
		t.Fatalf("high: %+v", got)
	}
	r := GradingRubric{Categories: []Category{{ID: "only", Label: "Only", Weight: 1, Facts: []Fact{{"f", "q", 2}}}}}
	for _, it := range ShippedReviewItemsFor(r) {
		if it.When != "" {
			t.Fatalf("a conditional shipped item stayed although its category is gone: %+v", it)
		}
	}
}

// A work item recorded before rubrics were files per use reads back to the same JSON, so its hash
// is unchanged: the fields added since are left out when empty.
func TestOldSnapshotKeepsItsHash(t *testing.T) {
	d := DefaultRubrics()
	old := struct {
		Grading   GradingRubric     `json:"grading"`
		Review    []ReviewItem      `json:"review"`
		Question  QuestionRubric    `json:"question"`
		Sensitive map[string]string `json:"sensitive_paths"`
		Library   []RubricDoc       `json:"library,omitempty"`
		Routing   string            `json:"routing_guide,omitempty"`
	}{d.Grading, d.Review, d.Question, d.Sensitive,
		[]RubricDoc{{ID: "style", Name: "Style", Markdown: "Be kind.", Checks: []RubricCheck{{Name: "lint", Script: "print(1)"}}}}, "Docs go to haiku."}
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	r, err := ParseRubrics(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	if r.JSON() != string(raw) {
		t.Fatalf("an old snapshot encodes differently:\n%s\n%s", raw, r.JSON())
	}
	sum := sha256.Sum256(raw)
	if r.Hash() != hex.EncodeToString(sum[:])[:12] {
		t.Fatal("the hash of an old snapshot changed")
	}
	if got := r.Checks(); len(got) != 1 || got[0].Name != "style/lint" || got[0].Script != "print(1)" {
		t.Fatalf("old checks: %+v", got)
	}
}

func TestChecksListOldChecksThenReviewScripts(t *testing.T) {
	r := DefaultRubrics()
	if len(r.Checks()) != 0 {
		t.Fatal("no checks by default")
	}
	r.Library = []RubricDoc{{ID: "style", Name: "Style", Checks: []RubricCheck{{Name: "lint", Script: "1"}}}}
	r.ReviewScripts = []RubricCheck{{Name: "tests", Script: "2"}, {Name: "vet", Script: "3"}}
	r.EstimatingScripts = []RubricCheck{{Name: "facts", Script: "4"}}
	r.RoutingScripts = []RubricCheck{{Name: "pick", Script: "5"}}
	var names []string
	for _, c := range r.Checks() {
		names = append(names, c.Name+"="+c.Script)
	}
	if got := strings.Join(names, ","); got != "style/lint=1,review/tests=2,review/vet=3" {
		t.Fatalf("checks: %s", got)
	}
	back, err := ParseRubrics(r.JSON())
	if err != nil || !reflect.DeepEqual(back, r) {
		t.Fatalf("the new fields do not round-trip: %v", err)
	}
	for _, key := range []string{`"review_scripts"`, `"estimating_scripts"`, `"routing_scripts"`} {
		if !strings.Contains(r.JSON(), key) {
			t.Errorf("%s missing", key)
		}
	}
}
