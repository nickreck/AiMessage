package work

import (
	"encoding/json"
	"testing"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// pieceAssignment is the assignment stored on a piece row.
func pieceAssignment(t *testing.T, row store.WorkPiece) factory.Assignment {
	t.Helper()
	var a factory.Assignment
	if err := json.Unmarshal([]byte(row.AssignmentJSON), &a); err != nil {
		t.Fatalf("assignment of %s: %v", row.ID, err)
	}
	return a
}

// requireEstimate checks that an entry's data carries the three estimate keys, equal to the
// assignment's, and that the point lies inside the range.
func requireEstimate(t *testing.T, what string, data map[string]any, a factory.Assignment) {
	t.Helper()
	if a.EstBaseMicros <= 0 {
		t.Fatalf("%s: the assignment has no base estimate: %+v", what, a)
	}
	for key, want := range map[string]int64{"est_low_micros": a.EstLowMicros, "est_base_micros": a.EstBaseMicros, "est_high_micros": a.EstHighMicros} {
		if got, ok := data[key].(float64); !ok || int64(got) != want {
			t.Errorf("%s: %s = %v, want %d", what, key, data[key], want)
		}
	}
	if !(a.EstLowMicros <= a.EstBaseMicros && a.EstBaseMicros <= a.EstHighMicros) {
		t.Errorf("%s: low %d, base %d, high %d are out of order", what, a.EstLowMicros, a.EstBaseMicros, a.EstHighMicros)
	}
}

func TestRoutingAndPlanGradedEntriesCarryTheBaseEstimate(t *testing.T) {
	f := newOrch(t)
	f.readyWork(t)
	f.setEnv(newTestEnv(factory.Budget{}))
	f.manager(t, "submit_plan_graph", multiGraphArgs(pieceSpec{"a", 2, nil}, pieceSpec{"b", 3, nil}))
	rows, err := f.st.Pieces("w1", 1)
	if err != nil || len(rows) != 2 {
		t.Fatalf("pieces: %v %v", rows, err)
	}
	var sum int64
	routing := f.entriesOfKind(KindRouting)
	if len(routing) != 2 {
		t.Fatalf("%d routing entries", len(routing))
	}
	for _, e := range routing {
		id, _ := e.Data["piece"].(string)
		a := pieceAssignment(t, f.piece(t, id))
		requireEstimate(t, "routing "+id, e.Data, a)
		sum += a.EstBaseMicros
	}
	graded := f.entriesOfKind(KindPlanGraded)
	if len(graded) != 1 {
		t.Fatalf("%d plan_graded entries", len(graded))
	}
	if got, ok := graded[0].Data["estimate_base_micros"].(float64); !ok || int64(got) != sum {
		t.Errorf("estimate_base_micros = %v, want the sum of the pieces' bases %d", graded[0].Data["estimate_base_micros"], sum)
	}
	// The existing keys are unchanged.
	for _, key := range []string{"estimate_low_usd", "estimate_high_usd", "estimate_low_micros", "estimate_high_micros"} {
		if _, ok := graded[0].Data[key]; !ok {
			t.Errorf("plan_graded lost %s", key)
		}
	}
}

func TestPieceStartedCarriesTheClaimedEstimate(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 2, nil})
	f.orch.Reconcile("w1")
	row := f.piece(t, "a")
	started := f.entriesOfKind(KindPieceStarted)
	if len(started) != 1 {
		t.Fatalf("%d piece_started entries", len(started))
	}
	requireEstimate(t, "piece_started", started[0].Data, pieceAssignment(t, row))
	if want := float64(row.EstLowMicros); started[0].Data["est_low_micros"] != want {
		t.Errorf("est_low_micros %v differs from the piece row's %v", started[0].Data["est_low_micros"], want)
	}
}

func TestPieceEscalatedCarriesTheNewEstimate(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.o.ConsultLimit = func() int { return 2 }
	f.svc.ConsultWait = 1
	f.orch.Reconcile("w1")
	started := pieceAssignment(t, f.piece(t, "a"))
	for i := 0; i < 3; i++ {
		f.builder(t, "a", "consult_manager", map[string]any{"kind": "ambiguity", "question": "q"})
	}
	f.orch.Reconcile("w1")
	row := f.piece(t, "a")
	if row.Escalations != 1 {
		t.Fatalf("%+v", row)
	}
	escalated := f.entriesOfKind(KindPieceEscalated)
	if len(escalated) != 1 {
		t.Fatalf("%d piece_escalated entries", len(escalated))
	}
	next := pieceAssignment(t, row)
	requireEstimate(t, "piece_escalated", escalated[0].Data, next)
	if next.EstBaseMicros == started.EstBaseMicros {
		t.Errorf("the escalated estimate %d should differ from the first builder's", next.EstBaseMicros)
	}
}

// A base the ledger cannot know is left out, never written as zero: the evaluation reads a present
// base as the point estimate.
func TestPieceStartedWithoutAReadableAssignmentHasNoBase(t *testing.T) {
	for name, stored := range map[string]string{"corrupt": "{not json", "empty": ""} {
		t.Run(name, func(t *testing.T) {
			f := newOrch(t)
			f.graphWork(t, pieceSpec{"a", 2, nil})
			f.orch.Reconcile("w1")
			session := "replacement-session"
			if _, _, err := f.st.ChangePiece("w1", 1, "a", nil, func(p *store.WorkPiece) bool {
				p.SessionID, p.AssignmentJSON = session, stored
				return true
			}); err != nil {
				t.Fatal(err)
			}
			if err := f.svc.PieceStarted("w1", "a", session, "worktree", "branch"); err != nil {
				t.Fatal(err)
			}
			row := f.piece(t, "a")
			var got *store.WorkEntry
			for _, e := range f.entriesOfKind(KindPieceStarted) {
				if e.Data["session"] == session {
					got = &e
				}
			}
			if got == nil {
				t.Fatal("no piece_started entry for the replacement session")
			}
			if low, _ := got.Data["est_low_micros"].(float64); int64(low) != row.EstLowMicros || row.EstLowMicros == 0 {
				t.Errorf("est_low_micros %v, want the row's %d", got.Data["est_low_micros"], row.EstLowMicros)
			}
			if high, _ := got.Data["est_high_micros"].(float64); int64(high) != row.EstHighMicros {
				t.Errorf("est_high_micros %v, want the row's %d", got.Data["est_high_micros"], row.EstHighMicros)
			}
			if base, present := got.Data["est_base_micros"]; present {
				t.Errorf("est_base_micros = %v, want the key left out", base)
			}
		})
	}
}

func TestAddEstimateLeavesOutAnUnknownBase(t *testing.T) {
	known, unknown := map[string]any{}, map[string]any{}
	addEstimate(known, 1, 3, 2)
	addEstimate(unknown, 1, 3, 0)
	if known["est_base_micros"] != int64(2) {
		t.Errorf("known base: %v", known)
	}
	if _, present := unknown["est_base_micros"]; present || unknown["est_low_micros"] != int64(1) || unknown["est_high_micros"] != int64(3) {
		t.Errorf("unknown base: %v", unknown)
	}
}
