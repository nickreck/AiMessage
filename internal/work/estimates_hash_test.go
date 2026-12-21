package work

import (
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// tunedEnv is a routing environment whose token table is not the default, so its hash tells it
// apart from DefaultEstimates().
func tunedEnv(budget factory.Budget) (RoutingEnv, string) {
	env := newTestEnv(budget)
	env.Config.Estimates.LowFactor = 0.5
	return env, env.Config.Estimates.Hash()
}

func requireHash(t *testing.T, what string, data map[string]any, want string) {
	t.Helper()
	if got, _ := data["estimates_hash"].(string); got != want || want == "" {
		t.Errorf("%s: estimates_hash = %v, want %q", what, data["estimates_hash"], want)
	}
}

func TestRoutingAndPlanGradedEntriesCarryTheEstimatesHash(t *testing.T) {
	f := newOrch(t)
	f.readyWork(t)
	env, want := tunedEnv(factory.Budget{})
	f.setEnv(env)
	f.manager(t, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 2, nil}, pieceSpec{"b", 3, nil}))
	routing := f.entriesOfKind(KindRouting)
	if len(routing) != 2 {
		t.Fatalf("%d routing entries", len(routing))
	}
	for _, e := range routing {
		requireHash(t, "routing", e.Data, want)
	}
	graded := f.entriesOfKind(KindPlanGraded)
	if len(graded) != 1 {
		t.Fatalf("%d plan_graded entries", len(graded))
	}
	requireHash(t, "plan_graded", graded[0].Data, want)
}

// A blocked piece's routing entry only gains the key: it still has no estimate.
func TestBlockedRoutingEntryCarriesTheEstimatesHash(t *testing.T) {
	f := newOrch(t)
	f.readyWork(t)
	env, want := tunedEnv(factory.Budget{Limited: true, RemainingMicros: 1})
	f.setEnv(env)
	f.manager(t, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 3, nil}))
	routing := f.entriesOfKind(KindRouting)
	if len(routing) != 1 || routing[0].Data["status"] != string(factory.StatusBlocked) {
		t.Fatalf("want one blocked routing entry: %+v", routing)
	}
	requireHash(t, "blocked routing", routing[0].Data, want)
}

// The hash is the table in force when the entry is written, not when the plan was routed.
func TestLiveEntriesCarryTheTableInForceWhenWritten(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	env, want := tunedEnv(factory.Budget{})
	f.setEnv(env)
	f.orch.o.ConsultLimit = func() int { return 2 }
	f.svc.ConsultWait = 1
	f.orch.Reconcile("w1")

	started := f.entriesOfKind(KindPieceStarted)
	if len(started) != 1 {
		t.Fatalf("%d piece_started entries", len(started))
	}
	requireHash(t, "piece_started", started[0].Data, want)
	var live *store.WorkEntry
	for _, e := range f.entriesOfKind(KindRouting) {
		if e.Data["live"] == true {
			live = &e
		}
	}
	if live == nil {
		t.Fatal("no live routing entry")
	}
	requireHash(t, "live routing", live.Data, want)

	// The owner tunes the table, then the piece escalates: the new entry names the new table.
	env2 := env
	env2.Config.Estimates.HighFactor = 3
	f.setEnv(env2)
	for i := 0; i < 3; i++ {
		f.builder(t, "a", "consult_manager", map[string]any{"kind": "ambiguity", "question": "q"})
	}
	f.orch.Reconcile("w1")
	escalated := f.entriesOfKind(KindPieceEscalated)
	if len(escalated) != 1 {
		t.Fatalf("%d piece_escalated entries", len(escalated))
	}
	requireHash(t, "piece_escalated", escalated[0].Data, env2.Config.Estimates.Hash())
	if env2.Config.Estimates.Hash() == want {
		t.Fatal("the test did not change the table")
	}
}

func TestOwnerRouteOverrideEntryCarriesTheEstimatesHash(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 2, nil})
	env, want := tunedEnv(factory.Budget{})
	f.setEnv(env)
	if _, err := f.svc.RoutePiece("w1", "a", "sonnet", "low"); err != nil {
		t.Fatal(err)
	}
	routing := f.entriesOfKind(KindRouting)
	if len(routing) != 1 {
		t.Fatalf("%d routing entries", len(routing))
	}
	requireHash(t, "override routing", routing[0].Data, want)
}

// Without routing the table is unknown: the key is left out, never written empty.
func TestEntriesWithoutRoutingLeaveTheEstimatesHashOut(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 2, nil})
	f.orch.Reconcile("w1")
	const session = "replacement-session"
	if _, _, err := f.st.ChangePiece("w1", 1, "a", nil, func(p *store.WorkPiece) bool {
		p.SessionID = session
		return true
	}); err != nil {
		t.Fatal(err)
	}
	f.svc.Routing = nil
	if err := f.svc.PieceStarted("w1", "a", session, "worktree", "branch"); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range f.entriesOfKind(KindPieceStarted) {
		if e.Data["session"] != session {
			continue
		}
		found = true
		if h, present := e.Data["estimates_hash"]; present {
			t.Errorf("estimates_hash = %v, want the key left out", h)
		}
	}
	if !found {
		t.Fatal("no piece_started entry for the replacement session")
	}
}

func TestAddEstimatesHash(t *testing.T) {
	known, unknown := map[string]any{}, map[string]any{}
	addEstimatesHash(known, "abc")
	addEstimatesHash(unknown, "")
	if known["estimates_hash"] != "abc" {
		t.Errorf("known: %v", known)
	}
	if _, present := unknown["estimates_hash"]; present {
		t.Errorf("unknown: %v", unknown)
	}
}
