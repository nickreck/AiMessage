//go:build integration

package work

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

type svcFixture struct {
	*Service
	st      *store.Store
	mu      sync.Mutex
	needed  []store.WorkEntry
	changes int
}

func newSvc(t *testing.T, level int) *svcFixture {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	f := &svcFixture{st: st}
	f.Service = &Service{Store: st,
		Changed:     func(string) { f.mu.Lock(); f.changes++; f.mu.Unlock() },
		OwnerNeeded: func(_ store.Work, e store.WorkEntry) { f.mu.Lock(); f.needed = append(f.needed, e); f.mu.Unlock() },
	}
	pol := Resolve(level)
	if err := st.SaveWork(store.Work{ID: "w1", Title: "T", Repo: "r", Objective: "do it", Autonomy: level, PolicyJSON: pol.Marshal(), Phase: PhasePlanning, ManagerSession: "m1"}); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *svcFixture) call(t *testing.T, name string, args map[string]any, idem string) map[string]any {
	t.Helper()
	out, err := f.Call("w1", RoleManager, name, args, idem)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	m, _ := out.(map[string]any)
	return m
}

// graph stores a one-piece graph with every fact answered for a plan version, as a planner's
// submit_plan_graph would, so submit_plan accepts the version.
func (f *svcFixture) graph(t *testing.T, version int) {
	t.Helper()
	g := factory.Graph{RubricVersion: factory.RubricVersion, Pieces: []factory.Piece{{ID: "only", Title: "Everything", Kind: factory.KindBackend,
		Scope: []string{"pkg/only.go"}, Acceptance: []string{"tests pass"}, Facts: factory.NoFacts(), Risk: factory.RiskLow, EstContext: factory.ContextSmall}}}
	raw, _ := json.Marshal(g)
	row := store.WorkPiece{ID: "only", Kind: "backend", Grade: 1, Tier: 1, Model: "haiku", Status: store.PieceStatusPlanned}
	if err := f.st.SaveGraph(store.WorkGraph{WorkID: "w1", Version: version, GraphJSON: string(raw), PlanGrade: 1}, []store.WorkPiece{row}); err != nil {
		t.Fatal(err)
	}
}

func (f *svcFixture) work(t *testing.T) store.Work {
	t.Helper()
	w, err := f.st.GetWork("w1")
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestAskOwnerIsAsyncAndIdempotent(t *testing.T) {
	f := newSvc(t, 5)
	args := map[string]any{"questions": []any{map[string]any{"question": "Which db?", "options": []any{"pg", map[string]any{"label": "sqlite", "description": "embedded"}}}}, "context": "found two"}
	r := f.call(t, "ask_owner", args, "c1")
	if r["status"] != "asked" || r["question"] == nil {
		t.Fatalf("%v", r)
	}
	again := f.call(t, "ask_owner", args, "c1")
	if again["question"] != r["question"] {
		t.Fatalf("same idem key must be the same question: %v %v", r, again)
	}
	items, _ := f.st.OwnerItems("w1")
	if len(items) != 1 || len(f.needed) != 1 {
		t.Fatalf("one open item, one notification: %v %v", items, f.needed)
	}
	qs := items[0].Data["questions"].([]any)
	opts := qs[0].(map[string]any)["options"].([]any)
	if len(opts) != 2 || opts[0].(map[string]any)["label"] != "pg" || opts[1].(map[string]any)["description"] != "embedded" {
		t.Fatalf("%v", items[0].Data)
	}
	if items[0].DeliveredAt != nil || items[0].ToRole != RoleOwner {
		t.Fatal("a question is for the owner and is never delivered to a session")
	}
	// A later call with a different key is a new question.
	f.call(t, "ask_owner", args, "c2")
	if items, _ = f.st.OwnerItems("w1"); len(items) != 2 {
		t.Fatalf("%v", items)
	}
	if _, err := f.Call("w1", RoleManager, "ask_owner", map[string]any{"questions": []any{}}, ""); err == nil {
		t.Fatal("empty questions must fail")
	}
}

func TestDecisionProceedOrAskByLevel(t *testing.T) {
	cases := []struct {
		level     int
		class     string
		important bool
		want      string
	}{
		{1, "approach", false, "proceed"},
		{5, "approach", false, "proceed"},
		{7, "approach", false, "ask"},
		{5, "assumption", false, "proceed"},
		{5, "assumption", true, "ask"},
		{3, "assumption", true, "proceed"},
		{9, "assumption", false, "ask"},
		{1, "risky", false, "ask"},
		{1, "scope", false, "proceed"},
		{3, "scope", false, "ask"},
	}
	for _, c := range cases {
		f := newSvc(t, c.level)
		r := f.call(t, "post_checkpoint", map[string]any{"kind": "decision", "class": c.class, "title": "use X", "body": "because", "important": c.important}, "d1")
		if r["result"] != c.want {
			t.Errorf("level %d %s important=%v: %v, want %s", c.level, c.class, c.important, r["result"], c.want)
		}
		items, _ := f.st.OwnerItems("w1")
		if (c.want == "ask") != (len(items) == 1) {
			t.Errorf("level %d %s: ask must open exactly one question, got %v", c.level, c.class, items)
		}
		if c.want == "ask" && r["question"] == nil {
			t.Errorf("level %d %s: %v", c.level, c.class, r)
		}
		// The same call again changes nothing.
		again := f.call(t, "post_checkpoint", map[string]any{"kind": "decision", "class": c.class, "title": "use X", "body": "because", "important": c.important}, "d1")
		if again["result"] != r["result"] || again["entry"] != r["entry"] {
			t.Errorf("repeat: %v vs %v", again, r)
		}
		if all, _ := f.st.ListEntries("w1", 0, 0); len(all) != 1+len(items) {
			t.Errorf("level %d %s: repeat wrote more rows: %d", c.level, c.class, len(all))
		}
	}
}

func TestDirectionIsAScopeDecision(t *testing.T) {
	f := newSvc(t, 5)
	r := f.call(t, "post_checkpoint", map[string]any{"kind": "direction", "title": "the stated fix cannot work", "body": "evidence"}, "")
	if r["result"] != "ask" {
		t.Fatalf("challenging the objective asks at Balanced: %v", r)
	}
	if got, _ := f.st.GetEntry(r["entry"].(int64)); got.Class != "scope" {
		t.Fatalf("%+v", got)
	}
}

func TestCheckpointKindsAndShape(t *testing.T) {
	f := newSvc(t, 5)
	f.call(t, "post_checkpoint", map[string]any{"kind": "finding", "title": "f", "body": "b"}, "")
	if _, err := f.Call("w1", RoleManager, "post_checkpoint", map[string]any{"kind": "bogus", "title": "f"}, ""); err == nil {
		t.Fatal("unknown kind")
	}
	if _, err := f.Call("w1", RoleManager, "post_checkpoint", map[string]any{"kind": "finding"}, ""); err == nil {
		t.Fatal("title required")
	}
	if _, err := f.Call("w1", RoleManager, "post_checkpoint", map[string]any{"kind": "shape", "title": "nope", "body": ""}, ""); err == nil {
		t.Fatal("bad shape")
	}
	f.call(t, "post_checkpoint", map[string]any{"kind": "shape", "title": "experiment", "body": "it is a spike"}, "")
	if f.work(t).Shape != "experiment" {
		t.Fatal("shape not recorded")
	}
	es, _ := f.st.ListEntries("w1", 0, 0)
	if es[0].Kind != KindCheckpoint || es[0].Data["checkpoint_kind"] != "finding" || es[0].ToRole != RoleOwner {
		t.Fatalf("%+v", es[0])
	}
}

func TestUpdatePlanVersionsAndGating(t *testing.T) {
	f := newSvc(t, 5)
	r1 := f.call(t, "update_plan", map[string]any{"body": "plan A", "change_note": "first"}, "u1")
	if r1["version"] != 1 || r1["state"] != store.PlanCurrent {
		t.Fatalf("%v", r1)
	}
	// Retrying the same call, or sending the same text, is not a new version.
	if r := f.call(t, "update_plan", map[string]any{"body": "plan B", "change_note": "x"}, "u1"); r["version"] != float64(1) && r["version"] != 1 {
		t.Fatalf("idempotent retry: %v", r)
	}
	if r := f.call(t, "update_plan", map[string]any{"body": "plan A", "change_note": "again"}, "u9"); r["unchanged"] != true {
		t.Fatalf("%v", r)
	}
	r2 := f.call(t, "update_plan", map[string]any{"body": "plan B", "change_note": "second", "change_class": "scope"}, "u2")
	if r2["version"] != 2 || r2["state"] != store.PlanCurrent {
		t.Fatalf("before handoff every revision is current: %v", r2)
	}
	// A graph is required first.
	if _, err := f.Call("w1", RoleManager, "submit_plan", nil, "s0"); err == nil || err.Error() != ErrGraphRequired {
		t.Fatalf("submit_plan without a graph: %v", err)
	}
	f.graph(t, 2)
	// Hand off. At Balanced the owner approves.
	if r := f.call(t, "submit_plan", nil, "s1"); r["status"] != "awaiting_approval" {
		t.Fatalf("%v", r)
	}
	if r := f.call(t, "submit_plan", nil, "s2"); r["status"] != "awaiting_approval" {
		t.Fatalf("submit is idempotent: %v", r)
	}
	if items, _ := f.st.OwnerItems("w1"); len(items) != 1 || f.work(t).Phase != PhaseAwaitingApproval {
		t.Fatalf("one approval request: %v phase %s", items, f.work(t).Phase)
	}
	if _, err := f.Approve("w1", 2); err != nil {
		t.Fatal(err)
	}
	w := f.work(t)
	if w.Phase != PhaseReady || w.ApprovedVersion != 2 {
		t.Fatalf("%+v", w)
	}
	// After handoff: a plan_revision at Balanced is current; a scope change waits.
	r3 := f.call(t, "update_plan", map[string]any{"body": "plan C", "change_note": "small", "change_class": "plan_revision"}, "u3")
	if r3["state"] != store.PlanCurrent || r3["version"] != 3 {
		t.Fatalf("%v", r3)
	}
	r4 := f.call(t, "update_plan", map[string]any{"body": "plan D", "change_note": "bigger", "change_class": "scope"}, "u4")
	if r4["state"] != store.PlanProposed || r4["version"] != 4 {
		t.Fatalf("%v", r4)
	}
	cur, _, _ := f.st.PlanInState("w1", store.PlanCurrent)
	if cur.Version != 3 {
		t.Fatalf("a proposed revision does not replace the current plan: %+v", cur)
	}
	// A second proposal supersedes the first; at most one is proposed and one request is open.
	r5 := f.call(t, "update_plan", map[string]any{"body": "plan E", "change_note": "other", "change_class": "scope"}, "u5")
	if r5["version"] != 5 {
		t.Fatalf("%v", r5)
	}
	plans, _ := f.st.ListPlans("w1")
	proposed := 0
	for _, p := range plans {
		if p.State == store.PlanProposed {
			proposed++
		}
	}
	items, _ := f.st.OwnerItems("w1")
	if proposed != 1 || len(items) != 1 || items[0].Data["version"].(float64) != 5 {
		t.Fatalf("proposed %d, open %v", proposed, items)
	}
	if _, err := f.Approve("w1", 4); err == nil {
		t.Fatal("a superseded proposal cannot be approved")
	}
	if _, err := f.Reject("w1", 5, "not now"); err != nil {
		t.Fatal(err)
	}
	if p, _ := f.st.GetPlan("w1", 5); p.State != store.PlanRejected {
		t.Fatalf("%+v", p)
	}
	// The manager is told, with the reason, through a deliverable entry.
	pend, _ := f.st.PendingDelivery("w1", RoleManager)
	last := pend[len(pend)-1]
	if last.Kind != KindApproval || last.Data["approved"] != false || !strings.Contains(EntryText(last), "not approve") || !strings.Contains(EntryText(last), "not now") {
		t.Fatalf("%+v %s", last, EntryText(last))
	}
}

func TestUpdatePlanRejectsEmptyAndClosed(t *testing.T) {
	f := newSvc(t, 5)
	if _, err := f.Call("w1", RoleManager, "update_plan", map[string]any{"body": "  "}, ""); err == nil {
		t.Fatal("empty body")
	}
	if _, err := f.Call("w1", RoleManager, "update_plan", map[string]any{"body": "x", "change_class": "nope"}, ""); err == nil {
		t.Fatal("bad class")
	}
	if _, err := f.Call("w1", RoleManager, "submit_plan", nil, ""); err == nil {
		t.Fatal("no plan to submit")
	}
	if _, err := f.Finish("w1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Call("w1", RoleManager, "update_plan", map[string]any{"body": "x"}, ""); err != ErrClosed {
		t.Fatalf("got %v", err)
	}
}

func TestSubmitPlanHandsOffWithoutApprovalAtFreeRein(t *testing.T) {
	f := newSvc(t, 1)
	f.call(t, "update_plan", map[string]any{"body": "p", "change_note": "n"}, "")
	f.graph(t, 1)
	r := f.call(t, "submit_plan", nil, "")
	if r["status"] != "ready" {
		t.Fatalf("%v", r)
	}
	if w := f.work(t); w.Phase != PhaseReady || w.ApprovedVersion != 1 {
		t.Fatalf("%+v", w)
	}
	if items, _ := f.st.OwnerItems("w1"); len(items) != 0 {
		t.Fatalf("nothing for the owner to do: %v", items)
	}
	if r := f.call(t, "submit_plan", nil, ""); r["status"] != "ready" {
		t.Fatalf("idempotent: %v", r)
	}
}

func TestPlanEditWhileAwaitingApprovalWithdrawsTheRequest(t *testing.T) {
	f := newSvc(t, 5)
	f.call(t, "update_plan", map[string]any{"body": "p1", "change_note": "n"}, "")
	f.graph(t, 1)
	f.call(t, "submit_plan", nil, "")
	f.call(t, "update_plan", map[string]any{"body": "p2", "change_note": "n"}, "")
	if w := f.work(t); w.Phase != PhasePlanning {
		t.Fatalf("phase %s", w.Phase)
	}
	if items, _ := f.st.OwnerItems("w1"); len(items) != 0 {
		t.Fatalf("the old request is withdrawn: %v", items)
	}
	if _, err := f.Approve("w1", 1); err == nil {
		t.Fatal("version 1 is not up for approval any more")
	}
}

func TestAnswerQuestionResolvesAndQueuesForTheManager(t *testing.T) {
	f := newSvc(t, 5)
	q := f.call(t, "ask_owner", map[string]any{"questions": []any{"Pick?"}, "context": "c"}, "")
	id := q["question"].(int64)
	if _, err := f.AnswerQuestion("w1", id, Answer{}); err == nil {
		t.Fatal("an empty answer")
	}
	e, err := f.AnswerQuestion("w1", id, Answer{Answers: map[string]string{"Pick?": "A"}})
	if err != nil || e.ToRole != RoleManager || e.ReplyTo != id {
		t.Fatalf("%+v %v", e, err)
	}
	if !strings.Contains(EntryText(e), "Pick?") || !strings.Contains(EntryText(e), "ledger #") {
		t.Fatal(EntryText(e))
	}
	if _, err := f.AnswerQuestion("w1", id, Answer{Text: "again"}); err == nil {
		t.Fatal("a second answer")
	}
	if items, _ := f.st.OwnerItems("w1"); len(items) != 0 {
		t.Fatal("answered question is no longer open")
	}
	q2 := f.call(t, "ask_owner", map[string]any{"questions": []any{"Pick again?"}, "context": "c"}, "")
	d, err := f.AnswerQuestion("w1", q2["question"].(int64), Answer{YouDecide: true})
	if err != nil || d.Data["you_decide"] != true || !strings.Contains(d.Body, "you decide") {
		t.Fatalf("%+v %v", d, err)
	}
	if _, err := f.AnswerQuestion("w1", 9999, Answer{Text: "x"}); err == nil {
		t.Fatal("not a question")
	}
}

func TestSetAutonomyStoresPolicyAndQueuesTheMessage(t *testing.T) {
	f := newSvc(t, 5)
	w, err := f.SetAutonomy("w1", 9)
	if err != nil || w.Autonomy != 9 || ParsePolicy(w.PolicyJSON, 0).Level != 9 {
		t.Fatalf("%+v %v", w, err)
	}
	pend, _ := f.st.PendingDelivery("w1", RoleManager)
	if len(pend) != 1 || pend[0].Kind != KindAutonomy || !strings.Contains(EntryText(pend[0]), "Strict") {
		t.Fatalf("%+v", pend)
	}
	if _, err := f.SetAutonomy("w1", 9); err != nil {
		t.Fatal(err)
	}
	if pend, _ = f.st.PendingDelivery("w1", RoleManager); len(pend) != 1 {
		t.Fatalf("the same level again writes nothing: %d", len(pend))
	}
	if _, err := f.SetAutonomy("w1", 10); err == nil {
		t.Fatal("invalid level")
	}
	// The new policy governs later decisions.
	if r := f.call(t, "post_checkpoint", map[string]any{"kind": "decision", "class": "approach", "title": "t", "body": "b"}, ""); r["result"] != "ask" {
		t.Fatalf("%v", r)
	}
	st := f.call(t, "get_work_state", nil, "")
	if st["policy_text"] == nil || !strings.Contains(st["policy_text"].(string), "Strict") {
		t.Fatalf("get_work_state shows the policy in force: %v", st["policy_text"])
	}
}

func TestOwnerMessageAndPause(t *testing.T) {
	f := newSvc(t, 5)
	if _, err := f.SendMessage("w1", "  "); err == nil {
		t.Fatal("empty")
	}
	e, err := f.SendMessage("w1", "focus on the API")
	if err != nil || e.ToRole != RoleManager || e.Kind != KindDirective {
		t.Fatalf("%+v %v", e, err)
	}
	if w, _ := f.SetPaused("w1", true); !w.Paused {
		t.Fatal("not paused")
	}
	if w, _ := f.SetPaused("w1", false); w.Paused {
		t.Fatal("still paused")
	}
}

func TestWorkToolsAreFilteredByRole(t *testing.T) {
	f := newSvc(t, 5)
	if _, err := f.Call("w1", RoleWorker, "get_work_state", nil, ""); err == nil {
		t.Fatal("a worker has no manager tools")
	}
	if _, err := f.Call("w1", "", "get_work_state", nil, ""); err == nil {
		t.Fatal("a session without a role has none")
	}
	if _, err := f.Call("w1", RoleManager, "complete_work", nil, ""); err == nil {
		t.Fatal("not built yet")
	}
	names := map[string]bool{}
	for _, tl := range ToolsFor(RoleManager) {
		names[tl.Name] = true
	}
	for _, n := range []string{"get_work_state", "post_checkpoint", "ask_owner", "update_plan", "submit_plan"} {
		if !names[n] {
			t.Errorf("manager lacks %s", n)
		}
	}
}

func TestConcurrentToolCallsKeepVersionsMonotonic(t *testing.T) {
	f := newSvc(t, 5)
	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := f.Call("w1", RoleManager, "update_plan", map[string]any{"body": strings.Repeat("x", i+1), "change_note": "n"}, "")
			if err != nil {
				t.Error(err)
			}
		}(i)
	}
	wg.Wait()
	plans, _ := f.st.ListPlans("w1")
	if len(plans) != 12 {
		t.Fatalf("%d versions", len(plans))
	}
	current := 0
	for i, p := range plans {
		if p.Version != i+1 {
			t.Fatalf("versions must be 1..12: %+v", plans)
		}
		if p.State == store.PlanCurrent {
			current++
		}
	}
	if current != 1 {
		t.Fatalf("exactly one current version, got %d", current)
	}
}

// A failure between the two writes of an owner's answer must not lose it: the question stays open
// until the answer is recorded, so the owner can send it again.
func TestAnswerSurvivesAFailureBetweenItsTwoWrites(t *testing.T) {
	f := newSvc(t, 5)
	q := f.call(t, "ask_owner", map[string]any{"questions": []any{"Pick?"}, "context": "c"}, "")
	id := q["question"].(int64)

	clear := failOn(t, f.st, "BEFORE INSERT ON work_entries WHEN NEW.kind = 'owner_answer'")
	if _, err := f.AnswerQuestion("w1", id, Answer{Text: "A"}); err == nil {
		t.Fatal("the injected failure should surface")
	}
	clear()
	e, err := f.AnswerQuestion("w1", id, Answer{Text: "A"})
	if err != nil || e.ToRole != RoleManager || e.ReplyTo != id {
		t.Fatalf("the owner could not answer again: %+v %v", e, err)
	}
	if items, _ := f.st.OwnerItems("w1"); len(items) != 0 {
		t.Fatal("the question is answered now")
	}

	// And the other order: the answer is recorded, resolving the question fails; a retry finishes it
	// without a second answer.
	q2 := f.call(t, "ask_owner", map[string]any{"questions": []any{"Pick two?"}, "context": "c"}, "")
	id2 := q2["question"].(int64)
	clear = failOn(t, f.st, fmt.Sprintf("BEFORE UPDATE OF resolved_at ON work_entries WHEN NEW.id = %d", id2))
	if _, err := f.AnswerQuestion("w1", id2, Answer{Text: "B"}); err == nil {
		t.Fatal("the injected failure should surface")
	}
	clear()
	if _, err := f.AnswerQuestion("w1", id2, Answer{Text: "B"}); err != nil {
		t.Fatalf("retry: %v", err)
	}
	var n int
	if err := f.st.DB.QueryRow(`SELECT COUNT(*) FROM work_entries WHERE kind = 'owner_answer' AND reply_to = ?`, id2).Scan(&n); err != nil || n != 1 {
		t.Fatalf("answers recorded for the question: %d %v", n, err)
	}
}

// The hand-off records the approved version and the ready phase together: a failure cannot leave a
// plan "already handed off" whose work never becomes ready.
func TestHandoffIsAtomic(t *testing.T) {
	f := newSvc(t, 1)
	f.call(t, "update_plan", map[string]any{"body": "p", "change_note": "n"}, "")
	f.graph(t, 1)
	clear := failOn(t, f.st, "BEFORE UPDATE OF phase ON work WHEN NEW.phase = 'ready'")
	if _, err := f.Call("w1", RoleManager, "submit_plan", nil, ""); err == nil {
		t.Fatal("the injected failure should surface")
	}
	if w := f.work(t); w.ApprovedVersion != 0 {
		t.Fatalf("a failed hand-off left the plan approved: %+v", w)
	}
	clear()
	if r := f.call(t, "submit_plan", nil, ""); r["status"] != "ready" {
		t.Fatalf("%v", r)
	}
	if w := f.work(t); w.Phase != PhaseReady || w.ApprovedVersion != 1 {
		t.Fatalf("%+v", w)
	}
}
