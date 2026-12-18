package work

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/nickreck/aimessage/internal/store"
)

// TestStateMachineTable runs every owner action against every state of a work item (phase, paused,
// closed). An action that is not allowed answers ErrClosed or ErrConflict (the API's 409); one that
// is allowed succeeds, and repeating it changes nothing.
func TestStateMachineTable(t *testing.T) {
	type action struct {
		name string
		do   func(s *Service, id string) error
		// openOK is how the action ends on an open item with nothing special waiting: nil, or the
		// error that means 409.
		openErr error
	}
	actions := []action{
		{"pause", func(s *Service, id string) error { _, err := s.SetPaused(id, true); return err }, nil},
		{"resume", func(s *Service, id string) error { _, err := s.SetPaused(id, false); return err }, nil},
		{"message", func(s *Service, id string) error { _, err := s.SendMessage(id, "hi"); return err }, nil},
		{"autonomy", func(s *Service, id string) error { _, err := s.SetAutonomy(id, 2); return err }, nil},
		{"shape", func(s *Service, id string) error { _, err := s.SetShape(id, "outcome"); return err }, nil},
		{"cap", func(s *Service, id string) error { _, err := s.SetCap(id, 5); return err }, nil},
		{"approve nothing waiting", func(s *Service, id string) error { _, err := s.Approve(id, 1); return err }, ErrConflict},
		{"reject nothing waiting", func(s *Service, id string) error { _, err := s.Reject(id, 1, "no"); return err }, ErrConflict},
		{"approve unknown version", func(s *Service, id string) error { _, err := s.Approve(id, 9); return err }, ErrConflict},
		{"cancel", func(s *Service, id string) error { _, err := s.Finish(id, true); return err }, nil},
		{"close", func(s *Service, id string) error { _, err := s.Finish(id, false); return err }, nil},
	}
	// Cancel and close are idempotent on a closed item: they are the way out.
	endings := map[string]bool{"cancel": true, "close": true}

	type state struct {
		name   string
		phase  string
		paused bool
		closed bool
	}
	var states []state
	for _, ph := range []string{PhasePlanning, PhaseAwaitingApproval, PhaseReady, PhaseImplementing, PhaseVerifying, PhaseDone, PhaseCancelled} {
		for _, paused := range []bool{false, true} {
			for _, closed := range []bool{false, true} {
				states = append(states, state{fmt.Sprintf("%s/paused=%v/closed=%v", ph, paused, closed), ph, paused, closed})
			}
		}
	}
	for _, st := range states {
		for _, a := range actions {
			t.Run(st.name+"/"+a.name, func(t *testing.T) {
				db, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = db.Close() })
				svc := &Service{Store: db}
				if err := db.SaveWork(store.Work{ID: "w", Title: "T", Repo: "r", Objective: "o", Autonomy: 5, PolicyJSON: Resolve(5).Marshal(),
					Phase: st.phase, Paused: st.paused, Closed: st.closed, ManagerSession: "m"}); err != nil {
					t.Fatal(err)
				}
				if _, err := db.SavePlan("w", "plan", "n", "plan_revision", store.PlanCurrent); err != nil {
					t.Fatal(err)
				}
				dead := st.closed || st.phase == PhaseCancelled
				err = a.do(svc, "w")
				switch {
				case dead && endings[a.name]:
					if err != nil {
						t.Fatalf("ending a closed item again is fine: %v", err)
					}
				case dead:
					if !errors.Is(err, ErrClosed) {
						t.Fatalf("a closed item refuses with ErrClosed (409), got %v", err)
					}
				case a.openErr != nil:
					if !errors.Is(err, a.openErr) {
						t.Fatalf("want %v, got %v", a.openErr, err)
					}
				default:
					if err != nil {
						t.Fatalf("allowed: %v", err)
					}
					// Doing it again changes nothing and is not an error.
					before, _ := db.GetWork("w")
					n, _ := db.LastEntries("w", 100)
					if err := a.do(svc, "w"); err != nil && a.name != "message" {
						t.Fatalf("repeating: %v", err)
					}
					after, _ := db.GetWork("w")
					m, _ := db.LastEntries("w", 100)
					if a.name != "message" && (before.Paused != after.Paused || before.Phase != after.Phase || len(n) != len(m)) {
						t.Fatalf("repeating changed something: %+v -> %+v, %d -> %d entries", before, after, len(n), len(m))
					}
				}
			})
		}
	}
}

func TestAnsweringAClosedOrAlreadyAnsweredQuestion(t *testing.T) {
	f := newSvc(t, 5)
	res := f.call(t, "ask_owner", map[string]any{"questions": []any{"Which?"}, "context": "c"}, "")
	q := res["question"].(int64)
	if _, err := f.AnswerQuestion("w1", q, Answer{Text: "this"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AnswerQuestion("w1", q, Answer{Text: "again"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("answered twice: %v", err)
	}
	if _, err := f.Finish("w1", true); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AnswerQuestion("w1", q, Answer{Text: "x"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("%v", err)
	}
}
