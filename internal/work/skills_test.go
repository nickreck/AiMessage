//go:build integration

package work

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// testSkills are the skills the project of every test work item may use.
func testSkills() []SkillInfo {
	return []SkillInfo{
		{ID: "db-read", Name: "Replica reader", Description: "Query the read replica", ReadOnly: true, Risk: []string{}},
		{ID: "aws-write", Name: "AWS deployer", Description: "Deploy to AWS", ReadOnly: false, Risk: []string{"irreversible_or_publishes_outside"}},
		{ID: "db-write", Name: "Production database", Description: "Write to the production database", ReadOnly: false, Risk: []string{"changes_stored_data_or_schema"}},
	}
}

func skillGraphArgs(skills ...string) map[string]any {
	args := graphArgs("a", answers(factory.DefaultGrading().FactIDs()), "pkg/a.go")
	if skills != nil {
		piece := args["graph"].(map[string]any)["pieces"].([]any)[0].(map[string]any)
		piece["skills"] = toAny(skills)
	}
	return args
}

// skillSvc is a service whose project may use testSkills, with the plan written and routing available.
func skillSvc(t *testing.T, level int) *svcFixture {
	t.Helper()
	ResetRiskWarnings()
	t.Cleanup(ResetRiskWarnings)
	f := newSvc(t, level)
	env := newTestEnv(factory.Budget{})
	f.Routing = func(store.Work) RoutingEnv { return env }
	f.Skills = func(store.Work) []SkillInfo { return testSkills() }
	f.call(t, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, "")
	return f
}

func pieceSchemaProps(t *testing.T, skills []SkillInfo) map[string]any {
	t.Helper()
	for _, tl := range ManagerToolsWith(factory.DefaultRubrics(), skills) {
		if tl.Name == "submit_plan_graph" {
			g := tl.InputSchema["properties"].(props)["graph"].(props)
			return g["properties"].(props)["pieces"].(props)["items"].(map[string]any)["properties"].(props)
		}
	}
	t.Fatal("no submit_plan_graph")
	return nil
}

func TestGraphSchemaListsTheAllowedSkillsAsAnEnum(t *testing.T) {
	sk, ok := pieceSchemaProps(t, testSkills())["skills"].(props)
	if !ok {
		t.Fatal("the piece schema has a skills property")
	}
	enum := sk["items"].(props)["enum"].([]string)
	if !reflect.DeepEqual(enum, []string{"db-read", "aws-write", "db-write"}) {
		t.Fatalf("enum %v", enum)
	}
	if _, has := pieceSchemaProps(t, nil)["skills"]; has {
		t.Fatal("a project without skills has no skills property")
	}
	// The same through the role tool list the daemon serves.
	found := false
	for _, tl := range ToolsForWork(RoleManager, factory.DefaultRubrics(), testSkills()) {
		raw, _ := json.Marshal(tl)
		found = found || tl.Name == "submit_plan_graph" && strings.Contains(string(raw), "aws-write")
	}
	if !found {
		t.Fatal("ToolsForWork carries the enum")
	}
}

func TestUnknownAndNotAllowedSkillsAreValidationProblemsAllAtOnce(t *testing.T) {
	f := skillSvc(t, 5)
	args := graphArgs("a", answers(factory.DefaultGrading().FactIDs()), "pkg/a.go")
	piece := args["graph"].(map[string]any)["pieces"].([]any)[0].(map[string]any)
	piece["skills"] = toAny([]string{"nope", "db-read", "db-read", "elsewhere"})
	piece["title"] = "" // another problem, reported in the same answer
	_, err := f.Call("w1", RoleManager, "submit_plan_graph", args, "")
	if err == nil {
		t.Fatal("refused")
	}
	for _, want := range []string{"title is empty", `skill "nope"`, `skill "elsewhere"`, `lists skill "db-read" twice`, "allowed: aws-write, db-read, db-write"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the problems lack %q:\n%v", want, err)
		}
	}
	if gv, _ := f.Graph("w1"); gv != nil {
		t.Fatal("nothing is stored")
	}

	// A project with no skills at all refuses any.
	g := skillSvc(t, 5)
	g.Skills = nil
	if _, err := g.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs("db-read"), ""); err == nil || !strings.Contains(err.Error(), "no skills are allowed") {
		t.Fatalf("%v", err)
	}
}

func TestPieceViewsAlwaysCarrySkills(t *testing.T) {
	f := skillSvc(t, 5)
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs("db-read", "aws-write"), ""); err != nil {
		t.Fatal(err)
	}
	gv, _ := f.Graph("w1")
	if len(gv.Pieces) != 1 || !reflect.DeepEqual(gv.Pieces[0].Skills, []string{"db-read", "aws-write"}) {
		t.Fatalf("%+v", gv.Pieces)
	}
	raw, _ := json.Marshal(gv)
	if !strings.Contains(string(raw), `"skills":["db-read","aws-write"]`) {
		t.Fatalf("%s", raw)
	}
	// A piece without skills shows an empty array, not null or a missing field.
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs(), ""); err != nil {
		t.Fatal(err)
	}
	gv, _ = f.Graph("w1")
	raw, _ = json.Marshal(gv.Pieces[0])
	if !strings.Contains(string(raw), `"skills":[]`) {
		t.Fatalf("%s", raw)
	}
}

func TestPlannerSeesTheAllowedSkillsAndNoSecrets(t *testing.T) {
	f := skillSvc(t, 5)
	w := f.work(t)
	p := ManagerPromptWith(w, Resolve(5), testSkills())
	for _, want := range []string{"# Skills", "db-read (Replica reader): Query the read replica [read-only]", "aws-write (AWS deployer)", "irreversible_or_publishes_outside", "can change things outside the session"} {
		if !strings.Contains(p, want) {
			t.Errorf("the prompt lacks %q", want)
		}
	}
	if strings.Contains(ManagerPrompt(w, Resolve(5)), "# Skills") {
		t.Fatal("no skills section without skills")
	}
	st := f.call(t, "get_work_state", nil, "")
	raw, _ := json.Marshal(st["allowed_skills"])
	var got []map[string]any
	if err := json.Unmarshal(raw, &got); err != nil || len(got) != 3 {
		t.Fatalf("%s %v", raw, err)
	}
	for _, m := range got {
		for k := range m {
			if k != "id" && k != "name" && k != "description" && k != "read_only" && k != "risk" {
				t.Errorf("get_work_state shows %q of a skill", k)
			}
		}
	}
}

func gradeOf(t *testing.T, f *svcFixture, workID string) PieceView {
	t.Helper()
	gv, err := f.Graph(workID)
	if err != nil || gv == nil || len(gv.Pieces) != 1 {
		t.Fatalf("%v %+v", err, gv)
	}
	return gv.Pieces[0]
}

func TestSkillRiskFactsRaiseTheGradeAndTierByCode(t *testing.T) {
	f := skillSvc(t, 5)
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs(), ""); err != nil {
		t.Fatal(err)
	}
	base := gradeOf(t, f, "w1")
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs("aws-write"), ""); err != nil {
		t.Fatal(err)
	}
	with := gradeOf(t, f, "w1")
	if with.Grade <= base.Grade || with.Tier < base.Tier {
		t.Fatalf("the skill raises the grade: %d -> %d, tier %d -> %d", base.Grade, with.Grade, base.Tier, with.Tier)
	}
	var fact *factory.FactResult
	for i, fr := range with.GradeDetail.Facts {
		if fr.ID == "irreversible_or_publishes_outside" {
			fact = &with.GradeDetail.Facts[i]
		}
	}
	if fact == nil || fact.SetBy != "code" || fact.Reason != "uses skill AWS deployer" {
		t.Fatalf("the fact is set by code with the skill as the reason: %+v", with.GradeDetail.Facts)
	}
	// The planner's own answer does not matter: a read-only skill without risk changes nothing.
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs("db-read"), ""); err != nil {
		t.Fatal(err)
	}
	if ro := gradeOf(t, f, "w1"); ro.Grade != base.Grade || ro.Tier != base.Tier {
		t.Fatalf("a skill without risk facts changes nothing: %+v", ro)
	}
	// The stronger tier shows in the route: a higher tier never routes cheaper.
	if with.Assignment == nil || base.Assignment == nil || with.Assignment.Tier < base.Assignment.Tier {
		t.Fatalf("%+v %+v", with.Assignment, base.Assignment)
	}
}

func TestRiskFactMissingFromTheSnapshotRubricIsIgnored(t *testing.T) {
	f := skillSvc(t, 5)
	cr := customRubrics() // has no irreversible_or_publishes_outside
	f.addWork(t, "w2", &cr)
	if _, err := f.Call("w2", RoleManager, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, ""); err != nil {
		t.Fatal(err)
	}
	args := graphArgs("a", answers(cr.Grading.FactIDs()), "pkg/a.go")
	args["graph"].(map[string]any)["pieces"].([]any)[0].(map[string]any)["skills"] = toAny([]string{"aws-write"})
	if _, err := f.Call("w2", RoleManager, "submit_plan_graph", args, ""); err != nil {
		t.Fatalf("a risk fact the snapshot lacks is not an error: %v", err)
	}
	p := gradeOf(t, f, "w2")
	if p.Grade != 1 {
		t.Fatalf("nothing was raised: %+v", p.GradeDetail)
	}
	for _, fr := range p.GradeDetail.Facts {
		if fr.SetBy == "code" {
			t.Fatalf("no code fact: %+v", fr)
		}
	}
}

// requested is the approval request waiting on the owner, if any.
func requested(t *testing.T, f *svcFixture) *store.WorkEntry {
	t.Helper()
	items, _ := f.st.OwnerItems("w1")
	for i := range items {
		if items[i].Kind == KindApprovalRequest {
			return &items[i]
		}
	}
	return nil
}

func TestWriteSkillsMakeTheHandoffARiskyDecisionAtEveryLevel(t *testing.T) {
	for _, level := range []int{1, 5, 9} {
		t.Run(fmt.Sprintf("level %d", level), func(t *testing.T) {
			f := skillSvc(t, level)
			if _, err := f.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs("db-read", "aws-write", "db-write"), ""); err != nil {
				t.Fatal(err)
			}
			out := f.call(t, "submit_plan", nil, "")
			if out["status"] != "awaiting_approval" {
				t.Fatalf("a plan with write skills always waits for the owner: %v", out)
			}
			req := requested(t, f)
			if req == nil || req.Class != "risky" || req.Data["kind"] != "handoff" {
				t.Fatalf("%+v", req)
			}
			if req.Body != "This plan gives builders access to: AWS deployer, Production database" {
				t.Fatalf("the clear line: %q", req.Body)
			}
			raw, _ := json.Marshal(req.Data["skills"])
			if string(raw) != `[{"id":"db-read","name":"Replica reader","read_only":true},{"id":"aws-write","name":"AWS deployer","read_only":false},{"id":"db-write","name":"Production database","read_only":false}]` {
				t.Fatalf("data.skills %s", raw)
			}
			if w := f.work(t); w.ApprovedVersion != 0 {
				t.Fatalf("nothing was handed off: %+v", w)
			}
			// The owner approves; then it is handed off.
			if _, err := f.Approve("w1", 1); err != nil {
				t.Fatal(err)
			}
			if w := f.work(t); w.ApprovedVersion != 1 || w.Phase != PhaseReady {
				t.Fatalf("%+v", w)
			}
		})
	}
}

func TestReadOnlySkillsAloneDoNotTriggerTheGate(t *testing.T) {
	f := skillSvc(t, 1) // level 1 hands off alone
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs("db-read"), ""); err != nil {
		t.Fatal(err)
	}
	if out := f.call(t, "submit_plan", nil, ""); out["status"] != "ready" {
		t.Fatalf("%v", out)
	}
	g := skillSvc(t, 5) // level 5 asks to approve the plan anyway, as a plain handoff that still lists the skills
	if _, err := g.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs("db-read"), ""); err != nil {
		t.Fatal(err)
	}
	g.call(t, "submit_plan", nil, "")
	req := requested(t, g)
	if req == nil || req.Class != "handoff" || req.Body != "" {
		t.Fatalf("%+v", req)
	}
	if raw, _ := json.Marshal(req.Data["skills"]); string(raw) != `[{"id":"db-read","name":"Replica reader","read_only":true}]` {
		t.Fatalf("%s", raw)
	}
}

func TestAGraphThatAddsWriteSkillsAfterHandoffIsRefused(t *testing.T) {
	f := skillSvc(t, 1)
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs("db-read"), ""); err != nil {
		t.Fatal(err)
	}
	if out := f.call(t, "submit_plan", nil, ""); out["status"] != "ready" {
		t.Fatalf("%v", out)
	}
	_, err := f.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs("db-read", "aws-write"), "")
	if err == nil || !strings.Contains(err.Error(), "AWS deployer") || !strings.Contains(err.Error(), "update_plan") {
		t.Fatalf("%v", err)
	}
}

func TestApprovalRequestShowsTheSkillsOfAReplacedGraph(t *testing.T) {
	f := skillSvc(t, 5)
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs(), ""); err != nil {
		t.Fatal(err)
	}
	f.call(t, "submit_plan", nil, "")
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", skillGraphArgs("aws-write"), ""); err != nil {
		t.Fatal(err)
	}
	req := requested(t, f)
	if raw, _ := json.Marshal(req.Data["skills"]); string(raw) != `[{"id":"aws-write","name":"AWS deployer","read_only":false}]` {
		t.Fatalf("%s", raw)
	}
}

// --- builders and reviewers ---

func (f *orchFixture) setPieceSkills(t *testing.T, skills map[string][]string) {
	t.Helper()
	g, ok, err := f.st.LatestGraph("w1", 0)
	if err != nil || !ok {
		t.Fatal(err)
	}
	var graph factory.Graph
	if err := json.Unmarshal([]byte(g.GraphJSON), &graph); err != nil {
		t.Fatal(err)
	}
	for i := range graph.Pieces {
		graph.Pieces[i].Skills = skills[graph.Pieces[i].ID]
	}
	raw, _ := json.Marshal(graph)
	rows, _ := f.st.Pieces("w1", g.Version)
	if err := f.st.SaveGraph(store.WorkGraph{WorkID: "w1", Version: g.Version, GraphJSON: string(raw), PlanGrade: g.PlanGrade}, rows); err != nil {
		t.Fatal(err)
	}
}

func skilledOrch(t *testing.T, skills map[string][]string) *orchFixture {
	t.Helper()
	f := newOrch(t)
	f.svc.Skills = func(store.Work) []SkillInfo { return testSkills() }
	f.graphWork(t, pieceSpec{"a", 3, nil}, pieceSpec{"b", 2, nil}, pieceSpec{"c", 2, nil})
	f.setPieceSkills(t, skills)
	return f
}

func TestBuilderGetsExactlyItsPiecesSkillsAndTheReviewerTheReadOnlySubset(t *testing.T) {
	f := skilledOrch(t, map[string][]string{"a": {"db-read", "aws-write"}, "b": {"db-write"}})
	f.orch.Reconcile("w1")
	for piece, want := range map[string][]string{"a": {"db-read", "aws-write"}, "b": {"db-write"}, "c": nil} {
		spec, ok := f.agents.specFor(piece)
		if !ok {
			t.Fatalf("piece %s was not started", piece)
		}
		if !reflect.DeepEqual(spec.Skills, want) {
			t.Errorf("builder of %s got %v, want %v", piece, spec.Skills, want)
		}
	}
	if spec, _ := f.agents.specFor("a"); !strings.Contains(spec.Kickoff, "Piece") {
		t.Fatalf("%s", spec.Kickoff)
	}
	// The builder is told what it has.
	if p := f.svc.BuilderPieceFor(f.work(t), mustExec(t, f), f.piece(t, "a")); len(p.Skills) != 2 || !strings.Contains(p.block(), "Replica reader: Query the read replica") {
		t.Fatalf("%+v", p.Skills)
	}
	for _, id := range []string{"a", "b", "c"} {
		f.builder(t, id, "report_done", map[string]any{"summary": "done", "verification": "go test"})
	}
	f.orch.Reconcile("w1")
	got := map[string][]string{}
	for _, rs := range f.agents.reviewerSpecs() {
		got[rs.Piece] = rs.Skills
	}
	if len(got) != 3 || !reflect.DeepEqual(got["a"], []string{"db-read"}) || len(got["b"]) != 0 || len(got["c"]) != 0 {
		t.Fatalf("reviewers get the read-only subset only: %v", got)
	}
}

func mustExec(t *testing.T, f *orchFixture) *ExecGraph {
	t.Helper()
	gx, err := f.svc.ExecGraph(f.work(t))
	if err != nil || gx == nil {
		t.Fatalf("%v", err)
	}
	return gx
}

func (f *orchFixture) work(t *testing.T) store.Work {
	t.Helper()
	w, err := f.st.GetWork("w1")
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestABuilderNeverGetsASkillItsPieceDidNotListOrTheProjectDoesNotAllow(t *testing.T) {
	f := skilledOrch(t, map[string][]string{"a": {"db-read", "gone", "aws-write"}})
	// "gone" was removed from the library (or is not allowed for the project) after the plan.
	f.orch.Reconcile("w1")
	if spec, _ := f.agents.specFor("a"); !reflect.DeepEqual(spec.Skills, []string{"db-read", "aws-write"}) {
		t.Fatalf("%v", spec.Skills)
	}
	if spec, _ := f.agents.specFor("b"); len(spec.Skills) != 0 {
		t.Fatalf("a piece that lists none gets none: %v", spec.Skills)
	}
	f.svc.Skills = nil
	if got := f.svc.BuilderSkills(f.work(t), mustExec(t, f), "a"); len(got) != 0 {
		t.Fatalf("%v", got)
	}
}

func TestABuilderChosenAfterAFailureKeepsThePiecesSkills(t *testing.T) {
	f := skilledOrch(t, map[string][]string{"a": {"db-read", "aws-write"}})
	f.orch.o.ReviewRounds = func() int { return 2 }
	f.orch.Reconcile("w1")
	old := f.piece(t, "a")
	for i := 0; i < 2; i++ {
		f.builder(t, "a", "report_done", map[string]any{"summary": "done?"})
		f.review(t, "a", false)
		f.manager(t, "instruct_worker", map[string]any{"piece": "a", "message": fmt.Sprintf("not yet, round %d", i)})
	}
	f.orch.Reconcile("w1")
	if p := f.piece(t, "a"); p.Status != store.PieceStatusFailed {
		t.Fatalf("it failed for the owner to decide: %+v", p)
	}
	if _, err := f.svc.RoutePiece("w1", "a", "opus", ""); err != nil {
		t.Fatal(err)
	}
	f.orch.Reconcile("w1")
	p := f.piece(t, "a")
	if p.Status != store.PieceStatusBuilding || p.SessionID == old.SessionID || p.Model != "opus" {
		t.Fatalf("the owner's builder took over: %+v", p)
	}
	spec, _ := f.agents.specFor("a")
	if spec.SessionID != p.SessionID || !reflect.DeepEqual(spec.Skills, []string{"db-read", "aws-write"}) {
		t.Fatalf("the stronger builder has the same skills: %+v", spec)
	}
}

func TestWholeChangeReviewerGetsNoSkills(t *testing.T) {
	f := skilledOrch(t, map[string][]string{"a": {"db-read"}, "b": {"db-read"}})
	if got := f.svc.ReviewerSkills(f.work(t), mustExec(t, f), ""); got != nil {
		t.Fatalf("%v", got)
	}
}
