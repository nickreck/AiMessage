//go:build integration

package daemon

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/forecast"
	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/usage"
)

// gradeFacts are the true facts that give a piece, with a scope that adds no code facts beyond
// "more than one file", the grade shown (1 to 5). Risk comes out low for 1 and 2, medium for 3
// and 4 and high for 5; context is small, small, medium, medium and large.
var gradeFacts = map[int][]string{
	1: nil,
	2: {"small_choices_only", "variation_of_existing_pattern", "needs_new_tests"},
	3: {"details_need_judgement", "touches_shared_code", "handles_untrusted_input", "changes_public_api_or_cli", "uses_paid_api_or_tokens", "on_hot_path",
		"combines_patterns_newly", "needs_harness_or_fixtures"},
	4: {"design_choices_remain", "touches_shared_code", "handles_untrusted_input", "changes_public_api_or_cli", "changes_billing_budget_or_pricing",
		"changes_concurrency_or_locking", "new_mechanism", "needs_real_processes_timing_or_network"},
	5: {"goal_has_open_questions", "cross_cutting", "handles_secrets_or_credentials", "irreversible_or_publishes_outside", "unbounded_spend_possible",
		"timing_sensitive", "no_precedent", "only_manual_or_judgement"},
}

// testPiece is a valid piece that grades to the given grade (1 to 5).
func testPiece(id string, grade int, scope string, deps ...string) factory.Piece {
	// Nothing routes a piece without a choice, so the master's choice stands in for a routing rubric's:
	// haiku for the easy grades, sonnet for the middle ones and opus for the hardest.
	models := map[int]string{1: "haiku", 2: "haiku", 3: "sonnet", 4: "sonnet", 5: "opus"}
	p := factory.Piece{
		ID: id, Title: "Piece " + id, Kind: factory.KindBackend, Scope: []string{scope}, Acceptance: []string{"go test ./... passes"},
		DependsOn: deps, Facts: factory.NoFacts(), Model: models[grade],
	}
	for _, f := range gradeFacts[grade] {
		p.Facts[f] = factory.FactAnswer{Yes: true, Evidence: "seen in the test"}
	}
	return p
}

// graphArg turns pieces into the argument of submit_plan_graph, as the MCP client sends it.
func graphArg(t *testing.T, pieces ...factory.Piece) map[string]any {
	t.Helper()
	raw, err := json.Marshal(map[string]any{"graph": factory.Graph{Pieces: pieces}})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// plannedWork is a work item with a plan written, ready for a graph.
func (w *workHarness) plannedWork(level int) (id, mgr string) {
	w.t.Helper()
	d := w.createWork(func(r *WorkCreateRequest) { r.Autonomy = level })
	id, mgr = d.Work.ID, d.Work.ManagerSession
	w.mustTool(mgr, "update_plan", map[string]any{"body": handoffPlan, "change_note": "draft"}, "")
	return id, mgr
}

func entriesOfKind(list []store.WorkEntry, kind string) []store.WorkEntry {
	var out []store.WorkEntry
	for _, e := range list {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

func TestSubmitPlanGraphRoutesPiecesAndShowsTheEstimateBeforeApproval(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.plannedWork(5)

	res := w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 1, "pkg/a/**"), testPiece("b", 4, "pkg/b/**", "a")), "")
	if res["status"] != "stored" || res["plan_grade"] != float64(4) || res["unchanged"] != false {
		t.Fatalf("reply: %v", res)
	}
	pieces, _ := res["pieces"].([]any)
	if len(pieces) != 2 {
		t.Fatalf("pieces: %v", res)
	}
	a, b := pieces[0].(map[string]any), pieces[1].(map[string]any)
	if a["model"] != "haiku" || a["effort"] != "" || a["tier"] != float64(1) || b["model"] != "sonnet" || b["tier"] != float64(4) {
		t.Fatalf("routes: %v", pieces)
	}

	// The ledger has one routing entry per piece and the graded plan.
	entries := w.entriesOf(id)
	routing, graded := entriesOfKind(entries, "routing"), entriesOfKind(entries, "plan_graded")
	if len(routing) != 2 || len(graded) != 1 {
		t.Fatalf("ledger: %d routing, %d graded", len(routing), len(graded))
	}
	r0 := routing[0].Data
	if r0["piece"] != "a" || r0["model"] != "haiku" || r0["tier"] != float64(1) || r0["reason"] == "" || r0["inputs"] == nil || r0["considered"] == nil {
		t.Fatalf("routing data: %v", r0)
	}
	if graded[0].Data["plan_grade"] != float64(4) || graded[0].Data["estimate_high_usd"].(float64) <= graded[0].Data["estimate_low_usd"].(float64) {
		t.Fatalf("plan_graded data: %v", graded[0].Data)
	}

	// The owner sees the cost in the approval request.
	w.mustTool(mgr, "submit_plan", nil, "")
	d := w.detail(id)
	if len(d.OpenItems) != 1 || d.OpenItems[0].Kind != "approval_request" {
		t.Fatalf("open items: %+v", d.OpenItems)
	}
	data := d.OpenItems[0].Data
	if data["plan_grade"] != float64(4) || data["estimate_low_usd"].(float64) <= 0 || data["estimate_high_usd"].(float64) <= data["estimate_low_usd"].(float64) {
		t.Fatalf("approval data lacks the estimate: %v", data)
	}
	if d.Graph == nil || d.PlanGrade != 4 || len(d.Graph.Pieces) != 2 || d.Graph.Pieces[1].Model != "sonnet" || d.Graph.Pieces[1].Assignment == nil ||
		d.Graph.Pieces[1].Assignment.Reason == "" || d.Graph.Pieces[1].EstHighUSD <= 0 || d.Graph.Version != 1 {
		t.Fatalf("detail graph: %+v", d.Graph)
	}
	var g WorkGraphReply
	w.want(200, "GET", "/v1/work/"+id+"/graph", nil, &g)
	if g.Graph == nil || g.Graph.PlanGrade != 4 || g.Graph.EstHighMicros != d.Graph.EstHighMicros {
		t.Fatalf("graph endpoint: %+v", g.Graph)
	}
	st := w.mustTool(mgr, "get_work_state", nil, "")
	if st["graph"] == nil {
		t.Fatalf("get_work_state lacks the graph: %v", st)
	}
}

func TestSubmitPlanNeedsAGraphAndAGraphResubmittedAfterwardsRefreshesTheEstimate(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.plannedWork(5)
	code, _ := w.tool(mgr, "submit_plan", nil, "")
	if code != 400 || !strings.Contains(w.lastBody, "grade and slice the plan with submit_plan_graph first; a small change is one piece") {
		t.Fatalf("submit_plan without a graph: %d %s", code, w.lastBody)
	}
	if len(w.detail(id).OpenItems) != 0 {
		t.Fatal("nothing may be asked of the owner without a graph")
	}
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 3, "pkg/a/**")), "")
	w.mustTool(mgr, "submit_plan", nil, "")
	data := w.detail(id).OpenItems[0].Data
	if data["plan_grade"] != float64(3) || data["estimate_high_usd"] == nil {
		t.Fatalf("estimate missing: %v", data)
	}
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 4, "pkg/a/**")), "")
	if data = w.detail(id).OpenItems[0].Data; data["plan_grade"] != float64(4) {
		t.Fatalf("estimate not refreshed: %v", data)
	}
}

func TestInvalidGraphReturnsEveryErrorAndStoresNothing(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.plannedWork(5)
	bad1 := testPiece("a", 3, "pkg/x/**")
	bad1.Acceptance = nil
	bad2 := testPiece("b", 3, "pkg/x/y.go")
	bad2.DependsOn = []string{"ghost"}
	delete(bad2.Facts, "no_precedent")
	bad2.Facts["made_up"] = factory.FactAnswer{}
	bad2.Facts["new_mechanism"] = factory.FactAnswer{Yes: true}
	code, _ := w.tool(mgr, "submit_plan_graph", graphArg(t, bad1, bad2), "")
	if code == 200 {
		t.Fatal("an invalid graph must be an error")
	}
	body := w.lastBody
	for _, want := range []string{"acceptance is empty", "not answered: no_precedent", "made_up\\", "new_mechanism is yes but has no evidence", "unknown piece", "scopes overlap"} {
		if !strings.Contains(body, want) {
			t.Errorf("error lacks %q: %s", want, body)
		}
	}
	var g WorkGraphReply
	w.want(200, "GET", "/v1/work/"+id+"/graph", nil, &g)
	if g.Graph != nil {
		t.Fatalf("nothing may be stored: %+v", g.Graph)
	}
	if n := len(entriesOfKind(w.entriesOf(id), "routing")); n != 0 {
		t.Fatalf("%d routing entries for an invalid graph", n)
	}
	// A graph argument that is not a graph is refused too.
	if code, _ := w.tool(mgr, "submit_plan_graph", map[string]any{}, ""); code == 200 {
		t.Fatal("no graph")
	}
	// Before a plan exists there is nothing to slice.
	d := w.createWork()
	if code, _ := w.tool(d.Work.ManagerSession, "submit_plan_graph", graphArg(t, testPiece("a", 1, "x/**")), ""); code == 200 {
		t.Fatal("a graph needs a plan")
	}
}

func TestResubmittingTheSameGraphIsIdempotent(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.plannedWork(5)
	arg := graphArg(t, testPiece("a", 2, "pkg/a/**"), testPiece("b", 3, "pkg/b/**"))
	w.mustTool(mgr, "submit_plan_graph", arg, "")
	before := len(w.entriesOf(id))
	res := w.mustTool(mgr, "submit_plan_graph", arg, "")
	if res["unchanged"] != true || len(w.entriesOf(id)) != before {
		t.Fatalf("resubmitting wrote entries: %v (%d -> %d)", res, before, len(w.entriesOf(id)))
	}
	// A changed graph for the same plan version replaces the stored one.
	res = w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 5, "pkg/a/**")), "")
	if res["unchanged"] != false || res["plan_grade"] != float64(5) {
		t.Fatalf("%v", res)
	}
	if d := w.detail(id); len(d.Graph.Pieces) != 1 || d.PlanGrade != 5 {
		t.Fatalf("%+v", d.Graph)
	}
}

func TestGraphAndRoutingSurviveADaemonRestart(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.plannedWork(5)
	arg := graphArg(t, testPiece("a", 2, "pkg/a/**"), testPiece("b", 4, "pkg/b/**"))
	w.mustTool(mgr, "submit_plan_graph", arg, "")
	w.want(200, "POST", "/v1/work/"+id+"/pieces/b/route", WorkPieceRouteRequest{Model: "opus", Effort: "high"}, nil)
	before := w.detail(id)
	nEntries := len(w.entriesOf(id))

	w.restart(t)
	after := w.detail(id)
	if after.Graph == nil || len(after.Graph.Pieces) != 2 || after.PlanGrade != before.PlanGrade {
		t.Fatalf("graph lost over a restart: %+v", after.Graph)
	}
	for i, p := range after.Graph.Pieces {
		q := before.Graph.Pieces[i]
		if p.Model != q.Model || p.Effort != q.Effort || p.Tier != q.Tier || p.EstHighMicros != q.EstHighMicros || p.Overridden != q.Overridden {
			t.Fatalf("piece %s changed over a restart: %+v vs %+v", p.ID, p, q)
		}
	}
	if !after.Graph.Pieces[1].Overridden || after.Graph.Pieces[1].Model != "opus" {
		t.Fatalf("the override is lost: %+v", after.Graph.Pieces[1])
	}
	// Submitting the same graph to the restarted daemon changes nothing, and keeps the override.
	mgr = after.Work.ManagerSession
	res := w.mustTool(mgr, "submit_plan_graph", arg, "")
	if res["unchanged"] != true || len(w.entriesOf(id)) != nEntries {
		t.Fatalf("not idempotent across a restart: %v", res)
	}
}

func TestOwnerOverrideIsRecordedAndRespected(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.plannedWork(5)
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 2, "pkg/a/**"), testPiece("b", 2, "pkg/b/**")), "")

	var d WorkDetail
	w.want(200, "POST", "/v1/work/"+id+"/pieces/a/route", WorkPieceRouteRequest{Model: "opus", Effort: "high"}, &d)
	a := d.Graph.Pieces[0]
	if !a.Overridden || a.Model != "opus" || a.Effort != "high" || a.Tier != 2 || a.EstHighUSD <= d.Graph.Pieces[1].EstHighUSD || a.Assignment == nil || !a.Assignment.Overridden {
		t.Fatalf("override: %+v", a)
	}
	if d.Graph.Pieces[1].Overridden {
		t.Fatal("only the chosen piece is overridden")
	}
	routing := entriesOfKind(w.entriesOf(id), "routing")
	last := routing[len(routing)-1]
	if last.FromRole != "owner" || last.Data["overridden"] != true || last.Data["model"] != "opus" || last.Data["previous"] == nil {
		t.Fatalf("override entry: %+v", last)
	}
	// The planner re-slicing the plan does not undo the owner's choice.
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 1, "pkg/a/**"), testPiece("b", 2, "pkg/b/**")), "")
	if p := w.detail(id).Graph.Pieces[0]; !p.Overridden || p.Model != "opus" || p.Effort != "high" || p.Grade != 1 {
		t.Fatalf("resubmitted graph lost the override: %+v", p)
	}
	// Bad overrides.
	w.want(400, "POST", "/v1/work/"+id+"/pieces/a/route", WorkPieceRouteRequest{Model: "no-such-model"}, nil)
	w.want(400, "POST", "/v1/work/"+id+"/pieces/a/route", WorkPieceRouteRequest{Model: "haiku", Effort: "extreme"}, nil)
	w.want(400, "POST", "/v1/work/"+id+"/pieces/zzz/route", WorkPieceRouteRequest{Model: "haiku"}, nil)
	w.want(400, "POST", "/v1/work/"+id+"/pieces/a/route", WorkPieceRouteRequest{}, nil)
	// A work item with no graph refuses.
	other := w.createWork()
	w.want(409, "POST", "/v1/work/"+other.Work.ID+"/pieces/a/route", WorkPieceRouteRequest{Model: "haiku"}, nil)
}

func TestEachBuilderRunsOnTheRoutedModelOfItsPiece(t *testing.T) {
	w := newWorkHarness(t)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_worker_model", Value: "haiku"}, nil)
	id, mgr := w.plannedWork(5)
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("easy", 1, "pkg/a/**"), testPiece("hard", 4, "pkg/b/**")), "")
	w.mustTool(mgr, "submit_plan", nil, "")
	w.want(200, "POST", "/v1/work/"+id+"/approve", WorkApproveRequest{Version: 1}, nil)
	hard := w.waitPiece(id, "hard", "building")
	easy := w.waitPiece(id, "easy", "building")
	if hard.Model != "sonnet" || easy.Model != "haiku" {
		t.Fatalf("each piece uses its own route, not work_worker_model: %+v %+v", easy, hard)
	}
	waitFor(t, "both builders launched", func() bool { return len(w.builderLaunches()) >= 2 })
	var hardArgv string
	for _, l := range w.builderLaunches() {
		if strings.Contains(l, `Piece "hard"`) {
			hardArgv = l
		}
	}
	if !strings.Contains(hardArgv, "--model sonnet") || strings.Contains(hardArgv, "--model haiku") {
		t.Fatalf("builder argv: %s", hardArgv)
	}
}

func TestBuilderRespectsAnOverrideAndWorkWithoutAGraphKeepsTheSingleWorker(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.plannedWork(5)
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("only", 2, "pkg/a/**")), "")
	w.want(200, "POST", "/v1/work/"+id+"/pieces/only/route", WorkPieceRouteRequest{Model: "opus", Effort: "medium"}, nil)
	w.mustTool(mgr, "submit_plan", nil, "")
	w.want(200, "POST", "/v1/work/"+id+"/approve", WorkApproveRequest{Version: 1}, nil)
	if p := w.waitPiece(id, "only", "building"); p.Model != "opus" || p.Effort != "medium" {
		t.Fatalf("override: %s/%s", p.Model, p.Effort)
	}
	// The owner's choice cannot be changed once the piece is being built.
	w.want(409, "POST", "/v1/work/"+id+"/pieces/only/route", WorkPieceRouteRequest{Model: "haiku"}, nil)

	// No graph: the old work_worker_* setting applies.
	w2 := newWorkHarness(t)
	w2.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_worker_model", Value: "haiku"}, nil)
	id2, _ := w2.handOff(1)
	if row := w2.waitWorker(id2); row.Model != "haiku" {
		t.Fatalf("fallback: %s", row.Model)
	}
}

func TestPiecesBlockedByRateLimitsBecomeAnOwnerDecision(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.plannedWork(5)
	w.srv.limits.set("claude", usage.Limits{"claude/5h": {UsedPercent: 100, ResetsAt: time.Now().Add(time.Hour), At: time.Now()}})
	res := w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 3, "pkg/a/**")), "")
	if res["blocked"] != float64(1) {
		t.Fatalf("%v", res)
	}
	d := w.detail(id)
	p := d.Graph.Pieces[0]
	if p.Status != "blocked" || !strings.Contains(p.BlockedReason, "rate limited") || p.Model != "" {
		t.Fatalf("%+v", p)
	}
	var question *store.WorkEntry
	for i := range d.OpenItems {
		if d.OpenItems[i].Kind == "owner_question" && d.OpenItems[i].Data["kind"] == "piece_blocked" {
			question = &d.OpenItems[i]
		}
	}
	if question == nil || question.Data["piece"] != "a" {
		t.Fatalf("no decision for the blocked piece: %+v", d.OpenItems)
	}
	// Resubmitting does not ask twice; once the limit passes the question is withdrawn.
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 3, "pkg/a/**")), "")
	if n := len(w.detail(id).OpenItems); n != 1 {
		t.Fatalf("%d open items", n)
	}
	w.srv.limits.set("claude", usage.Limits{})
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 3, "pkg/a/**")), "")
	if d = w.detail(id); d.Graph.Pieces[0].Status != "planned" || len(d.OpenItems) != 0 {
		t.Fatalf("not unblocked: %+v / %+v", d.Graph.Pieces[0], d.OpenItems)
	}
}

func TestPlannerIsSelectablePerRequestAndFromSettings(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork(func(r *WorkCreateRequest) { r.ManagerModel, r.PlannerModel, r.PlannerEffort = "", "sonnet", "high" })
	if d.PlannerModel != "sonnet" || d.PlannerEffort != "high" {
		t.Fatalf("planner: %q/%q", d.PlannerModel, d.PlannerEffort)
	}
	waitFor(t, "the planner launches on its model", func() bool {
		for _, l := range w.roLaunches() {
			if strings.Contains(l, "--model sonnet") && strings.Contains(l, "--effort high") && strings.Contains(l, "You are the manager") {
				return true
			}
		}
		return false
	})

	// The settings default: work_planner_model, else the older work_manager_model.
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_manager_model", Value: "haiku"}, nil)
	if d = w.createWork(func(r *WorkCreateRequest) { r.ManagerModel = "" }); d.PlannerModel != "haiku" {
		t.Fatalf("the old setting still works: %q", d.PlannerModel)
	}
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_planner_model", Value: "opus"}, nil)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_planner_effort", Value: "low"}, nil)
	if d = w.createWork(func(r *WorkCreateRequest) { r.ManagerModel = "" }); d.PlannerModel != "opus" || d.PlannerEffort != "low" {
		t.Fatalf("the planner setting wins: %q/%q", d.PlannerModel, d.PlannerEffort)
	}
	// The older request fields are still accepted, and the planner fields win over them.
	if d = w.createWork(func(r *WorkCreateRequest) { r.ManagerModel = "sonnet" }); d.PlannerModel != "sonnet" {
		t.Fatalf("manager_model alias: %q", d.PlannerModel)
	}
	if d = w.createWork(func(r *WorkCreateRequest) { r.ManagerModel, r.PlannerModel = "sonnet", "haiku" }); d.PlannerModel != "haiku" {
		t.Fatalf("planner_model wins: %q", d.PlannerModel)
	}
	// Not a Claude model, and a bad effort, are refused clearly.
	var errBody map[string]any
	w.want(400, "POST", "/v1/work", WorkCreateRequest{Repo: w.repo, Objective: "x", PlannerModel: "grok-4"}, &errBody)
	if msg, _ := errBody["error"].(string); !strings.Contains(msg, "Claude") {
		t.Fatalf("%v", errBody)
	}
	w.want(400, "POST", "/v1/work", WorkCreateRequest{Repo: w.repo, Objective: "x", PlannerEffort: "extreme"}, nil)
	w.want(400, "POST", "/v1/settings", SettingRequest{Key: "work_planner_effort", Value: "extreme"}, nil)
}

func TestRoutingSettingsAPI(t *testing.T) {
	w := newWorkHarness(t)
	var r RoutingReply
	w.want(200, "GET", "/v1/work/routing", nil, &r)
	def := factory.DefaultConfig()
	if r.Customized.Weights || !reflect.DeepEqual(r.Weights, def.Grading.Weights()) || len(r.Models) < 4 || len(r.Kinds) != 8 || len(r.SensitivePaths) == 0 {
		t.Fatalf("defaults: %+v", r)
	}
	if strings.Contains(w.lastBody, `"table"`) || strings.Contains(w.lastBody, `"estimates"`) {
		t.Fatalf("the routing table and the cost numbers are not settings any more: %s", w.lastBody)
	}
	var haiku RoutingModel
	for _, m := range r.Models {
		if m.Model == "haiku" {
			haiku = m
		}
	}
	if !haiku.Installed || haiku.Tool != "claude" || !strings.HasPrefix(haiku.Resolved, "claude-haiku") || haiku.InputPerM <= 0 {
		t.Fatalf("haiku: %+v", haiku)
	}

	// Unknown parts to reset, and bad weights, are rejected and change nothing.
	w.want(400, "POST", "/v1/work/routing", RoutingSaveRequest{Reset: []string{"bogus"}}, nil)
	w.want(400, "POST", "/v1/work/routing", RoutingSaveRequest{Reset: []string{"table"}}, nil)
	w.want(400, "POST", "/v1/work/routing", RoutingSaveRequest{Weights: &factory.Weights{}}, nil)
	w.want(200, "GET", "/v1/work/routing", nil, &r)
	if r.Customized.Weights {
		t.Fatal("a rejected save must change nothing")
	}

	r = RoutingReply{} // a reply decoded into an old one would merge the maps
	w.want(200, "POST", "/v1/work/routing", RoutingSaveRequest{Weights: &factory.Weights{"blast_radius": 1}, SensitivePaths: map[string]string{"docs/**": "changes_public_api_or_cli"}}, &r)
	if !r.Customized.Weights || !r.Customized.SensitivePaths || len(r.SensitivePaths) != 1 {
		t.Fatalf("%+v", r.Customized)
	}
	// The review rubric is shown with its shipped default, and tells when it is customised.
	if r.Customized.ReviewRubric || len(r.ReviewRubric) == 0 || len(r.ReviewRubric) != len(r.ReviewRubricDefault) {
		t.Fatalf("review rubric by default: %+v", r.ReviewRubric)
	}
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_review_rubric", Value: `[{"id":"only","question":"Is it right?","required":true}]`}, nil)
	w.want(200, "GET", "/v1/work/routing", nil, &r)
	if !r.Customized.ReviewRubric || len(r.ReviewRubric) != 1 || len(r.ReviewRubricDefault) < 2 {
		t.Fatalf("custom review rubric: %+v", r)
	}
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_review_rubric", Value: "null"}, nil)
	w.want(200, "POST", "/v1/work/routing", RoutingSaveRequest{Reset: []string{"all"}}, &r)
	if r.Customized.Weights || r.Customized.SensitivePaths {
		t.Fatalf("reset: %+v", r.Customized)
	}
}

// pickScript adds a routing script that prints stdout for the one piece the simulation is about.
func (w *workHarness) pickScript(name, stdout string) {
	w.t.Helper()
	w.want(200, "POST", "/v1/rubrics/routing", RubricFileCreate{File: name + ".py", Content: "cat > /dev/null\necho '" + stdout + "'\n"}, nil)
}

// The routing scripts that are on choose the builder of a simulated piece, and nothing else does.
func TestRoutingSimulate(t *testing.T) {
	w := newWorkHarness(t)
	fakePython(t, filepath.Join(w.home, "bin"))
	var sim RoutingSimulateReply
	w.want(200, "POST", "/v1/work/routing/simulate", RoutingSimulateRequest{Kind: "infra", Grade: 3, Risk: "high", Context: "small"}, &sim)
	if sim.Status != "blocked" || sim.Model != "" || sim.ScriptsRan != 0 || !strings.Contains(sim.Reason, "no routing rubric chose a builder") || sim.Tier != 5 || len(sim.TierSteps) != 3 {
		t.Fatalf("with no routing script nobody chose: %+v", sim)
	}
	if sim.Reviewer.Model != "sonnet" || sim.Reviewer.Effort != "medium" || sim.Reviewer.By != factory.ReviewerBySetting {
		t.Fatalf("the built-in reviewer: %+v", sim.Reviewer)
	}

	w.pickScript("Pick", `{"piece": {"builder": "opus", "effort": "high", "reviewer": "haiku", "reviewer_effort": "low"}}`)
	sim = RoutingSimulateReply{}
	w.want(200, "POST", "/v1/work/routing/simulate", RoutingSimulateRequest{Kind: "infra", Grade: 3, Risk: "high", Context: "small"}, &sim)
	if sim.Status != "assigned" || sim.Model != "opus" || sim.Effort != "high" || sim.Script != "pick" || sim.ScriptsRan != 1 || len(sim.ScriptProblems) != 0 ||
		len(sim.Candidates) != 1 || !sim.Candidates[0].Chosen || sim.EstHighUSD <= sim.EstLowUSD || sim.Reason == "" {
		t.Fatalf("%+v", sim)
	}
	if sim.Reviewer.Model != "haiku" || sim.Reviewer.Effort != "low" || sim.Reviewer.By != factory.ReviewerByScript || sim.Reviewer.Script != "pick" {
		t.Fatalf("the script's reviewer: %+v", sim.Reviewer)
	}
	// The estimate is the forecast builder model's range on the piece, as a submitted plan's is.
	simulated := factory.Piece{Kind: factory.KindInfra, Facts: factory.DefaultGrading().NoFacts()}
	_, low, high, _ := forecast.BuilderRange(forecast.DefaultModels(), factory.TraitsOf(simulated, factory.Grade{Final: 3}, "high"), "opus",
		factory.RatioFrom(factory.CatalogPrices{}))
	if sim.Assignment.EstLowMicros != low || sim.Assignment.EstHighMicros != high {
		t.Fatalf("the simulated estimate is the forecast's %d..%d: %+v", low, high, sim.Assignment)
	}

	// A script that is off is not run, and a script that fails is left out and reported.
	w.want(200, "PUT", rubricPath("routing", "Pick.py")+"/enabled", RubricEnabled{Enabled: false}, nil)
	sim = RoutingSimulateReply{}
	w.want(200, "POST", "/v1/work/routing/simulate", RoutingSimulateRequest{Grade: 2}, &sim)
	if sim.Status != "blocked" || sim.ScriptsRan != 0 {
		t.Fatalf("a script that is off must not run: %+v", sim)
	}
	w.want(200, "POST", "/v1/rubrics/routing", RubricFileCreate{File: "Broken.py", Content: "exit 3\n"}, nil)
	sim = RoutingSimulateReply{}
	w.want(200, "POST", "/v1/work/routing/simulate", RoutingSimulateRequest{Grade: 2}, &sim)
	if sim.ScriptsRan != 1 || len(sim.ScriptProblems) != 1 || sim.ScriptProblems[0].Script != "broken" || !strings.Contains(sim.ScriptProblems[0].Reason, "status 3") {
		t.Fatalf("%+v", sim)
	}
	w.want(200, "PUT", rubricPath("routing", "Pick.py")+"/enabled", RubricEnabled{Enabled: true}, nil)

	// Facts instead of a grade: a secret raises the floor to 4, and risk and context are derived.
	// The script is given the files the piece touches and the models that can run.
	sim = RoutingSimulateReply{}
	w.want(200, "POST", "/v1/work/routing/simulate", RoutingSimulateRequest{Facts: map[string]bool{"handles_secrets_or_credentials": true, "needs_new_tests": false}, Scope: []string{"docs/a.md"}}, &sim)
	if sim.Grade == nil || sim.Grade.Computed != 2 || sim.Grade.Floor != 4 || sim.Grade.Final != 4 || sim.Request.Kind != "backend" ||
		sim.Request.Risk != "high" || sim.Request.Context != "small" || sim.Tier != 5 || sim.Model != "opus" {
		t.Fatalf("%+v", sim)
	}
	// Budget exhaustion blocks, with the reason for the chosen model.
	sim = RoutingSimulateReply{}
	w.want(200, "POST", "/v1/work/routing/simulate", RoutingSimulateRequest{Grade: 5, BudgetUSD: 0.0001}, &sim)
	if sim.Status != "blocked" || sim.Model != "" || len(sim.Candidates) != 1 || !strings.Contains(sim.Candidates[0].Rejected, "budget") {
		t.Fatalf("%+v", sim)
	}
	// A rate limited agent blocks, with the reason.
	w.srv.limits.set("claude", usage.Limits{"claude/week": {UsedPercent: 100, ResetsAt: time.Now().Add(time.Hour), At: time.Now()}})
	sim = RoutingSimulateReply{}
	w.want(200, "POST", "/v1/work/routing/simulate", RoutingSimulateRequest{Grade: 2}, &sim)
	if sim.Status != "blocked" || len(sim.Candidates) != 1 || !strings.Contains(sim.Candidates[0].Rejected, "rate limited") {
		t.Fatalf("%+v", sim)
	}
	for _, bad := range []RoutingSimulateRequest{{}, {Grade: 6}, {Grade: 2, Kind: "nope"}, {Grade: 2, Risk: "nope"}, {Grade: 2, Context: "nope"},
		{Facts: map[string]bool{"made_up": true}}, {Grade: 2, BudgetUSD: -1}} {
		w.want(400, "POST", "/v1/work/routing/simulate", bad, nil)
	}
}
