//go:build integration

package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/work"
)

func customGrading() factory.GradingRubric {
	return factory.GradingRubric{
		Categories: []factory.Category{{ID: "danger", Label: "Danger", Description: "how dangerous", Weight: 1,
			Facts: []factory.Fact{{ID: "bites", Question: "Can it bite?", Level: 3}, {ID: "kills", Question: "Can it kill?", Level: 5}}}},
		Floors:    []factory.Floor{{Category: "danger", AtLeast: 5, Grade: 5}},
		Risk:      factory.RiskRules{High: []factory.LevelRule{{Category: "danger", AtLeast: 5}}, Medium: []factory.LevelRule{{Category: "danger", AtLeast: 3}}},
		Context:   factory.ContextRules{Large: factory.ContextRule{Rules: []factory.LevelRule{{Category: "danger", AtLeast: 5}}}, Medium: factory.ContextRule{ScopeEntriesOver: 3}},
		CodeFacts: factory.CodeFactBindings{SeveralFiles: "bites", SharedCodeDependents: 3, LayerAreas: 3, CrossCuttingAreas: 5},
	}
}

func customQuestions() factory.QuestionRubric {
	return factory.QuestionRubric{
		Facts:    []factory.QuestionFact{{ID: "touches_prod", Question: "The answer touches production.", ForcesClass: "risky", Important: true}, {ID: "nice_to_have", Question: "A nice to have only."}},
		NoneRule: factory.NoneRule{DefaultClass: "assumption"},
	}
}

func TestRubricSettingsAPI(t *testing.T) {
	w := newWorkHarness(t)
	var r RoutingReply
	w.want(200, "GET", "/v1/work/routing", nil, &r)
	if !reflect.DeepEqual(r.GradingRubric, factory.DefaultGrading()) || !reflect.DeepEqual(r.GradingRubricDefault, factory.DefaultGrading()) ||
		!reflect.DeepEqual(r.QuestionRubric, factory.DefaultQuestionRubric()) || !reflect.DeepEqual(r.QuestionRubricDefault, factory.DefaultQuestionRubric()) ||
		!reflect.DeepEqual(r.Rubric, r.GradingRubric.Categories) || !reflect.DeepEqual(r.DecisionClasses, factory.DecisionClasses) ||
		r.Customized.GradingRubric || r.Customized.QuestionRubric || r.Customized.ReviewRubric || r.Customized.Weights {
		t.Fatalf("defaults: %+v", r.Customized)
	}

	// An invalid save lists every problem at once and changes nothing.
	bad := customGrading()
	bad.Categories[0].Weight = -1
	bad.Categories[0].Facts[0].Level = 7
	bad.CodeFacts.SpansLayers = "ghost"
	badQ := customQuestions()
	badQ.Facts[0].ForcesClass = "nope"
	badReview := []factory.ReviewItem{{ID: "x", Question: "q", When: "ghost >= 3"}}
	w.want(400, "POST", "/v1/work/routing", RoutingSaveRequest{GradingRubric: &bad, QuestionRubric: &badQ, ReviewRubric: &badReview}, nil)
	for _, want := range []string{"weight must be a number of 0 or more", "level must be 2 to 5, not 7", `names "ghost"`, `forces_class "nope"`, `"ghost" is not a category of the grading rubric`} {
		if !strings.Contains(w.errText(), want) {
			t.Errorf("the error lacks %q: %s", want, w.errText())
		}
	}
	w.want(200, "GET", "/v1/work/routing", nil, &r)
	if r.Customized.GradingRubric || r.Customized.QuestionRubric || r.Customized.ReviewRubric {
		t.Fatal("a rejected save must change nothing")
	}
	w.want(400, "POST", "/v1/work/routing", RoutingSaveRequest{Weights: &factory.Weights{"ghost": 1}, GradingRubric: ptr(customGrading())}, nil)
	if msg := w.errText(); !strings.Contains(msg, "ghost") {
		t.Fatalf("a weight for no category: %s", msg)
	}

	// A valid save takes effect, with the review rubric referring to the new category.
	review := []factory.ReviewItem{{ID: "right", Question: "Is it right?", Required: true}, {ID: "careful", Question: "Was it careful?", Required: true, When: "danger >= 3"}}
	cg, cq := customGrading(), customQuestions()
	r = RoutingReply{} // a map in r would be merged into, not replaced
	w.want(200, "POST", "/v1/work/routing", RoutingSaveRequest{GradingRubric: &cg, QuestionRubric: &cq, ReviewRubric: &review}, &r)
	if !r.Customized.GradingRubric || !r.Customized.QuestionRubric || !r.Customized.ReviewRubric || !reflect.DeepEqual(r.GradingRubric, cg) || !reflect.DeepEqual(r.QuestionRubric, cq) ||
		len(r.ReviewRubric) != 2 || len(r.Rubric) != 1 || r.Weights["danger"] != 1 || len(r.Weights) != 1 || len(r.SensitivePaths) != 0 {
		t.Fatalf("saved: %+v %+v %d %d %v %v", r.Customized, r.Weights, len(r.Rubric), len(r.SensitivePaths), reflect.DeepEqual(r.GradingRubric, cg), reflect.DeepEqual(r.QuestionRubric, cq))
	}
	// The shipped defaults stay available for Reset.
	if !reflect.DeepEqual(r.GradingRubricDefault, factory.DefaultGrading()) || len(r.ReviewRubricDefault) != len(factory.ShippedReviewItems()) {
		t.Fatal("defaults are still the shipped ones")
	}

	// Weights now edit the rubric's categories.
	w.want(200, "POST", "/v1/work/routing", RoutingSaveRequest{Weights: &factory.Weights{"danger": 2}}, &r)
	if r.GradingRubric.Categories[0].Weight != 2 || r.Customized.Weights != true {
		t.Fatalf("%+v", r.GradingRubric.Categories)
	}

	// The simulator grades with the configured rubric.
	var sim RoutingSimulateReply
	w.want(200, "POST", "/v1/work/routing/simulate", RoutingSimulateRequest{Kind: "backend", Facts: map[string]bool{"kills": true}}, &sim)
	if sim.Grade == nil || sim.Grade.Final != 5 || sim.Request.Risk != "high" || sim.Request.Context != "large" || len(sim.Grade.Categories) != 1 {
		t.Fatalf("%+v", sim)
	}
	w.want(400, "POST", "/v1/work/routing/simulate", RoutingSimulateRequest{Facts: map[string]bool{"cross_cutting": true}}, nil)

	// Resetting one part leaves the others.
	w.want(200, "POST", "/v1/work/routing", RoutingSaveRequest{Reset: []string{"question_rubric"}}, &r)
	if r.Customized.QuestionRubric || !r.Customized.GradingRubric || !r.Customized.ReviewRubric {
		t.Fatalf("%+v", r.Customized)
	}
	// Dropping the grading rubric while the review rubric names its category is refused, and the
	// error says which item.
	w.want(400, "POST", "/v1/work/routing", RoutingSaveRequest{Reset: []string{"grading_rubric"}}, nil)
	if msg := w.errText(); !strings.Contains(msg, `item "careful"`) {
		t.Fatalf("%s", msg)
	}
	w.want(200, "POST", "/v1/work/routing", RoutingSaveRequest{Reset: []string{"grading_rubric", "review_rubric"}}, &r)
	if r.Customized.GradingRubric || r.Customized.ReviewRubric || !reflect.DeepEqual(r.GradingRubric, factory.DefaultGrading()) {
		t.Fatalf("%+v", r.Customized)
	}
	w.want(200, "POST", "/v1/work/routing", RoutingSaveRequest{Reset: []string{"all"}}, &r)
	if r.Customized.GradingRubric || r.Customized.QuestionRubric || r.Customized.ReviewRubric || r.Customized.Weights {
		t.Fatalf("%+v", r.Customized)
	}
}

// errText is the message of the last error reply.
func (w *workHarness) errText() string {
	var b struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal([]byte(w.lastBody), &b)
	return b.Error
}

func ptr[T any](v T) *T { return &v }

// toolsOf asks the daemon for the tool list of a work session, as `guild work-mcp` does, and
// returns every tool as JSON text by name.
func (w *workHarness) toolsOf(sessionID string) map[string]string {
	w.t.Helper()
	tok, _ := os.ReadFile(filepath.Join(paths.StateDir(), "work-token-"+sessionID))
	var reply WorkToolsReply
	w.want(200, "POST", "/v1/work/tools", WorkToolsRequest{Session: sessionID, Token: strings.TrimSpace(string(tok))}, &reply)
	out := map[string]string{}
	for _, tl := range reply.Tools {
		raw, _ := json.Marshal(tl)
		out[tl.Name] = string(raw)
	}
	return out
}

// Editing the settings changes the requests created afterwards and no request that exists: its
// prompt, its tool schemas, its grading, its gate and its graph's recorded hash stay what they were.
func TestARequestKeepsTheRubricsItWasCreatedWith(t *testing.T) {
	w := newWorkHarness(t)
	idA, mgrA := w.plannedWork(5)
	a := w.detail(idA)
	if !a.Rubrics.Shipped || a.Rubrics.Differs || a.Rubrics.Hash != factory.DefaultRubrics().Hash() || a.Rubrics.Hash != a.Rubrics.CurrentHash {
		t.Fatalf("a request created with the shipped rubrics: %+v", a.Rubrics)
	}

	cg, cq := customGrading(), customQuestions()
	w.want(200, "POST", "/v1/work/routing", RoutingSaveRequest{GradingRubric: &cg, QuestionRubric: &cq}, nil)
	idB, mgrB := w.plannedWork(5)

	a, b := w.detail(idA), w.detail(idB)
	if !a.Rubrics.Differs || !a.Rubrics.Shipped || a.Rubrics.Hash != factory.DefaultRubrics().Hash() || a.Rubrics.CurrentHash == a.Rubrics.Hash {
		t.Fatalf("A must say it differs from the settings now: %+v", a.Rubrics)
	}
	if b.Rubrics.Differs || b.Rubrics.Shipped || b.Rubrics.Hash != b.Rubrics.CurrentHash || b.Rubrics.Hash == a.Rubrics.Hash {
		t.Fatalf("B was created with the settings now: %+v", b.Rubrics)
	}

	// The tool schemas served for each session.
	ta, tb := w.toolsOf(mgrA), w.toolsOf(mgrB)
	if !strings.Contains(ta["submit_plan_graph"], "small_choices_only") || strings.Contains(ta["submit_plan_graph"], "bites") ||
		!strings.Contains(ta["answer_worker"], "owner_preference_only") || strings.Contains(ta["answer_worker"], "touches_prod") {
		t.Errorf("A's tools must be the shipped ones:\n%s\n%s", ta["submit_plan_graph"], ta["answer_worker"])
	}
	if strings.Contains(tb["submit_plan_graph"], "small_choices_only") || !strings.Contains(tb["submit_plan_graph"], "bites") ||
		strings.Contains(tb["answer_worker"], "owner_preference_only") || !strings.Contains(tb["answer_worker"], "touches_prod") {
		t.Errorf("B's tools must be the configured ones:\n%s\n%s", tb["submit_plan_graph"], tb["answer_worker"])
	}
	w.want(403, "POST", "/v1/work/tools", WorkToolsRequest{Session: mgrB, Token: "wrong"}, nil)

	// The planner prompts, built from the stored rows.
	wkA, _ := w.srv.store.GetWork(idA)
	wkB, _ := w.srv.store.GetWork(idB)
	pa, pb := work.ManagerPrompt(wkA, work.Resolve(5)), work.ManagerPrompt(wkB, work.Resolve(5))
	if !strings.Contains(pa, "small_choices_only") || strings.Contains(pa, "touches_prod") || strings.Contains(pb, "small_choices_only") || !strings.Contains(pb, "touches_prod") {
		t.Error("the planner prompts must follow each request's rubrics")
	}

	// Grading: A still takes the shipped facts, B the configured ones, and each graph records its hash.
	res := w.mustTool(mgrA, "submit_plan_graph", graphArg(t, testPiece("a", 3, "pkg/a/**")), "")
	if res["status"] != "stored" || res["plan_grade"] != float64(3) {
		t.Fatalf("A: %v", res)
	}
	if code, _ := w.tool(mgrB, "submit_plan_graph", graphArg(t, testPiece("a", 3, "pkg/a/**")), ""); code == 200 || !strings.Contains(w.errText(), "is not a fact of the rubric") {
		t.Fatalf("B must refuse the shipped facts: %d %s", code, w.errText())
	}
	piece := map[string]any{"id": "a", "title": "A", "kind": "backend", "scope": []any{"pkg/a/**"}, "acceptance": []any{"go test passes"},
		"facts": map[string]any{"bites": map[string]any{"yes": false}, "kills": map[string]any{"yes": true, "evidence": "it does"}}}
	res = w.mustTool(mgrB, "submit_plan_graph", map[string]any{"graph": map[string]any{"pieces": []any{piece}}}, "")
	if res["status"] != "stored" || res["plan_grade"] != float64(5) {
		t.Fatalf("B: %v", res)
	}
	if ga, gb := w.detail(idA).Graph, w.detail(idB).Graph; ga == nil || gb == nil || ga.RubricHash != a.Rubrics.Hash || gb.RubricHash != b.Rubrics.Hash {
		t.Fatalf("each graph records the hash of its rubrics: %+v %+v", ga, gb)
	}
}
