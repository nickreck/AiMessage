package work

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/store"
)

// The loop guard. A manager and a worker can keep each other busy without the worker's branch ever
// changing: the worker consults, the manager answers, the worker stops, the manager instructs it,
// and so on. A round is one of those exchanges ending: a consult answered, or the worker stopping
// (idle or reporting done) after instructions. The guard counts consecutive rounds after which the
// worker's branch (tip, tracked diff and untracked files) is exactly as it was after the round
// before, and after work_loop_rounds of them pauses the work and asks the owner.
//
// The counter lives in the work row (store.Work.LoopState), not in memory, and every round is
// identified by its ledger entry id, so a restart neither loses nor double counts a round.

// loopKeep is how many recent rounds are kept in the state and shown to the owner.
const loopKeep = 8

// LoopRound is one counted round, for the owner's notice.
type LoopRound struct {
	Entry   int64     `json:"entry"`
	Kind    string    `json:"kind"` // consult_answer, worker_idle or worker_done
	At      time.Time `json:"at"`
	Summary string    `json:"summary,omitempty"`
}

// LoopState is the loop guard's persisted counter.
type LoopState struct {
	// After is the newest ledger entry already looked at; rounds are entries after it.
	After int64 `json:"after"`
	// Print is the fingerprint of the worker's branch at the last round that was looked at.
	Print string `json:"print,omitempty"`
	// Rounds is how many rounds in a row left the fingerprint unchanged.
	Rounds int `json:"rounds"`
	// Last are the most recent counted rounds, oldest first.
	Last []LoopRound `json:"last,omitempty"`
	// Tripped is set once the guard paused the work; resuming or answering clears it.
	Tripped bool `json:"tripped,omitempty"`
}

// ParseLoopState reads the persisted state; an empty or bad value is a fresh state.
func ParseLoopState(raw string) LoopState {
	var st LoopState
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &st)
	}
	return st
}

func (st LoopState) marshal() string {
	raw, _ := json.Marshal(st)
	return string(raw)
}

// Fingerprint reduces the state of a worker's branch to one comparable value: the commit HEAD
// points at, the status (which includes untracked files) and the full diff of tracked files against
// HEAD. Any real change to the branch changes it; reading and running tests does not.
func Fingerprint(head, status, diff string) string {
	h := sha256.New()
	for _, part := range []string{strings.TrimSpace(head), status, diff} {
		h.Write([]byte(part))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:24]
}

// RoundKind says whether a ledger entry ends a manager and worker round, and which kind.
func RoundKind(e store.WorkEntry) string {
	switch e.Kind {
	case KindConsultAnswer:
		return "consult_answer"
	case KindWorkerIdle:
		return "worker_idle"
	case KindPieceDone:
		return "worker_done"
	case KindReview:
		return "review"
	case KindProgress:
		if done, _ := e.Data["done"].(bool); done {
			return "worker_done"
		}
	}
	return ""
}

// observe folds the rounds found after st.After into the state. fp is called lazily, only when
// there is a round to judge or no baseline yet. It reports whether the state changed.
func (st *LoopState) observe(entries []store.WorkEntry, fp func() string) bool {
	var rounds []store.WorkEntry
	var last int64
	for _, e := range entries {
		if e.ID > last {
			last = e.ID
		}
		if RoundKind(e) != "" {
			rounds = append(rounds, e)
		}
	}
	if len(rounds) == 0 && st.Print != "" {
		return false
	}
	now := fp()
	if now == "" {
		return false // the branch cannot be read: judge nothing
	}
	changed := false
	if last > st.After {
		st.After = last
		changed = true
	}
	switch {
	case st.Print == "":
		// The first look is the baseline: nothing to compare with, so the rounds so far count for nothing.
		st.Print, changed = now, true
	case now != st.Print:
		st.Print, st.Rounds, st.Last, changed = now, 0, nil, true // the worker's branch moved: real progress
	default:
		for _, e := range rounds {
			st.Rounds++
			st.Last = append(st.Last, LoopRound{Entry: e.ID, Kind: RoundKind(e), At: e.At, Summary: store.Excerpt(firstNonEmpty(e.Title, e.Body), 160)})
		}
		if n := len(st.Last); n > loopKeep {
			st.Last = append([]LoopRound(nil), st.Last[n-loopKeep:]...)
		}
		changed = changed || len(rounds) > 0
	}
	return changed
}

// LoopBaseline records the fingerprint of the worker's branch when the worker starts, so the first
// round is already compared with something. It does nothing once there is a baseline.
func (s *Service) LoopBaseline(workID, print string) {
	if print == "" {
		return
	}
	defer s.lock(workID)()
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return
	}
	st := ParseLoopState(w.LoopState)
	if st.Print != "" {
		return
	}
	st.Print = print
	_, _ = s.Store.UpdateWork(workID, func(x *store.Work) error { x.LoopState = st.marshal(); return nil })
}

// LoopObserve counts the rounds since it last looked and, when limit consecutive rounds changed
// nothing, pauses the work: a stalled entry (cause "loop", the last rounds in its data), a
// notification, and an open owner question with the options Continue, Redirect and Cancel the work.
// fp returns the worker's branch fingerprint; it is only called when needed. limit 0 does nothing.
// tripped is true only on the call that paused the work.
func (s *Service) LoopObserve(workID string, limit int, fp func() string) (st LoopState, tripped bool, err error) {
	defer s.lock(workID)()
	w, err := s.open(workID)
	if err != nil {
		return st, false, err
	}
	st = ParseLoopState(w.LoopState)
	if limit <= 0 || w.Paused || (w.WorkerSession == "" && w.IntegrationBranch == "") || st.Tripped {
		return st, false, nil
	}
	entries, err := s.Store.ListEntries(workID, st.After, 0)
	if err != nil {
		return st, false, err
	}
	changed := st.observe(entries, fp)
	if st.Rounds >= limit {
		st.Tripped = true
		tripped, changed = true, true
	}
	if !changed {
		return st, false, nil
	}
	if w, err = s.Store.UpdateWork(workID, func(x *store.Work) error { x.LoopState = st.marshal(); x.Paused = x.Paused || tripped; return nil }); err != nil {
		return st, false, err
	}
	if tripped {
		s.recordLoop(w, st)
	}
	s.changed(workID)
	return st, tripped, nil
}

func (s *Service) recordLoop(w store.Work, st LoopState) {
	rounds := make([]any, len(st.Last))
	var lines []string
	for i, r := range st.Last {
		rounds[i] = map[string]any{"entry": r.Entry, "kind": r.Kind, "at": r.At, "summary": r.Summary}
		lines = append(lines, fmt.Sprintf("- #%d %s: %s", r.Entry, strings.ReplaceAll(r.Kind, "_", " "), r.Summary))
	}
	s.note(w, store.WorkEntry{Kind: KindPhase, FromRole: RoleSystem, Title: "Paused", Body: "The loop guard paused the work.", Data: map[string]any{"paused": true, "cause": "loop"}})
	stalled, _, _ := s.appendEntry(w, store.WorkEntry{Kind: KindStalled, FromRole: RoleSystem, ToRole: RoleOwner,
		Title: "The manager and the worker are going back and forth",
		Body: fmt.Sprintf("%d rounds in a row between the manager and the worker left the worker's branch exactly as it was (same commit, same changes). The work is paused.\n\nThe last rounds:\n%s",
			st.Rounds, strings.Join(lines, "\n")),
		Data:    map[string]any{"cause": "loop", "rounds": st.Rounds, "last": rounds, "fingerprint": st.Print},
		IdemKey: fmt.Sprintf("stalled:loop:%s:%d", w.ID, st.After)})
	q := "The manager and the worker are not getting anywhere. Continue, redirect, or cancel the work?"
	_, _, _ = s.Store.AppendEntry(store.WorkEntry{WorkID: w.ID, At: s.now(), Kind: KindOwnerQuestion, FromRole: RoleSystem, ToRole: RoleOwner, Title: q,
		Body: fmt.Sprintf("%d rounds without a change in the worker's branch.", st.Rounds), ReplyTo: stalled.ID,
		Data: map[string]any{"kind": "loop_guard", "rounds": st.Rounds, "stalled": stalled.ID, "context": fmt.Sprintf("%d rounds without a change in the worker's branch.", st.Rounds),
			"questions": []any{map[string]any{"question": q, "header": "Stalled", "options": []any{
				map[string]any{"label": "Continue", "description": "Resume the work and count rounds again from zero."},
				map[string]any{"label": "Redirect", "description": "Write what should change; the manager receives it as the owner's directive."},
				map[string]any{"label": "Cancel the work", "description": "End the work item; branches and pull requests stay."},
			}}}},
		IdemKey: fmt.Sprintf("loopq:%s:%d", w.ID, st.After)})
}

// resetLoopLocked clears the counter and withdraws the loop guard's open question. Callers hold the
// work item's lock.
func (s *Service) resetLoopLocked(w store.Work) store.Work {
	st := ParseLoopState(w.LoopState)
	// Rounds that piled up while the work was paused belong to the loop the owner just dealt with.
	var newest int64
	if last, _ := s.Store.LastEntries(w.ID, 1); len(last) == 1 {
		newest = last[0].ID
	}
	if st.Rounds != 0 || st.Tripped || len(st.Last) > 0 || newest > st.After {
		st.Rounds, st.Tripped, st.Last = 0, false, nil
		if newest > st.After {
			st.After = newest
		}
		if nw, err := s.Store.UpdateWork(w.ID, func(x *store.Work) error { x.LoopState = st.marshal(); return nil }); err == nil {
			w = nw
		}
	}
	items, _ := s.Store.OwnerItems(w.ID)
	for _, it := range items {
		if it.Data["kind"] == "loop_guard" {
			_, _ = s.Store.ResolveEntry(it.ID, s.now())
		}
	}
	return w
}

// LoopContinue answers the loop guard's question with Continue: the counter restarts from zero and
// the work resumes. Calling it when nothing was tripped just resumes (idempotent).
func (s *Service) LoopContinue(workID string) (store.Work, error) {
	return s.SetPaused(workID, false) // resuming resets the loop guard (setPausedLocked)
}

// LoopRedirect answers the loop guard's question with the owner's new direction: the counter
// restarts, the work resumes and the manager is told, as the owner's directive.
func (s *Service) LoopRedirect(workID, text string) (store.Work, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return store.Work{}, fmt.Errorf("%w: say what should change", ErrBadRequest)
	}
	if _, err := s.SendMessage(workID, "The manager and the worker were going back and forth without changing anything, so the work was paused. The owner redirects:\n"+text); err != nil {
		return store.Work{}, err
	}
	return s.SetPaused(workID, false)
}

// Health is what the orchestrator knows of how a work item is going, for debugging.
type Health struct {
	// Rounds is the loop guard's current count of rounds without a change in the worker's branch.
	Rounds int `json:"rounds"`
	// Restarts counts the sessions relaunched since the daemon started.
	Restarts int `json:"restarts"`
	// SendFailures counts messages that could not be sent since the daemon started.
	SendFailures int `json:"send_failures"`
	// Panics counts reconciles that panicked since the daemon started.
	Panics int `json:"panics"`
	// Anomalies counts inconsistencies the invariant check found since the daemon started (a review
	// that was not recorded, a merged piece missing from the integration branch).
	Anomalies int `json:"anomalies"`
	// LastReconcileAt is when the work item was last reconciled (absent before the first time).
	LastReconcileAt *time.Time `json:"last_reconcile_at,omitempty"`
}
