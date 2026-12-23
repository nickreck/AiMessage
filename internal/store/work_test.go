//go:build integration

package store

import (
	"database/sql"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func workStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.SaveWork(Work{ID: "w1", Title: "t", Repo: "r", Objective: "o", Autonomy: 3, Phase: "planning", ManagerSession: "m1"}); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWorkRoundTripAndUpdate(t *testing.T) {
	s := workStore(t)
	w, err := s.GetWork("w1")
	if err != nil || w.Title != "t" || w.Autonomy != 3 || w.Phase != "planning" || w.CreatedAt.IsZero() {
		t.Fatalf("%+v %v", w, err)
	}
	if _, err := s.GetWork("nope"); err != ErrNoWork {
		t.Fatalf("got %v", err)
	}
	got, err := s.UpdateWork("w1", func(w *Work) error { w.Phase = "awaiting_approval"; w.Paused = true; return nil })
	if err != nil || got.Phase != "awaiting_approval" || !got.Paused {
		t.Fatalf("%+v %v", got, err)
	}
	open, _ := s.ListWork(false)
	if len(open) != 1 {
		t.Fatalf("%v", open)
	}
	if _, err := s.UpdateWork("w1", func(w *Work) error { w.Closed = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if open, _ = s.ListWork(false); len(open) != 0 {
		t.Fatalf("closed items are not open: %v", open)
	}
	if all, _ := s.ListWork(true); len(all) != 1 {
		t.Fatalf("%v", all)
	}
	if m, err := s.WorkOfSession("m1"); err != nil || m.ID != "w1" {
		t.Fatalf("%+v %v", m, err)
	}
}

func TestLedgerAppendIsIdempotentOnKey(t *testing.T) {
	s := workStore(t)
	first, created, err := s.AppendEntry(WorkEntry{WorkID: "w1", Kind: "checkpoint", Title: "a", IdemKey: "k1", Data: map[string]any{"x": 1.0}})
	if err != nil || !created || first.ID == 0 {
		t.Fatalf("%+v %v %v", first, created, err)
	}
	again, created, err := s.AppendEntry(WorkEntry{WorkID: "w1", Kind: "checkpoint", Title: "b", IdemKey: "k1"})
	if err != nil || created || again.ID != first.ID || again.Title != "a" || again.Data["x"] != 1.0 {
		t.Fatalf("second append must return the first: %+v %v %v", again, created, err)
	}
	// Entries without a key never collide.
	for i := 0; i < 2; i++ {
		if _, created, err := s.AppendEntry(WorkEntry{WorkID: "w1", Kind: "progress"}); err != nil || !created {
			t.Fatal(created, err)
		}
	}
	all, _ := s.ListEntries("w1", 0, 0)
	if len(all) != 3 {
		t.Fatalf("want 3 rows, got %d", len(all))
	}
	after, _ := s.ListEntries("w1", first.ID, 0)
	if len(after) != 2 || after[0].ID <= first.ID {
		t.Fatalf("after: %+v", after)
	}
	last, _ := s.LastEntries("w1", 2)
	if len(last) != 2 || last[0].ID >= last[1].ID {
		t.Fatalf("last two, oldest first: %+v", last)
	}
}

func TestClaimDeliveryHasOneWinner(t *testing.T) {
	s := workStore(t)
	e, _, err := s.AppendEntry(WorkEntry{WorkID: "w1", Kind: "directive", ToRole: "manager"})
	if err != nil {
		t.Fatal(err)
	}
	pending, _ := s.PendingDelivery("w1", "manager")
	if len(pending) != 1 {
		t.Fatalf("%v", pending)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if ok, err := s.ClaimDelivery(e.ID, time.Now()); err != nil {
				t.Error(err)
			} else if ok {
				wins.Add(1)
			}
		}()
	}
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatalf("%d claims won, want exactly 1", wins.Load())
	}
	if pending, _ = s.PendingDelivery("w1", "manager"); len(pending) != 0 {
		t.Fatalf("a claimed entry is no longer pending: %v", pending)
	}
	got, _ := s.GetEntry(e.ID)
	if got.DeliveredAt == nil {
		t.Fatal("delivered_at not set")
	}
}

func TestOwnerItemsAndResolve(t *testing.T) {
	s := workStore(t)
	q, _, _ := s.AppendEntry(WorkEntry{WorkID: "w1", Kind: "owner_question"})
	a, _, _ := s.AppendEntry(WorkEntry{WorkID: "w1", Kind: "approval_request"})
	_, _, _ = s.AppendEntry(WorkEntry{WorkID: "w1", Kind: "checkpoint"})
	items, _ := s.OwnerItems("w1")
	if len(items) != 2 {
		t.Fatalf("%v", items)
	}
	if ok, _ := s.ResolveEntry(q.ID, time.Now()); !ok {
		t.Fatal("first resolve wins")
	}
	if ok, _ := s.ResolveEntry(q.ID, time.Now()); ok {
		t.Fatal("second resolve must report false")
	}
	items, _ = s.OwnerItems("w1")
	if len(items) != 1 || items[0].ID != a.ID {
		t.Fatalf("%v", items)
	}
}

func TestPlanVersionsAreMonotonicAndOneProposed(t *testing.T) {
	s := workStore(t)
	p1, err := s.SavePlan("w1", "one", "", "", PlanCurrent)
	if err != nil || p1.Version != 1 {
		t.Fatalf("%+v %v", p1, err)
	}
	p2, _ := s.SavePlan("w1", "two", "n", "scope", PlanProposed)
	p3, _ := s.SavePlan("w1", "three", "n", "scope", PlanProposed)
	if p2.Version != 2 || p3.Version != 3 {
		t.Fatalf("versions %d %d", p2.Version, p3.Version)
	}
	plans, _ := s.ListPlans("w1")
	states := []string{plans[0].State, plans[1].State, plans[2].State}
	if states[0] != PlanCurrent || states[1] != PlanSuperseded || states[2] != PlanProposed {
		t.Fatalf("a newer proposal supersedes the older one: %v", states)
	}
	if w, _ := s.GetWork("w1"); w.PlanVersion != 3 {
		t.Fatalf("plan_version %d", w.PlanVersion)
	}
	// An old proposal can no longer be settled.
	if _, ok, _ := s.ResolveProposed("w1", 2, true); ok {
		t.Fatal("superseded version must not be approvable")
	}
	got, ok, err := s.ResolveProposed("w1", 3, true)
	if err != nil || !ok || got.State != PlanCurrent {
		t.Fatalf("%+v %v %v", got, ok, err)
	}
	if _, ok, _ := s.ResolveProposed("w1", 3, true); ok {
		t.Fatal("approving twice changes nothing")
	}
	cur, found, _ := s.PlanInState("w1", PlanCurrent)
	if !found || cur.Version != 3 {
		t.Fatalf("%+v", cur)
	}
	if p1, _ = s.GetPlan("w1", 1); p1.State != PlanSuperseded {
		t.Fatalf("the approved version supersedes the old current: %+v", p1)
	}
	p4, _ := s.SavePlan("w1", "four", "", "", PlanProposed)
	rej, ok, _ := s.ResolveProposed("w1", p4.Version, false)
	if !ok || rej.State != PlanRejected {
		t.Fatalf("%+v", rej)
	}
	if cur, _, _ = s.PlanInState("w1", PlanCurrent); cur.Version != 3 {
		t.Fatalf("a rejected proposal leaves the current plan: %+v", cur)
	}
	if _, err := s.SavePlan("w1", "x", "", "", "bogus"); err == nil {
		t.Fatal("state must be checked")
	}
}

func TestWorkTablesMigrateOnAnOldDatabase(t *testing.T) {
	path := seedDB(t, migrations[:15])
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if err := s.SaveWork(Work{ID: "w", Title: "x", Autonomy: 2, Phase: "planning"}); err != nil {
		t.Fatal(err)
	}
	if w, err := s.GetWork("w"); err != nil || w.Autonomy != 2 {
		t.Fatalf("%+v %v", w, err)
	}
}

// The slider went from 5 to 9 positions: the migration moves each stored level n to 2n-1, in the
// column and in the stored policy JSON, and leaves anything else alone.
func TestAutonomyScaleMigration(t *testing.T) {
	last := migrationIndex(t, "autonomy * 2 - 1")
	path := seedDB(t, migrations[:last])
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range [][3]any{
		{"a", 3, `{"level":3,"name":"Balanced"}`}, {"b", 0, ""}, {"c", 5, `{not json`},
		{"d", 1, `{"level":1}`}, {"e", 2, `[1,2]`}, {"f", 4, `{"name":"no level"}`},
	} {
		if _, err := db.Exec(`INSERT INTO work(id, autonomy, policy_json, created_at, updated_at) VALUES (?, ?, ?, 1, 1)`, r[0], r[1], r[2]); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.Close()
	for range 2 { // opening again must not convert twice
		s, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]struct {
			level  int
			policy string
		}{
			"a": {5, `{"level":5,"name":"Balanced"}`}, "b": {0, ""}, "c": {9, `{not json`},
			"d": {1, `{"level":1}`}, "e": {3, `[1,2]`}, "f": {7, `{"name":"no level"}`},
		}
		for id, w := range want {
			got, err := s.GetWork(id)
			if err != nil || got.Autonomy != w.level || got.PolicyJSON != w.policy {
				t.Errorf("%s: %+v %v, want %+v", id, got, err, w)
			}
		}
		_ = s.Close()
	}
}

// migrationIndex is the position of the migration whose text contains needle.
func migrationIndex(t *testing.T, needle string) int {
	t.Helper()
	for i, m := range migrations {
		if strings.Contains(m, needle) {
			return i
		}
	}
	t.Fatalf("no migration contains %q", needle)
	return -1
}

// The review migration adds the review columns with empty defaults to existing rows.
func TestReviewColumnsMigration(t *testing.T) {
	path := seedDB(t, migrations[:migrationIndex(t, "review_round")])
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO work(id, created_at, updated_at) VALUES ('w', 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO work_pieces(work_id, id, version) VALUES ('w', 'p', 1)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p, ok, err := s.GetPiece("w", 1, "p")
	if err != nil || !ok || p.ReviewRound != 0 || p.ReviewerSession != "" {
		t.Fatalf("%+v %v %v", p, ok, err)
	}
	w, err := s.GetWork("w")
	if err != nil || w.IntegrationReviewer != "" {
		t.Fatalf("%+v %v", w, err)
	}
	if _, _, err := s.ChangePiece("w", 1, "p", nil, func(p *WorkPiece) bool { p.ReviewRound, p.ReviewerSession = 2, "rv"; return true }); err != nil {
		t.Fatal(err)
	}
	if p, _, _ := s.GetPiece("w", 1, "p"); p.ReviewRound != 2 || p.ReviewerSession != "rv" {
		t.Fatalf("%+v", p)
	}
}

// A work item records the rubrics it was created with; they survive every later update of the row,
// and an item saved without them has none (it uses the shipped rubrics).
func TestWorkRecordsItsRubricsOnce(t *testing.T) {
	s := workStore(t)
	if w, _ := s.GetWork("w1"); w.RubricsJSON != "" || w.RubricsHash != "" {
		t.Fatalf("an item saved without rubrics has none: %+v", w)
	}
	if err := s.SaveWork(Work{ID: "w2", Title: "t", Repo: "r", Objective: "o", Autonomy: 3, Phase: "planning", ManagerSession: "m2", RubricsJSON: `{"grading":{}}`, RubricsHash: "abc123abc123"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateWork("w2", func(w *Work) error {
		w.Phase = "ready"
		w.RubricsJSON = "changed"
		w.RubricsHash = "changed"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWork(Work{ID: "w2", Title: "t2", Repo: "r", Objective: "o", Autonomy: 3, Phase: "ready", ManagerSession: "m2", RubricsJSON: "other", RubricsHash: "other"}); err != nil {
		t.Fatal(err)
	}
	w, _ := s.GetWork("w2")
	if w.RubricsJSON != `{"grading":{}}` || w.RubricsHash != "abc123abc123" || w.Phase != "ready" || w.Title != "t2" {
		t.Fatalf("the recorded rubrics must never change: %+v", w)
	}
}

// A work item's review strictness round-trips, is 0 when not set, and never changes after creation.
func TestWorkRecordsItsReviewLimitsOnce(t *testing.T) {
	s := workStore(t)
	if w, _ := s.GetWork("w1"); w.ReviewRounds != 0 || w.ConsultLimit != 0 {
		t.Fatalf("an item saved without limits has 0 (the settings apply): %+v", w)
	}
	if err := s.SaveWork(Work{ID: "w2", Title: "t", Repo: "r", Objective: "o", Autonomy: 3, Phase: "planning", ManagerSession: "m2", ReviewRounds: 1, ConsultLimit: 2}); err != nil {
		t.Fatal(err)
	}
	if w, _ := s.GetWork("w2"); w.ReviewRounds != 1 || w.ConsultLimit != 2 {
		t.Fatalf("%+v", w)
	}
	if _, err := s.UpdateWork("w2", func(w *Work) error {
		w.Phase, w.ReviewRounds, w.ConsultLimit = "ready", 9, 99
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if ws, _ := s.ListWork(false); len(ws) == 0 {
		t.Fatal("no work listed")
	} else {
		for _, w := range ws {
			if w.ID == "w2" && (w.ReviewRounds != 1 || w.ConsultLimit != 2 || w.Phase != "ready") {
				t.Fatalf("the limits are set once: %+v", w)
			}
		}
	}
}

func TestWorkClientKeyIsUniqueAndFindable(t *testing.T) {
	s := openTest(t)
	a := Work{ID: "a", Title: "A", Phase: "planning", ClientKey: "key-1"}
	if err := s.SaveWork(a); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveWork(Work{ID: "b", Title: "B", Phase: "planning", ClientKey: "key-1"}); err == nil {
		t.Fatal("a second item with the same key")
	}
	// Items without a key never collide.
	for _, id := range []string{"c", "d"} {
		if err := s.SaveWork(Work{ID: id, Title: id, Phase: "planning"}); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.WorkByClientKey("key-1")
	if err != nil || got.ID != "a" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := s.WorkByClientKey("nope"); err != ErrNoWork {
		t.Fatalf("%v", err)
	}
	if _, err := s.WorkByClientKey(""); err != ErrNoWork {
		t.Fatalf("an empty key finds nothing: %v", err)
	}
	// The key is set when the item is created and not changed by later saves.
	a.Title = "A2"
	a.ClientKey = "other"
	if err := s.SaveWork(a); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.GetWork("a"); got.ClientKey != "key-1" || got.Title != "A2" {
		t.Fatalf("%+v", got)
	}
}
