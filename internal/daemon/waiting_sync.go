package daemon

import (
	"sync"

	"github.com/nickreck/aimessage/internal/events"
	"github.com/nickreck/aimessage/internal/sessions"
	"github.com/nickreck/aimessage/internal/store"
)

// waitingTracker spots the moment a session's status becomes waiting. A
// session event is published for every change to a session (a rename, a git
// update), so the previous status is remembered per session and only the move
// into waiting counts.
type waitingTracker struct {
	mu   sync.Mutex
	last map[string]string
	busy map[string]bool
}

func newWaitingTracker() *waitingTracker {
	return &waitingTracker{last: map[string]string{}, busy: map[string]bool{}}
}

// entered reports whether this event moved an open session into waiting.
func (w *waitingTracker) entered(ev events.Event) (store.Session, bool) {
	row, ok := ev.Data.(sessions.Row)
	if !ok || ev.Type != "session" {
		return store.Session{}, false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	prev := w.last[row.ID]
	w.last[row.ID] = row.Status
	if row.Closed {
		delete(w.last, row.ID)
		return store.Session{}, false
	}
	return row.Session, row.Status == sessions.StatusWaiting && prev != sessions.StatusWaiting
}

// begin marks a sync as running; it is false when one already is for the session.
func (w *waitingTracker) begin(id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.busy[id] {
		return false
	}
	w.busy[id] = true
	return true
}

func (w *waitingTracker) end(id string) {
	w.mu.Lock()
	delete(w.busy, id)
	w.mu.Unlock()
}

// watchWaiting syncs a session with GitHub every time its status moves to
// waiting: that is when the agent has just pushed or opened a PR, and when
// someone looks at the list next. It subscribes before returning, then runs
// until the daemon quits. sync is syncPRs outside tests.
func (s *Server) watchWaiting(sync func(store.Session)) {
	ch, unsub := s.bus.Subscribe()
	tr := newWaitingTracker()
	go func() {
		defer unsub()
		for {
			select {
			case <-s.quit:
				return
			case ev, ok := <-ch:
				if !ok {
					return
				}
				sess, hit := tr.entered(ev)
				if !hit || !tr.begin(sess.ID) {
					continue
				}
				go func() {
					defer tr.end(sess.ID)
					sync(sess)
				}()
			}
		}
	}()
}
