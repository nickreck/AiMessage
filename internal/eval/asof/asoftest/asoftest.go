// Package asoftest scripts requests through real store calls with explicit times, for the tests
// of forecast evaluation. An Env made with Until writes only the rows dated at or before its
// cutoff, so a script run twice gives the full history and the history as it stood at the cutoff.
package asoftest

import (
	"fmt"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// Env is a store in a temporary directory and the script's position in it.
type Env struct {
	t testing.TB
	// Store is the store the script writes to.
	Store *store.Store
	// cutoff is the latest time a row may be dated; zero for no limit.
	cutoff time.Time
	usage  int
}

// New opens an empty store that keeps everything the script writes. It is closed at cleanup.
func New(t testing.TB) *Env { return Until(t, time.Time{}) }

// Until opens an empty store that keeps only the rows dated at or before cutoff.
func Until(t testing.TB, cutoff time.Time) *Env {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "guild.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return &Env{t: t, Store: st, cutoff: cutoff}
}

// T is a time on a day of 2026 in UTC: month, day, hour and minute.
func T(month time.Month, day, hour, minute int) time.Time {
	return time.Date(2026, month, day, hour, minute, 0, 0, time.UTC)
}

func (e *Env) keep(at time.Time) bool { return e.cutoff.IsZero() || !at.After(e.cutoff) }

func (e *Env) must(err error) {
	e.t.Helper()
	if err != nil {
		e.t.Fatal(err)
	}
}

// ManagerSession is the planner session Work gives a request.
func ManagerSession(workID string) string { return "m-" + workID }

// Work creates a request in planning at created, with its planner session.
func (e *Env) Work(id string, created time.Time) {
	e.t.Helper()
	if !e.keep(created) {
		return
	}
	e.must(e.Store.SaveWork(store.Work{ID: id, Title: "Request " + id, Repo: "api", Shape: "commission", Autonomy: 3, Phase: "planning",
		CreatedAt: created, UpdatedAt: created, ManagerSession: ManagerSession(id)}))
	e.Session(ManagerSession(id), id, "manager", created)
}

// Session saves a session of a request.
func (e *Env) Session(id, workID, role string, started time.Time) {
	e.t.Helper()
	if !e.keep(started) {
		return
	}
	e.must(e.Store.SaveSession(store.Session{ID: id, Name: id, Repo: "api", Tool: "claude", Status: "finished", Role: role, WorkID: workID,
		StartedAt: started, StateAt: started}))
}

// Entry appends a ledger entry. It returns the entry (zero when the cutoff left it out).
func (e *Env) Entry(workID, kind string, at time.Time, data map[string]any) store.WorkEntry {
	return e.entry(store.WorkEntry{WorkID: workID, Kind: kind, At: at, Data: data})
}

func (e *Env) entry(w store.WorkEntry) store.WorkEntry {
	e.t.Helper()
	if !e.keep(w.At) {
		return store.WorkEntry{}
	}
	out, _, err := e.Store.AppendEntry(w)
	e.must(err)
	return out
}

// setPhase moves the request's mutable phase, as the work package does, and logs it.
func (e *Env) setPhase(workID, to string, at time.Time) {
	e.t.Helper()
	if !e.keep(at) {
		return
	}
	_, err := e.Store.UpdateWork(workID, func(w *store.Work) error {
		w.Phase, w.UpdatedAt, w.Closed = to, at, to == "done" || to == "cancelled"
		return nil
	})
	e.must(err)
	e.Entry(workID, "phase", at, map[string]any{"from": "", "to": to})
}

// Phase moves the request to a phase.
func (e *Env) Phase(workID, to string, at time.Time) { e.setPhase(workID, to, at) }

// Piece is one piece of a plan with its routing.
type Piece struct {
	ID, Kind      string
	Grade         int
	Model, Effort string
	// Low, High and Base are the estimate in micro-dollars; a zero Base is left out of the ledger,
	// as on entries written before it was recorded.
	Low, High, Base int64
	Blocked         bool
}

// Plan stores a graded plan version: its graph and piece rows, a routing entry per piece and the
// plan_graded entry, as submit_plan_graph does.
func (e *Env) Plan(workID string, at time.Time, version, grade int, pieces ...Piece) {
	e.t.Helper()
	if !e.keep(at) {
		return
	}
	rows := make([]store.WorkPiece, 0, len(pieces))
	var low, high, base int64
	for _, p := range pieces {
		status := "planned"
		if p.Blocked {
			status = "blocked"
		}
		rows = append(rows, store.WorkPiece{WorkID: workID, ID: p.ID, Version: version, Kind: p.Kind, Grade: p.Grade, Model: p.Model, Effort: p.Effort,
			EstLowMicros: p.Low, EstHighMicros: p.High, Status: status})
		low, high, base = low+p.Low, high+p.High, base+p.Base
	}
	e.must(e.Store.SaveGraph(store.WorkGraph{WorkID: workID, Version: version, GraphJSON: "{}", PlanGrade: grade, CreatedAt: at}, rows))
	for _, p := range pieces {
		a := factory.Assignment{Status: "routed", Model: p.Model, Effort: p.Effort, Request: factory.Request{Kind: factory.Kind(p.Kind), Grade: p.Grade,
			Context: "medium"}, EstLowMicros: p.Low, EstHighMicros: p.High, EstBaseMicros: p.Base}
		if p.Blocked {
			a = factory.Assignment{Status: "blocked", Request: a.Request}
		}
		data := map[string]any{"piece": p.ID, "version": version, "kind": p.Kind, "grade": p.Grade, "status": a.Status, "model": a.Model,
			"effort": a.Effort, "est_low_micros": a.EstLowMicros, "est_high_micros": a.EstHighMicros, "assignment": a}
		if a.EstBaseMicros > 0 {
			data["est_base_micros"] = a.EstBaseMicros
		}
		e.Entry(workID, "routing", at, data)
	}
	data := map[string]any{"version": version, "plan_grade": grade, "pieces": len(pieces), "estimate_low_micros": low, "estimate_high_micros": high}
	if base > 0 {
		data["estimate_base_micros"] = base
	}
	e.Entry(workID, "plan_graded", at, data)
}

// AskApproval puts a plan version to the owner (a handoff approval request) and moves the request
// to awaiting approval. The estimate merged into the request later is merged at once here.
func (e *Env) AskApproval(workID string, at time.Time, version int) store.WorkEntry {
	e.t.Helper()
	e.setPhase(workID, "awaiting_approval", at)
	req := e.Entry(workID, "approval_request", at, map[string]any{"kind": "handoff", "version": version})
	if req.ID != 0 {
		e.must(e.Store.MergeEntryData(req.ID, map[string]any{"estimate_low_micros": 1, "estimate_high_micros": 2, "plan_grade": 5}))
	}
	return req
}

// Approve approves an approval request and moves the request to implementing.
func (e *Env) Approve(workID string, at time.Time, req store.WorkEntry) {
	e.t.Helper()
	e.entry(store.WorkEntry{WorkID: workID, Kind: "approval", At: at, ReplyTo: req.ID, Data: map[string]any{"approved": true, "kind": "handoff"}})
	if req.ID != 0 && e.keep(at) {
		_, err := e.Store.ResolveEntry(req.ID, at)
		e.must(err)
	}
	e.setPhase(workID, "implementing", at)
}

// StartPiece starts a builder session on a piece, with the estimate the ledger records.
func (e *Env) StartPiece(workID, piece, session string, at time.Time, low, high, base int64) store.WorkEntry {
	e.t.Helper()
	e.Session(session, workID, "worker", at)
	data := map[string]any{"piece": piece, "session": session, "est_low_micros": low, "est_high_micros": high}
	if base > 0 {
		data["est_base_micros"] = base
	}
	return e.Entry(workID, "piece_started", at, data)
}

// MergePiece records a piece merged.
func (e *Env) MergePiece(workID, piece string, at time.Time) store.WorkEntry {
	return e.Entry(workID, "piece_merged", at, map[string]any{"piece": piece})
}

// StartReview starts a reviewer session on a piece ("" for the whole change).
func (e *Env) StartReview(workID, piece, session string, at time.Time) {
	e.t.Helper()
	e.Session(session, workID, "reviewer", at)
	e.Entry(workID, "review_started", at, map[string]any{"piece": piece, "session": session})
}

// Review records a review verdict on a piece: "approved" or "changes_requested".
func (e *Env) Review(workID, piece, verdict string, at time.Time) store.WorkEntry {
	return e.Entry(workID, "review", at, map[string]any{"piece": piece, "verdict": verdict})
}

// Question asks the owner a question, answered at answered (zero: never).
func (e *Env) Question(workID string, at, answered time.Time) store.WorkEntry {
	e.t.Helper()
	q := e.Entry(workID, "owner_question", at, map[string]any{"kind": "decision"})
	if q.ID != 0 && !answered.IsZero() && e.keep(answered) {
		_, err := e.Store.ResolveEntry(q.ID, answered)
		e.must(err)
		e.entry(store.WorkEntry{WorkID: workID, Kind: "owner_answer", At: answered, ReplyTo: q.ID})
	}
	return q
}

// Deliver records the pull request and the done phase, and tags the request's type, as
// complete_work does.
func (e *Env) Deliver(workID string, at time.Time, typ string) {
	e.t.Helper()
	e.Entry(workID, "deliverable", at, map[string]any{"kind": "pr", "url": "https://example.invalid/pr/" + workID, "state": "OPEN"})
	e.setPhase(workID, "done", at)
	if e.keep(at) && typ != "" {
		_, err := e.Store.UpdateWork(workID, func(w *store.Work) error { w.Type, w.TypeSource = typ, "planner"; return nil })
		e.must(err)
	}
}

// Cancel cancels the request.
func (e *Env) Cancel(workID string, at time.Time) { e.setPhase(workID, "cancelled", at) }

// Spend records a priced usage row of a session.
func (e *Env) Spend(session string, at time.Time, usd float64) {
	micros := int64(math.Round(usd * 1e6))
	e.addUsage(session, at, &micros)
}

// Unpriced records a usage row with tokens and no price.
func (e *Env) Unpriced(session string, at time.Time) { e.addUsage(session, at, nil) }

func (e *Env) addUsage(session string, at time.Time, micros *int64) {
	e.t.Helper()
	if !e.keep(at) {
		return
	}
	e.usage++
	in := int64(1000)
	e.must(e.Store.AddUsage(store.Usage{SessionID: session, Tool: "claude", Model: "sonnet", InputTokens: &in, CostMicros: micros, At: at,
		DedupeKey: fmt.Sprintf("%s-%d", session, e.usage), Source: "test"}))
}
