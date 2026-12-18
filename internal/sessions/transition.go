package sessions

import (
	"fmt"
	"time"

	"github.com/nickreck/aimessage/internal/status"
	"github.com/nickreck/aimessage/internal/store"
)

// This file is the only place a session's status fields are written. Every
// platform signal arrives as a status.Event; the machine in internal/status
// decides, and writeRecord copies the result onto the stored row.

// writeRecord copies the machine's state onto a stored row.
func writeRecord(rec *store.Session, s status.Session) {
	rec.Status = s.State.Public()
	rec.HookState = string(s.Report)
	rec.StatusSource = s.Source
	rec.StateAt = s.Since
	rec.ExitCode = s.ExitCode
}

// writePRState stores the pull request state the PR machine decided.
func writePRState(rec *store.Session, state status.PRState) { rec.PRState = string(state) }

// applyLocked feeds events to a live session's machine and writes the result to
// its record. It returns one transition spanning all of them. Callers hold m.mu.
func (m *Manager) applyLocked(lv *live, now time.Time, evs ...status.Event) status.Transition {
	var tr status.Transition
	for i, ev := range evs {
		if lv.chat != nil && ignoredForChat(ev) {
			continue
		}
		t := lv.sm.Apply(ev, now)
		if t.Rejected {
			slogRejected(lv.rec.ID, ev, t)
		}
		if i == 0 || tr.From == "" {
			tr = t
		} else {
			tr = status.Combine(tr, t)
		}
	}
	if tr.From == "" {
		tr = status.Transition{From: lv.sm.State, To: lv.sm.State}
	}
	writeRecord(&lv.rec, lv.sm)
	return tr
}

// settleLocked lets a settling session become waiting once it has been quiet long enough.
func (m *Manager) settleLocked(lv *live, now time.Time) status.Transition {
	tr := lv.sm.Tick(now)
	writeRecord(&lv.rec, lv.sm)
	return tr
}

// ignoredForChat reports whether a conversation drops an event. A chat reads
// what it is doing from its own stream, which is the only feed for it, so
// whatever an agent's hooks report is ignored (keyed on having a stream, not on
// which agent runs it).
func ignoredForChat(ev status.Event) bool { return ev.Source == hookSource }

// commit records and announces what a transition did. It does nothing unless the
// public status changed.
func (m *Manager) commit(rec store.Session, tr status.Transition, viewed bool) {
	if !tr.Changed {
		return
	}
	if rec.StatusSource == "exit" && rec.ExitCode != nil && tr.To.Public() != string(status.Working) {
		m.event(rec.ID, "exit", "", rec.Status, fmt.Sprintf("code %d", *rec.ExitCode))
	} else {
		m.event(rec.ID, "status", tr.From.Public(), tr.To.Public(), rec.StatusSource)
	}
	_ = m.store.SaveSession(rec)
	m.publish(rec, tr.Notify && !viewed)
}

// Report feeds events to a session's status machine. A session this daemon is
// running changes at once; a stored one (not running) is updated in the store.
func (m *Manager) Report(id string, evs ...status.Event) error {
	m.mu.Lock()
	lv := m.live[id]
	if lv == nil {
		m.mu.Unlock()
		return m.reportStored(id, evs)
	}
	now := m.now()
	tr := m.applyLocked(lv, now, evs...)
	rec := lv.rec
	viewed := m.isViewed(id, now)
	m.mu.Unlock()
	m.commit(rec, tr, viewed)
	return nil
}

// reportStored applies events to a session that is not running. A settling
// session settles at once: there is no tick to wait for.
func (m *Manager) reportStored(id string, evs []status.Event) error {
	rec, err := m.store.GetSession(id)
	if err != nil {
		return err
	}
	rec, tr := applyStored(rec, m.timeNow(), evs...)
	if err := m.store.SaveSession(rec); err != nil {
		return err
	}
	if tr.Changed {
		m.event(id, "status", tr.From.Public(), tr.To.Public(), rec.StatusSource)
		m.publish(rec, false)
	}
	return nil
}

// applyStored rebuilds a machine from a stored row, applies events and settles it.
func applyStored(rec store.Session, now time.Time, evs ...status.Event) (store.Session, status.Transition) {
	sm := status.FromRecord(rec.Status, rec.HookState, rec.StatusSource, rec.StateAt, rec.ExitCode)
	tr := status.Transition{From: sm.State, To: sm.State}
	for i, ev := range evs {
		t := sm.Apply(ev, now)
		if i == 0 {
			tr = t
		} else {
			tr = status.Combine(tr, t)
		}
	}
	tr = status.Combine(tr, sm.SettleNow(now))
	writeRecord(&rec, sm)
	return rec, tr
}

// timeNow reads the manager's clock; the clock is guarded by mu.
func (m *Manager) timeNow() time.Time {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.now()
}
