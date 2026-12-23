//go:build integration

package work

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// customRubrics are rubrics that share nothing with the shipped ones: one category with two facts, a
// floor, two question facts (one forces risky, one never matters) and a review item that applies
// only to the custom category.
func customRubrics() factory.Rubrics {
	return factory.Rubrics{
		Grading: factory.GradingRubric{
			Categories: []factory.Category{{ID: "danger", Label: "Danger", Description: "how dangerous", Weight: 1,
				Facts: []factory.Fact{{ID: "bites", Question: "Can it bite?", Level: 3}, {ID: "kills", Question: "Can it kill?", Level: 5}}}},
			Floors:    []factory.Floor{{Category: "danger", AtLeast: 5, Grade: 5}},
			Risk:      factory.RiskRules{High: []factory.LevelRule{{Category: "danger", AtLeast: 5}}, Medium: []factory.LevelRule{{Category: "danger", AtLeast: 3}}},
			Context:   factory.ContextRules{Large: factory.ContextRule{Rules: []factory.LevelRule{{Category: "danger", AtLeast: 5}}}, Medium: factory.ContextRule{ScopeEntriesOver: 3}},
			CodeFacts: factory.CodeFactBindings{SharedCodeDependents: 3, LayerAreas: 3, CrossCuttingAreas: 5},
		},
		Review: []factory.ReviewItem{{ID: "always", Question: "Is it right?", Required: true}, {ID: "careful", Question: "Was it careful?", Required: true, When: "danger >= 3"}},
		Question: factory.QuestionRubric{
			Facts: []factory.QuestionFact{
				{ID: "touches_prod", Question: "The answer touches production.", ForcesClass: "risky", Important: true},
				{ID: "nice_to_have", Question: "The answer is a nice to have only."},
			},
			NoneRule: factory.NoneRule{DefaultClass: "assumption"},
		},
		Sensitive: map[string]string{"secret/**": "kills"},
	}
}

// addWork saves a work item with the given rubrics (nil: from before rubrics were recorded).
func (f *svcFixture) addWork(t *testing.T, id string, r *factory.Rubrics) {
	t.Helper()
	w := store.Work{ID: id, Title: "T", Repo: "r", Objective: "do it", Autonomy: 5, PolicyJSON: Resolve(5).Marshal(), Phase: PhasePlanning, ManagerSession: "m-" + id}
	if r != nil {
		RecordRubrics(&w, *r)
	}
	if err := f.st.SaveWork(w); err != nil {
		t.Fatal(err)
	}
}

func TestRubricsOfAWorkItemWithoutARecordAreTheShippedOnes(t *testing.T) {
	f := newSvc(t, 5)
	w := f.work(t)
	if w.RubricsJSON != "" || w.RubricsHash != "" {
		t.Fatalf("an item from before rubrics were recorded has none: %+v", w)
	}
	if got := RubricsOf(w); !reflect.DeepEqual(got, factory.DefaultRubrics()) || RubricHashOf(w) != factory.DefaultRubrics().Hash() {
		t.Fatal("it uses the shipped rubrics")
	}
	if got := RubricsOf(store.Work{RubricsJSON: "{not json"}); !reflect.DeepEqual(got, factory.DefaultRubrics()) {
		t.Fatal("an unreadable record falls back to the shipped rubrics")
	}
}

// The prompt, the tool schemas and the gate of a work item come from its recorded rubrics; another
// item (here one without a record) keeps the shipped ones.
func TestPromptSchemasAndGateComeFromTheWorkItemsRubrics(t *testing.T) {
	f := newSvc(t, 5) // w1: shipped
	cr := customRubrics()
	f.addWork(t, "w2", &cr)
	w1, _ := f.st.GetWork("w1")
	w2, _ := f.st.GetWork("w2")
	if RubricHashOf(w2) != cr.Hash() || RubricHashOf(w1) == RubricHashOf(w2) {
		t.Fatalf("hashes: %s %s", RubricHashOf(w1), RubricHashOf(w2))
	}

	// The planner prompt.
	p1, p2 := ManagerPrompt(w1, Resolve(5)), ManagerPrompt(w2, Resolve(5))
	for _, want := range []string{"small_choices_only", "owner_preference_only", "irreversible_or_external"} {
		if !strings.Contains(p1, want) || strings.Contains(p2, want) {
			t.Errorf("%q: shipped prompt %v, custom prompt %v", want, strings.Contains(p1, want), strings.Contains(p2, want))
		}
	}
	for _, want := range []string{"bites (level 3): Can it bite?", "kills", "touches_prod", "nice_to_have", "danger scores 5 or more (grade 5)", "class assumption"} {
		if !strings.Contains(p2, want) {
			t.Errorf("custom prompt lacks %q", want)
		}
	}

	// The tool schemas served for the session.
	schema := func(w store.Work, tool string) string {
		for _, tl := range ToolsForRubrics(RoleManager, RubricsOf(w)) {
			if tl.Name == tool {
				raw, _ := json.Marshal(tl)
				return string(raw)
			}
		}
		t.Fatalf("no tool %s", tool)
		return ""
	}
	if g1, g2 := schema(w1, "submit_plan_graph"), schema(w2, "submit_plan_graph"); !strings.Contains(g1, "small_choices_only") || strings.Contains(g2, "small_choices_only") || !strings.Contains(g2, "bites") {
		t.Errorf("submit_plan_graph schemas:\n%s\n%s", g1, g2)
	}
	if a1, a2 := schema(w1, "answer_worker"), schema(w2, "answer_worker"); !strings.Contains(a1, "owner_preference_only") || strings.Contains(a2, "owner_preference_only") || !strings.Contains(a2, "touches_prod") || !strings.Contains(a2, "nice_to_have") {
		t.Errorf("answer_worker schemas:\n%s\n%s", a1, a2)
	}

	// The gate. w1 needs the shipped facts; w2 needs its own, and its fact forces risky.
	consult := func(workID string, n string) store.WorkEntry {
		c, _, err := f.st.AppendEntry(store.WorkEntry{WorkID: workID, Kind: KindConsult, FromRole: RoleWorker, ToRole: RoleManager, Body: "Which way?",
			Data: map[string]any{"kind": "ambiguity", "question": "Which way?", "piece": "p1"}, IdemKey: workID + n})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c1, c2 := consult("w1", "a"), consult("w2", "a")
	if _, err := f.Call("w2", RoleManager, "answer_worker", map[string]any{"consult_id": float64(c2.ID), "answer": "x", "class": "approach", "facts": factsWith()}, ""); err == nil ||
		!strings.Contains(err.Error(), "touches_prod") || !strings.Contains(err.Error(), "nice_to_have") {
		t.Fatalf("the shipped facts must not do for w2: %v", err)
	}
	if _, err := f.Call("w1", RoleManager, "answer_worker", map[string]any{"consult_id": float64(c1.ID), "answer": "x", "class": "approach", "facts": map[string]any{"touches_prod": true, "nice_to_have": false}}, ""); err == nil ||
		!strings.Contains(err.Error(), "adds_cost") {
		t.Fatalf("the custom facts must not do for w1: %v", err)
	}
	out, err := f.Call("w2", RoleManager, "answer_worker", map[string]any{"consult_id": float64(c2.ID), "answer": "x", "class": "approach", "facts": map[string]any{"touches_prod": true, "nice_to_have": false}}, "")
	if m, _ := out.(map[string]any); err != nil || m["status"] != "held" {
		t.Fatalf("touches_prod forces risky, which asks at level 5: %v %v", out, err)
	}
	if q := f.kinds2(t, "w2", KindOwnerQuestion); len(q) != 1 || q[0].Class != "risky" {
		t.Fatalf("%+v", q)
	}
	// A lookup with only the unimportant fact becomes an unimportant assumption: decided, not asked.
	c3 := consult("w2", "b")
	out, err = f.Call("w2", RoleManager, "answer_worker", map[string]any{"consult_id": float64(c3.ID), "answer": "x", "class": "none", "facts": map[string]any{"touches_prod": false, "nice_to_have": true}}, "")
	ans, answered, _ := f.st.AnswerOf(c3.ID)
	if m, _ := out.(map[string]any); err != nil || m["status"] != "sent" || !answered || ans.Data["effective_class"] != "assumption" || ans.Data["important"] != false {
		t.Fatalf("%v %v %+v", out, err, ans.Data)
	}
}

func (f *svcFixture) kinds2(t *testing.T, workID, kind string) []store.WorkEntry {
	t.Helper()
	es, err := f.st.EntriesOfKind(workID, kind)
	if err != nil {
		t.Fatal(err)
	}
	return es
}

func graphArgs(id string, facts map[string]any, scope ...string) map[string]any {
	return map[string]any{"graph": map[string]any{"pieces": []any{map[string]any{"id": id, "title": "Piece " + id, "kind": "backend", "model": "sonnet",
		"scope": toAny(scope), "acceptance": []any{"tests pass"}, "facts": facts}}}}
}

func toAny(in []string) []any {
	out := make([]any, len(in))
	for i, s := range in {
		out[i] = s
	}
	return out
}

func answers(ids []string, yes ...string) map[string]any {
	m := map[string]any{}
	for _, id := range ids {
		m[id] = map[string]any{"yes": false}
	}
	for _, id := range yes {
		m[id] = map[string]any{"yes": true, "evidence": "seen in the code"}
	}
	return m
}

// A new request is graded, validated and routed with its rubrics; a request created earlier is
// not touched by them: its graph records the hash of the rubrics it was graded with.
func TestGradingUsesTheWorkItemsRubricsAndRecordsTheirHash(t *testing.T) {
	f := newSvc(t, 5)
	env := newTestEnv(factory.Budget{})
	f.Routing = func(store.Work) RoutingEnv { return env }
	cr := customRubrics()
	f.addWork(t, "w2", &cr)
	for _, id := range []string{"w1", "w2"} {
		if _, err := f.Call(id, RoleManager, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	custom := cr
	// w1 refuses a graph that answers the custom facts, and lists the shipped ones it misses.
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", graphArgs("a", answers(custom.Grading.FactIDs(), "kills"), "pkg/a.go"), ""); err == nil ||
		!strings.Contains(err.Error(), `"kills" is not a fact of the rubric`) || !strings.Contains(err.Error(), "are not answered") {
		t.Fatalf("w1: %v", err)
	}
	// w2 refuses the shipped facts.
	if _, err := f.Call("w2", RoleManager, "submit_plan_graph", graphArgs("a", answers(factory.DefaultGrading().FactIDs(), "cross_cutting"), "pkg/a.go"), ""); err == nil ||
		!strings.Contains(err.Error(), `"cross_cutting" is not a fact of the rubric`) {
		t.Fatalf("w2: %v", err)
	}
	// Each accepts its own; w2's floor and risk follow its rules.
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", graphArgs("a", answers(factory.DefaultGrading().FactIDs(), "needs_new_tests"), "pkg/a.go"), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Call("w2", RoleManager, "submit_plan_graph", graphArgs("a", answers(custom.Grading.FactIDs(), "kills"), "pkg/a.go"), ""); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]struct {
		hash  string
		grade int
		risk  factory.Risk
	}{"w1": {factory.DefaultRubrics().Hash(), 1, factory.RiskLow}, "w2": {cr.Hash(), 5, factory.RiskHigh}} {
		gv, err := f.Graph(id)
		if err != nil || gv == nil {
			t.Fatalf("%s: %v", id, err)
		}
		if gv.RubricHash != want.hash || len(gv.Pieces) != 1 || gv.Pieces[0].Grade != want.grade || gv.Pieces[0].Risk != string(want.risk) {
			t.Errorf("%s: hash %s grade %d risk %s, want %+v", id, gv.RubricHash, gv.Pieces[0].Grade, gv.Pieces[0].Risk, want)
		}
	}
	// The sensitive path of the custom rubric sets its fact (kills, level 5) from the scope alone.
	if _, err := f.Call("w2", RoleManager, "submit_plan_graph", graphArgs("a", answers(custom.Grading.FactIDs()), "secret/x.go"), ""); err != nil {
		t.Fatal(err)
	}
	if gv, _ := f.Graph("w2"); gv.Pieces[0].Grade != 5 {
		t.Fatalf("sensitive path grade %d", gv.Pieces[0].Grade)
	}
}

// Review items apply by the categories of the work item's own grading rubric.
func TestReviewItemsFollowTheWorkItemsRubrics(t *testing.T) {
	f := newSvc(t, 5)
	cr := customRubrics()
	f.addWork(t, "w2", &cr)
	w2, _ := f.st.GetWork("w2")
	gx := &ExecGraph{Graph: factory.Graph{Pieces: []factory.Piece{{ID: "a", Review: []string{"check the docs"}}}}}
	row := func(score int) store.WorkPiece {
		raw, _ := json.Marshal(factory.Grade{Categories: []factory.CategoryScore{{ID: "danger", Score: score}}})
		return store.WorkPiece{ID: "a", GradeJSON: string(raw)}
	}
	ids := func(items []factory.ReviewItem) string {
		var s []string
		for _, it := range items {
			s = append(s, it.ID)
		}
		return strings.Join(s, ",")
	}
	if got := ids(f.pieceReviewItems(w2, gx, row(2))); got != "always,code_quality,tests_edge_cases,tests_regression,req-1" {
		t.Fatalf("low danger: %s", got)
	}
	if got := ids(f.pieceReviewItems(w2, gx, row(4))); got != "always,careful,code_quality,tests_edge_cases,tests_regression,req-1" {
		t.Fatalf("high danger: %s", got)
	}
	// The whole-change review uses the item's own review items when they have the shipped ids, else all of them.
	if got := ids(integrationItems(w2)); got != "always,careful,code_quality,tests_edge_cases,tests_regression" {
		t.Fatalf("integration: %s", got)
	}
	w1, _ := f.st.GetWork("w1")
	if got := ids(integrationItems(w1)); got != ids(factory.ApplyQualityBar(factory.IntegrationReviewItems(), MaxDial, MaxDial)) {
		t.Fatalf("shipped integration: %s", got)
	}
}

// legacyDecide is the gate as it was hard-coded before the question rubric was a setting.
func legacyDecide(class string, facts map[string]bool) (effective string, important bool) {
	effective = class
	for _, v := range facts {
		important = important || v
	}
	switch {
	case facts["irreversible_or_external"] || facts["security_relevant"]:
		effective = string(ClassRisky)
	case facts["changes_acceptance_or_scope"]:
		effective = string(ClassScope)
	case class == ClassNone && important:
		effective = string(ClassApproach)
		if facts["owner_preference_only"] {
			effective = string(ClassAssumption)
		}
	}
	return effective, important
}

// The shipped question rubric decides every combination of facts and stated class as the old
// hard-coded gate did, and the decision classes of the factory are the work package's classes.
func TestShippedQuestionRubricIsTheOldGate(t *testing.T) {
	var names []string
	for _, c := range Classes {
		names = append(names, string(c))
	}
	if !reflect.DeepEqual(names, factory.DecisionClasses) {
		t.Fatalf("factory.DecisionClasses %v must be work.Classes %v", factory.DecisionClasses, names)
	}
	q := factory.DefaultQuestionRubric()
	if !reflect.DeepEqual(q.FactIDs(), AnswerFacts) {
		t.Fatalf("%v", q.FactIDs())
	}
	for _, class := range append([]string{ClassNone}, names...) {
		for mask := 0; mask < 1<<len(AnswerFacts); mask++ {
			facts := map[string]bool{}
			for i, id := range AnswerFacts {
				facts[id] = mask&(1<<i) != 0
			}
			we, wi := legacyDecide(class, facts)
			if ge, gi := q.Decide(class, facts); ge != we || gi != wi {
				t.Fatalf("class %s facts %v: %s important=%v, want %s important=%v", class, facts, ge, gi, we, wi)
			}
		}
	}
}
