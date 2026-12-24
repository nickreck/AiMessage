//go:build integration

package work

import (
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// multiGraphArgs is a submit_plan_graph argument for pieces with scopes of their own and every fact answered.
func multiGraphArgs(specs ...pieceSpec) map[string]any {
	return multiGraphArgsIn(nil, specs...)
}

// multiGraphArgsIn is multiGraphArgs with the project each piece changes, by piece id (none: the
// primary one).
func multiGraphArgsIn(repoOf map[string]string, specs ...pieceSpec) map[string]any {
	var ps []any
	for _, s := range specs {
		p := map[string]any{"id": s.id, "title": "Piece " + s.id, "kind": "backend", "model": "sonnet", "scope": []any{"pkg/" + s.id + "/**"},
			"acceptance": []any{"tests for " + s.id + " pass"}, "depends_on": toAny(s.deps), "facts": answers(factory.DefaultGrading().FactIDs())}
		if repo := repoOf[s.id]; repo != "" {
			p["repo"] = repo
		}
		ps = append(ps, p)
	}
	return map[string]any{"graph": map[string]any{"pieces": ps}}
}

// setLevel sets the autonomy level of the work item and the policy it resolves to.
func (f *orchFixture) setLevel(t *testing.T, level int) {
	t.Helper()
	if _, err := f.st.UpdateWork("w1", func(w *store.Work) error { w.Autonomy, w.PolicyJSON = level, Resolve(level).Marshal(); return nil }); err != nil {
		t.Fatal(err)
	}
}

// execPieces are the pieces of the graph the work item runs now, by id.
func (f *orchFixture) execPieces(t *testing.T) (int, map[string]store.WorkPiece) {
	t.Helper()
	w, _ := f.st.GetWork("w1")
	gx, err := f.svc.ExecGraph(w)
	if err != nil || gx == nil {
		t.Fatalf("no executing graph: %v", err)
	}
	out := map[string]store.WorkPiece{}
	for _, r := range gx.Rows {
		out[r.ID] = r
	}
	return gx.Version, out
}

// A revised plan with a new graph keeps what the pieces already did: merged work stays merged, a
// running builder keeps its session and branch, and nothing is started twice.
func TestANewGraphVersionCarriesTheStateOfStartedPieces(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil}, pieceSpec{"c", 1, []string{"a"}})
	f.setLevel(t, 1)
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", true)
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	if got := f.statuses(t); got["a"] != "merged" || got["b"] != "building" || got["c"] != "building" {
		t.Fatalf("setup: %v", got)
	}
	_, before := f.execPieces(t)
	started := len(f.agents.startedPieces())

	f.manager(t, "update_plan", map[string]any{"body": "Plan, version two.", "change_note": "split d out", "change_class": "plan_revision"})
	f.manager(t, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil}, pieceSpec{"c", 1, []string{"a"}}, pieceSpec{"d", 1, []string{"c"}}))

	version, after := f.execPieces(t)
	if version != 2 {
		t.Fatalf("the new graph runs: version %d", version)
	}
	if a := after["a"]; a.Status != "merged" || a.MergedSHA != before["a"].MergedSHA || a.MergedSHA == "" {
		t.Fatalf("merged work stays merged: %+v", a)
	}
	for _, id := range []string{"b", "c"} {
		if p := after[id]; p.Status != "building" || p.SessionID != before[id].SessionID || p.Branch != before[id].Branch || p.Branch == "" {
			t.Fatalf("%s keeps its builder: before %+v after %+v", id, before[id], p)
		}
	}
	if d := after["d"]; d.Status != "planned" {
		t.Fatalf("a new piece starts planned: %+v", d)
	}
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	if got := len(f.agents.startedPieces()); got != started {
		t.Fatalf("a piece was started again: %d builders before, %d after", started, got)
	}
	// The running builder's tools still reach its piece, and the work goes on to the end.
	f.builder(t, "b", "report_progress", map[string]any{"milestone": "halfway"})
	if n := len(f.entriesOfKind(KindPieceMerged)); n != 1 {
		t.Fatalf("one piece merged so far: %d", n)
	}
}

// A graph that leaves out a piece that already started is refused and names it.
func TestANewGraphCannotDropAPieceThatStarted(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil})
	f.setLevel(t, 1)
	f.orch.Reconcile("w1")
	f.manager(t, "update_plan", map[string]any{"body": "Plan, version two.", "change_note": "drop b", "change_class": "plan_revision"})
	_, err := f.svc.Call("w1", RoleManager, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 1, nil}), "")
	if err == nil || !strings.Contains(err.Error(), "b") || !strings.Contains(err.Error(), "started") {
		t.Fatalf("dropping a started piece: %v", err)
	}
	if v, _ := f.execPieces(t); v != 1 {
		t.Fatalf("the running graph is untouched: %d", v)
	}
}

// When the revision needs the owner's approval, the pieces go on while it waits; the new graph takes
// over what they did by the time it is approved, not what they had done when it was submitted.
func TestAnApprovedRevisionTakesOverWhatThePiecesDidWhileItWaited(t *testing.T) {
	f := newOrch(t)
	f.setLevel(t, 7) // a revision after the hand-off is the owner's to approve
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil})
	f.orch.Reconcile("w1")
	f.manager(t, "update_plan", map[string]any{"body": "Plan, version two.", "change_note": "add c", "change_class": "plan_revision"})
	f.manager(t, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil}, pieceSpec{"c", 1, nil}))
	if v, _ := f.execPieces(t); v != 1 {
		t.Fatalf("the proposed graph does not run before it is approved: %d", v)
	}
	_, before := f.execPieces(t)
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", true)
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})
	for i := 0; i < 2; i++ {
		f.orch.Reconcile("w1")
	}
	merged := f.piece(t, "a").MergedSHA
	if merged == "" {
		t.Fatal("setup: a merged while the revision waited")
	}
	if _, err := f.svc.Approve("w1", 2); err != nil {
		t.Fatal(err)
	}
	version, after := f.execPieces(t)
	if version != 2 || after["a"].Status != "merged" || after["a"].MergedSHA != merged {
		t.Fatalf("version %d, a %+v", version, after["a"])
	}
	if b := after["b"]; b.Status != "building" || b.SessionID != before["b"].SessionID {
		t.Fatalf("b keeps its builder: %+v", b)
	}
	started := len(f.agents.startedPieces())
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	if got := f.agents.startedPieces(); len(got) != started+1 { // only c is new
		t.Fatalf("builders started %v", got)
	}
}

// A piece the revision left out that started after the graph was saved is kept, and the owner is told.
func TestAPieceThatStartedAfterTheGraphWasSavedIsKept(t *testing.T) {
	f := newOrch(t)
	f.setLevel(t, 7)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, []string{"a"}})
	f.orch.Reconcile("w1") // a builds, b waits
	f.manager(t, "update_plan", map[string]any{"body": "Plan, version two.", "change_note": "drop b", "change_class": "plan_revision"})
	f.manager(t, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 1, nil}))
	f.builder(t, "a", "report_done", map[string]any{"summary": "x"})
	f.review(t, "a", true)
	f.manager(t, "accept_piece", map[string]any{"piece": "a"})
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	if got := f.statuses(t); got["b"] != "building" {
		t.Fatalf("setup: b started while the revision waited: %v", got)
	}
	started := len(f.agents.startedPieces())
	if _, err := f.svc.Approve("w1", 2); err != nil {
		t.Fatal(err)
	}
	version, after := f.execPieces(t)
	if version != 2 || after["a"].Status != "merged" || after["b"].Status != "building" || after["b"].SessionID == "" {
		t.Fatalf("version %d: a %+v b %+v", version, after["a"], after["b"])
	}
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	if got := len(f.agents.startedPieces()); got != started {
		t.Fatalf("b was started again: %d then %d", started, got)
	}
	if n := len(f.entriesOfKind(KindProgress)); n == 0 {
		t.Fatal("no progress entries")
	}
}
