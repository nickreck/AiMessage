//go:build integration

package work

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

func TestFindOverlaps(t *testing.T) {
	self := func(scopes, changed []string) Activity {
		return Activity{Kind: ActivityCommission, ID: "w1", Title: "Me", Scopes: scopes, Changed: changed}
	}
	other := func(kind, id string, scopes, changed []string) Activity {
		return Activity{Kind: kind, ID: id, Title: "Other " + id, Scopes: scopes, Changed: changed}
	}
	many := func(n int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = fmt.Sprintf("pkg/f%02d.go", i)
		}
		return out
	}
	cases := []struct {
		name   string
		self   Activity
		others []Activity
		want   []Overlap
	}{
		{"empty inputs", Activity{}, nil, []Overlap{}},
		{"self without scopes or changes", self(nil, nil), []Activity{other(ActivityErrand, "s1", nil, []string{"a.go"})}, []Overlap{}},
		{"other without scopes or changes", self([]string{"pkg/**"}, []string{"pkg/a.go"}), []Activity{other(ActivityErrand, "s1", nil, nil)}, []Overlap{}},
		{"no overlap", self([]string{"pkg/a/**"}, []string{"pkg/a/x.go"}), []Activity{other(ActivityCommission, "w2", []string{"pkg/b/**"}, []string{"pkg/b/y.go"})}, []Overlap{}},
		{"scope meets scope, the narrower is recorded", self([]string{"internal/store/**"}, nil), []Activity{other(ActivityCommission, "w2", []string{"internal/store/work.go"}, nil)},
			[]Overlap{{Kind: ActivityCommission, ID: "w2", Title: "Other w2", Basis: []string{BasisScopeScope}, Paths: []string{"internal/store/work.go"}}}},
		{"scope meets scope, the longer prefix is recorded", self([]string{"internal"}, nil), []Activity{other(ActivityCommission, "w2", []string{"internal/store"}, nil)},
			[]Overlap{{Kind: ActivityCommission, ID: "w2", Title: "Other w2", Basis: []string{BasisScopeScope}, Paths: []string{"internal/store"}}}},
		{"my scope meets its changed file", self([]string{"internal/work/**"}, nil), []Activity{other(ActivityErrand, "s1", nil, []string{"internal/work/a.go", "README.md"})},
			[]Overlap{{Kind: ActivityErrand, ID: "s1", Title: "Other s1", Basis: []string{BasisScopeChanged}, Paths: []string{"internal/work/a.go"}}}},
		{"my changed file meets its scope", self(nil, []string{"internal/work/a.go", "docs/x.md"}), []Activity{other(ActivityCommission, "w2", []string{"internal/work/**"}, nil)},
			[]Overlap{{Kind: ActivityCommission, ID: "w2", Title: "Other w2", Basis: []string{BasisChangedScope}, Paths: []string{"internal/work/a.go"}}}},
		{"changed meets changed", self(nil, []string{"a.go", "b.go"}), []Activity{other(ActivityErrand, "s1", nil, []string{"b.go", "c.go"})},
			[]Overlap{{Kind: ActivityErrand, ID: "s1", Title: "Other s1", Basis: []string{BasisChangedChanged}, Paths: []string{"b.go"}}}},
		{"every basis at once, in order", self([]string{"pkg/**"}, []string{"pkg/a.go"}), []Activity{other(ActivityCommission, "w2", []string{"pkg/a.go"}, []string{"pkg/a.go"})},
			[]Overlap{{Kind: ActivityCommission, ID: "w2", Title: "Other w2", Basis: []string{BasisScopeScope, BasisScopeChanged, BasisChangedScope, BasisChangedChanged}, Paths: []string{"pkg/a.go"}}}},
		{"a glob scope matches a file in it", self([]string{"apps/mac/**/*.swift"}, nil), []Activity{other(ActivityErrand, "s1", nil, []string{"apps/mac/Sources/Guild/Rail.swift", "apps/mac/README.md"})},
			[]Overlap{{Kind: ActivityErrand, ID: "s1", Title: "Other s1", Basis: []string{BasisScopeChanged}, Paths: []string{"apps/mac/Sources/Guild/Rail.swift"}}}},
		{"a glob scope misses files outside it", self([]string{"apps/mac/**/*.swift"}, nil), []Activity{other(ActivityErrand, "s1", nil, []string{"apps/mac/README.md", "internal/x.go"})}, []Overlap{}},
		{"a plain prefix covers its subtree only", self([]string{"internal/store"}, nil), []Activity{other(ActivityErrand, "s1", nil, []string{"internal/store/x.go", "internal/storex/y.go"})},
			[]Overlap{{Kind: ActivityErrand, ID: "s1", Title: "Other s1", Basis: []string{BasisScopeChanged}, Paths: []string{"internal/store/x.go"}}}},
		{"self is skipped by id", self([]string{"pkg/**"}, []string{"pkg/a.go"}), []Activity{other(ActivityCommission, "w1", []string{"pkg/**"}, []string{"pkg/a.go"})}, []Overlap{}},
		{"blank and duplicate entries are ignored", self([]string{" ", "pkg/a.go", "pkg/a.go"}, []string{""}), []Activity{other(ActivityErrand, "s1", nil, []string{"pkg/a.go ", "pkg/a.go", ""})},
			[]Overlap{{Kind: ActivityErrand, ID: "s1", Title: "Other s1", Basis: []string{BasisScopeChanged}, Paths: []string{"pkg/a.go"}}}},
		{"paths are capped", self(nil, many(MaxOverlapPaths+7)), []Activity{other(ActivityErrand, "s1", nil, many(MaxOverlapPaths+7))},
			[]Overlap{{Kind: ActivityErrand, ID: "s1", Title: "Other s1", Basis: []string{BasisChangedChanged}, Paths: many(MaxOverlapPaths), Truncated: 7}}},
		{"exactly the cap is not truncated", self(nil, many(MaxOverlapPaths)), []Activity{other(ActivityErrand, "s1", nil, many(MaxOverlapPaths))},
			[]Overlap{{Kind: ActivityErrand, ID: "s1", Title: "Other s1", Basis: []string{BasisChangedChanged}, Paths: many(MaxOverlapPaths)}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := FindOverlaps(c.self, c.others)
			if got == nil {
				t.Fatal("FindOverlaps must return a non-nil slice")
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got  %+v\nwant %+v", got, c.want)
			}
		})
	}
}

func TestFindOverlapsIsSortedAndDeterministic(t *testing.T) {
	self := Activity{Kind: ActivityCommission, ID: "w1", Scopes: []string{"pkg/**"}}
	mk := func(kind, id string) Activity {
		return Activity{Kind: kind, ID: id, Title: id, Changed: []string{"pkg/z.go", "pkg/a.go", "pkg/m.go"}}
	}
	others := []Activity{mk(ActivityErrand, "s2"), mk(ActivityCommission, "w3"), mk(ActivityErrand, "s1"), mk(ActivityCommission, "w2")}
	first := FindOverlaps(self, others)
	var order []string
	for _, o := range first {
		order = append(order, o.Kind+":"+o.ID)
		if strings.Join(o.Paths, ",") != "pkg/a.go,pkg/m.go,pkg/z.go" {
			t.Fatalf("paths are sorted: %v", o.Paths)
		}
	}
	if strings.Join(order, " ") != "commission:w2 commission:w3 errand:s1 errand:s2" {
		t.Fatalf("sorted by kind, then id: %v", order)
	}
	reversed := []Activity{others[3], others[2], others[1], others[0]}
	for i := 0; i < 5; i++ {
		if again := FindOverlaps(self, reversed); !reflect.DeepEqual(again, first) {
			t.Fatalf("the input order changes nothing: %+v vs %+v", again, first)
		}
	}
}

func TestDeclaredScopesSkipSkippedPieces(t *testing.T) {
	f := newSvc(t, 5)
	if got := f.DeclaredScopes(f.work(t), ""); len(got) != 0 || got == nil {
		t.Fatalf("no graph, no scopes: %#v", got)
	}
	g := factory.Graph{RubricVersion: factory.RubricVersion, Pieces: []factory.Piece{
		{ID: "a", Title: "A", Kind: factory.KindBackend, Scope: []string{"pkg/b/**", "pkg/a/**"}},
		{ID: "b", Title: "B", Kind: factory.KindBackend, Scope: []string{"pkg/a/**", "docs/x.md"}},
		{ID: "c", Title: "C", Kind: factory.KindBackend, Scope: []string{"skipped/**"}},
	}}
	raw, _ := json.Marshal(g)
	rows := []store.WorkPiece{
		{ID: "a", Kind: "backend", Status: store.PieceStatusPlanned},
		{ID: "b", Kind: "backend", Status: store.PieceStatusMerged},
		{ID: "c", Kind: "backend", Status: store.PieceStatusSkipped},
	}
	if err := f.st.SaveGraph(store.WorkGraph{WorkID: "w1", Version: 1, GraphJSON: string(raw), PlanGrade: 1}, rows); err != nil {
		t.Fatal(err)
	}
	if got := f.DeclaredScopes(f.work(t), ""); strings.Join(got, ",") != "docs/x.md,pkg/a/**,pkg/b/**" {
		t.Fatalf("union of the pieces' scopes, skipped left out: %v", got)
	}
}

// fakeActivity is an Activity callback that returns what it is given and counts its calls.
type fakeActivity struct {
	mu     sync.Mutex
	self   Activity
	others []Activity
	err    error
	calls  int
}

func (a *fakeActivity) fn(w store.Work) (Activity, []Activity, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.calls++
	self := a.self
	self.ID, self.Kind, self.Title = w.ID, ActivityCommission, w.Title
	return self, a.others, a.err
}

func (a *fakeActivity) set(others []Activity, err error) {
	a.mu.Lock()
	a.others, a.err = others, err
	a.mu.Unlock()
}

func TestRelatedWorkForTheManager(t *testing.T) {
	f := newSvc(t, 5)
	fa := &fakeActivity{self: Activity{Scopes: []string{"internal/work/**"}}}
	fa.set([]Activity{
		{Kind: ActivityErrand, ID: "s1", Title: "Fix typo", Changed: []string{"internal/work/tools.go"}},
		{Kind: ActivityCommission, ID: "w2", Title: "Elsewhere", Scopes: []string{"apps/**"}},
	}, nil)
	f.Activity = fa.fn
	if !ToolAllowed(RoleManager, "related_work") {
		t.Fatal("the manager has related_work")
	}
	out := f.call(t, "related_work", nil, "")
	self, _ := out["self"].(Activity)
	others, _ := out["others"].([]Activity)
	overlaps, _ := out["overlaps"].([]Overlap)
	if self.ID != "w1" || len(others) != 2 {
		t.Fatalf("self and others: %+v %+v", self, others)
	}
	if len(overlaps) != 1 || overlaps[0].ID != "s1" || overlaps[0].Kind != ActivityErrand || strings.Join(overlaps[0].Paths, ",") != "internal/work/tools.go" {
		t.Fatalf("overlaps: %+v", overlaps)
	}
	if es, _ := f.st.EntriesOfKind("w1", KindOverlap); len(es) != 0 {
		t.Fatalf("related_work only reads: %v", es)
	}

	// No other work: empty lists, not nulls.
	fa.set(nil, nil)
	raw, _ := json.Marshal(f.call(t, "related_work", nil, ""))
	if !strings.Contains(string(raw), `"others":[]`) || !strings.Contains(string(raw), `"overlaps":[]`) {
		t.Fatalf("empty lists: %s", raw)
	}

	// A failure to gather is the tool's error.
	fa.set(nil, errors.New("git broke"))
	if _, err := f.Call("w1", RoleManager, "related_work", nil, ""); err == nil || !strings.Contains(err.Error(), "git broke") {
		t.Fatalf("gather error: %v", err)
	}
}

func TestRelatedWorkWithoutActivityErrors(t *testing.T) {
	f := newSvc(t, 5)
	if _, err := f.Call("w1", RoleManager, "related_work", nil, ""); err == nil || !strings.Contains(err.Error(), "related work is not available") {
		t.Fatalf("nil callback: %v", err)
	}
}

func TestRelatedWorkWorksWhileThePullRequestIsOpen(t *testing.T) {
	f := newSvc(t, 5)
	fa := &fakeActivity{}
	f.Activity = fa.fn
	if _, err := f.st.UpdateWork("w1", func(w *store.Work) error { w.Phase = PhasePROpen; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := f.Call("w1", RoleManager, "instruct_worker", map[string]any{"message": "x"}, ""); err == nil {
		t.Fatal("setup: building is refused while the pull request is open")
	}
	if _, err := f.Call("w1", RoleManager, "related_work", nil, ""); err != nil {
		t.Fatalf("related_work is read-only and allowed in a PR phase: %v", err)
	}
	if fa.calls != 1 {
		t.Fatalf("activity gathered once: %d", fa.calls)
	}
}

func TestRelatedWorkIsRefusedToBuildersAndReviewers(t *testing.T) {
	f := newSvc(t, 5)
	fa := &fakeActivity{}
	f.Activity = fa.fn
	if ToolAllowed(RoleWorker, "related_work") || ToolAllowed(RoleReviewer, "related_work") {
		t.Fatal("only the manager lists related_work")
	}
	if _, err := f.CallSession("w1", RoleWorker, "b1", "related_work", nil, ""); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("worker: %v", err)
	}
	if _, err := f.CallSession("w1", RoleReviewer, "r1", "related_work", nil, ""); err == nil || !strings.Contains(err.Error(), "not available") {
		t.Fatalf("reviewer: %v", err)
	}
	if fa.calls != 0 {
		t.Fatalf("a refused call gathers nothing: %d", fa.calls)
	}
}

func TestScanOverlapsNotifiesTheManagerOncePerOverlap(t *testing.T) {
	f := newSvc(t, 5)
	fa := &fakeActivity{self: Activity{Scopes: []string{"internal/work/**"}}}
	fa.set([]Activity{{Kind: ActivityErrand, ID: "s1", Title: "Fix typo", Changed: []string{"internal/work/tools.go"}}}, nil)
	f.Activity = fa.fn
	woken := 0
	f.Wake = func(string) { woken++ }

	got, err := f.ScanOverlaps("w1")
	if err != nil || len(got) != 1 || got[0].ID != "s1" {
		t.Fatalf("scan: %+v %v", got, err)
	}
	es, _ := f.st.EntriesOfKind("w1", KindOverlap)
	if len(es) != 1 {
		t.Fatalf("one notice: %+v", es)
	}
	e := es[0]
	if e.FromRole != RoleSystem || e.ToRole != RoleManager || e.Title != "Overlapping work: Fix typo" {
		t.Fatalf("notice: %+v", e)
	}
	for _, want := range []string{"errand", "Fix typo", "s1", "internal/work/tools.go", "related_work", "risk checkpoint"} {
		if !strings.Contains(e.Body, want) {
			t.Errorf("body lacks %q: %s", want, e.Body)
		}
	}
	ov, _ := e.Data["overlap"].(map[string]any)
	if ov["id"] != "s1" || ov["kind"] != ActivityErrand {
		t.Fatalf("data: %+v", e.Data)
	}
	if pending, _ := f.st.PendingDelivery("w1", RoleManager); len(pending) != 1 || pending[0].ID != e.ID {
		t.Fatalf("the notice is delivered to the manager: %+v", pending)
	}
	if f.changes != 1 || woken != 1 {
		t.Fatalf("changed and woken once: %d %d", f.changes, woken)
	}
	if !strings.Contains(EntryText(e), e.Body) {
		t.Fatalf("delivered text carries the body: %s", EntryText(e))
	}

	// The same overlap again: nothing new.
	if _, err := f.ScanOverlaps("w1"); err != nil {
		t.Fatal(err)
	}
	if es, _ := f.st.EntriesOfKind("w1", KindOverlap); len(es) != 1 || f.changes != 1 || woken != 1 {
		t.Fatalf("a repeat scan appends nothing: %d entries, %d changes, %d wakes", len(es), f.changes, woken)
	}

	// The overlap grows: a new notice.
	fa.set([]Activity{{Kind: ActivityErrand, ID: "s1", Title: "Fix typo", Changed: []string{"internal/work/tools.go", "internal/work/service.go"}}}, nil)
	if _, err := f.ScanOverlaps("w1"); err != nil {
		t.Fatal(err)
	}
	es, _ = f.st.EntriesOfKind("w1", KindOverlap)
	if len(es) != 2 || !strings.Contains(es[1].Body, "internal/work/service.go") || f.changes != 2 {
		t.Fatalf("a grown overlap is announced again: %+v", es)
	}

	// A second overlapping activity gets its own notice; the known one stays quiet.
	fa.set([]Activity{
		{Kind: ActivityErrand, ID: "s1", Title: "Fix typo", Changed: []string{"internal/work/tools.go", "internal/work/service.go"}},
		{Kind: ActivityCommission, ID: "w2", Title: "Other", Scopes: []string{"internal/work/graph.go"}},
	}, nil)
	if got, err := f.ScanOverlaps("w1"); err != nil || len(got) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if es, _ = f.st.EntriesOfKind("w1", KindOverlap); len(es) != 3 || es[2].Title != "Overlapping work: Other" {
		t.Fatalf("%+v", es)
	}
}

func TestScanOverlapsWithoutOverlapAppendsNothing(t *testing.T) {
	f := newSvc(t, 5)
	fa := &fakeActivity{self: Activity{Scopes: []string{"internal/work/**"}}}
	fa.set([]Activity{{Kind: ActivityErrand, ID: "s1", Changed: []string{"apps/x.swift"}}}, nil)
	f.Activity = fa.fn
	got, err := f.ScanOverlaps("w1")
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("%#v %v", got, err)
	}
	if es, _ := f.st.EntriesOfKind("w1", KindOverlap); len(es) != 0 || f.changes != 0 {
		t.Fatalf("%+v", es)
	}
}

func TestScanOverlapsOfAClosedItemDoesNothing(t *testing.T) {
	for _, mutate := range []func(*store.Work){
		func(w *store.Work) { w.Closed = true },
		func(w *store.Work) { w.Phase = PhaseCancelled },
	} {
		f := newSvc(t, 5)
		fa := &fakeActivity{self: Activity{Scopes: []string{"pkg/**"}}}
		fa.set([]Activity{{Kind: ActivityErrand, ID: "s1", Changed: []string{"pkg/a.go"}}}, nil)
		f.Activity = fa.fn
		if _, err := f.st.UpdateWork("w1", func(w *store.Work) error { mutate(w); return nil }); err != nil {
			t.Fatal(err)
		}
		got, err := f.ScanOverlaps("w1")
		if err != nil || len(got) != 0 {
			t.Fatalf("%+v %v", got, err)
		}
		if es, _ := f.st.EntriesOfKind("w1", KindOverlap); len(es) != 0 || fa.calls != 0 {
			t.Fatalf("closed: %d entries, %d gathers", len(es), fa.calls)
		}
	}
}

func TestScanOverlapsActivityErrorAppendsNothing(t *testing.T) {
	f := newSvc(t, 5)
	fa := &fakeActivity{}
	fa.set([]Activity{{Kind: ActivityErrand, ID: "s1", Changed: []string{"pkg/a.go"}}}, errors.New("git broke"))
	f.Activity = fa.fn
	if _, err := f.ScanOverlaps("w1"); err == nil || !strings.Contains(err.Error(), "git broke") {
		t.Fatalf("error returned: %v", err)
	}
	if es, _ := f.st.EntriesOfKind("w1", KindOverlap); len(es) != 0 || f.changes != 0 {
		t.Fatalf("%+v", es)
	}
}

func TestScanOverlapsUnknownItemOrNoActivity(t *testing.T) {
	f := newSvc(t, 5)
	if _, err := f.ScanOverlaps("nope"); err == nil {
		t.Fatal("an unknown work item is an error")
	}
	if got, err := f.ScanOverlaps("w1"); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("no activity callback scans nothing: %#v %v", got, err)
	}
}

func TestOverlapKeyFollowsThePaths(t *testing.T) {
	a := Overlap{Kind: ActivityErrand, ID: "s1", Paths: []string{"a.go", "b.go"}}
	b := a
	b.Paths = []string{"a.go", "b.go", "c.go"}
	c := a
	c.Truncated = 3
	d := a
	d.ID = "s2"
	keys := map[string]bool{overlapKey("w1", a): true, overlapKey("w1", b): true, overlapKey("w1", c): true, overlapKey("w1", d): true, overlapKey("w2", a): true}
	if len(keys) != 5 {
		t.Fatalf("every difference makes a new key: %v", keys)
	}
	if overlapKey("w1", a) != overlapKey("w1", Overlap{Kind: ActivityErrand, ID: "s1", Title: "renamed", Basis: []string{BasisChangedChanged}, Paths: []string{"a.go", "b.go"}}) {
		t.Fatal("the key depends on the other work and the paths only")
	}
	if !strings.HasPrefix(overlapKey("w1", a), "overlap:w1:errand:s1:") {
		t.Fatal(overlapKey("w1", a))
	}
}

func TestOverlapScanSoonAfterSubmitPlanGraph(t *testing.T) {
	f := newSvc(t, 5)
	env := newTestEnv(factory.Budget{})
	f.Routing = func(store.Work) RoutingEnv { return env }
	var asked []string
	f.OverlapScanSoon = func(id string) { asked = append(asked, id) }
	if _, err := f.Call("w1", RoleManager, "update_plan", map[string]any{"body": "Plan.", "change_note": "first", "change_class": "plan_revision"}, ""); err != nil {
		t.Fatal(err)
	}
	if len(asked) != 0 {
		t.Fatalf("not before a graph: %v", asked)
	}
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", graphArgs("a", answers(factory.DefaultGrading().FactIDs()), "pkg/a.go"), ""); err != nil {
		t.Fatal(err)
	}
	if strings.Join(asked, ",") != "w1" {
		t.Fatalf("a stored graph asks for a scan: %v", asked)
	}
	// A refused graph does not.
	if _, err := f.Call("w1", RoleManager, "submit_plan_graph", map[string]any{}, ""); err == nil {
		t.Fatal("setup: an empty graph is refused")
	}
	if len(asked) != 1 {
		t.Fatalf("a refused graph asks for nothing: %v", asked)
	}
}

func TestOverlapScanSoonAfterPieceMerged(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil})
	var mu sync.Mutex
	var asked []string
	f.svc.OverlapScanSoon = func(id string) { mu.Lock(); asked = append(asked, id); mu.Unlock() }
	f.orch.Reconcile("w1")
	mu.Lock()
	before := len(asked)
	mu.Unlock()
	f.finishPiece(t, "a")
	if got := f.statuses(t); got["a"] != "merged" {
		t.Fatalf("setup: %v", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(asked) != before+1 || asked[len(asked)-1] != "w1" {
		t.Fatalf("a merged piece asks for a scan once: before %d, now %v", before, asked)
	}
	// Merging the same piece again changes nothing and asks for nothing.
	if err := f.svc.PieceMerged("w1", "a", "abc"); err != nil {
		t.Fatal(err)
	}
	if len(asked) != before+1 {
		t.Fatalf("a repeat merge asks for nothing: %v", asked)
	}
}

func TestManagerToolsListRelatedWork(t *testing.T) {
	for _, tl := range ManagerTools() {
		if tl.Name == "related_work" {
			for _, want := range []string{"commissions", "errands", "same repo", "overlap", "submit_plan_graph", "accept_piece", "complete_work"} {
				if !strings.Contains(tl.Description, want) {
					t.Errorf("description lacks %q", want)
				}
			}
			return
		}
	}
	t.Fatal("related_work is a manager tool")
}
