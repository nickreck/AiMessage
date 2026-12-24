package daemon

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/readonly"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// tripwireEvery is the least time between two checks of one session's tree while it waits. A check
// is a few git commands; the settle transition triggers one at once, this only covers what
// finishes later (a background subagent that outlives the parent's result).
const tripwireEvery = 3 * time.Second

// tripwire watches the trees of every open read-only session: its primary folder and the folder
// of each of its other projects. Once a session has settled (its status is waiting, the same
// signal watchWaiting uses, never raw chat idle) it compares the tracked files and HEAD of each
// tree with the baseline recorded at launch. A scratch worktree that differs is reset; any
// violation is written to the session's events and announced with a notify event. The bus can
// drop events, so the periodic sweep is the correctness path and the transition only makes it
// prompt.
type tripwire struct {
	// list returns the open sessions.
	list func() ([]store.Session, error)
	// baseline, violation and reset are the readonly package's, replaceable in tests. baseline
	// takes a readonly.TreeKey.
	baseline  func(key string) (readonly.Baseline, bool)
	violation func(dir string, b readonly.Baseline) (string, error)
	reset     func(dir string, b readonly.Baseline) error
	// record writes a session event; announce tells the owner.
	record   func(id, kind, detail string)
	announce func(sess store.Session, detail string)
	now      func() time.Time

	mu       sync.Mutex
	lastRun  map[string]time.Time
	lastSeen map[string]string // last violation reported per tree (by readonly.TreeKey), so a tree we cannot reset is not announced every pass
	running  map[string]bool
	trees    map[string]*sync.Mutex // per session: held while its tree is being checked or refreshed
}

func newTripwire() *tripwire {
	return &tripwire{
		baseline:  readonly.LoadBaseline,
		violation: readonly.Violation,
		reset:     readonly.Reset,
		now:       time.Now,
		lastRun:   map[string]time.Time{},
		lastSeen:  map[string]string{},
		running:   map[string]bool{},
		trees:     map[string]*sync.Mutex{},
	}
}

// lockTree serializes a check of a session's tree with anything that moves HEAD on purpose (a
// workspace refresh), and returns the unlock function.
func (t *tripwire) lockTree(id string) func() {
	t.mu.Lock()
	m := t.trees[id]
	if m == nil {
		m = &sync.Mutex{}
		t.trees[id] = m
	}
	t.mu.Unlock()
	m.Lock()
	return m.Unlock
}

// sweep checks every open read-only session that has settled and was not checked a moment ago.
func (t *tripwire) sweep() {
	rows, err := t.list()
	if err != nil {
		return
	}
	for _, sess := range rows {
		t.maybeCheck(sess, false)
	}
}

// maybeCheck checks one session if it is read-only, open and settled. force skips the rate limit
// (the transition into waiting).
func (t *tripwire) maybeCheck(sess store.Session, force bool) {
	if sess.Policy != sessions.PolicyReadOnly || sess.Closed || sess.Status != sessions.StatusWaiting {
		return
	}
	dir := sessions.Workdir(sess)
	if dir == "" || sess.RepoPath == "" {
		return // no repository, nothing to compare
	}
	t.mu.Lock()
	if t.running[sess.ID] || (!force && t.now().Sub(t.lastRun[sess.ID]) < tripwireEvery) {
		t.mu.Unlock()
		return
	}
	t.running[sess.ID] = true
	t.lastRun[sess.ID] = t.now()
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.running, sess.ID)
		t.mu.Unlock()
	}()
	t.check(sess, dir)
}

// check compares every tree of a session with its baseline: dir, its working folder, and the
// folder of each of its other projects.
func (t *tripwire) check(sess store.Session, dir string) {
	defer t.lockTree(sess.ID)()
	for i, tree := range sessions.Trees(sess) {
		folder, label := tree.Worktree, "in "+tree.Repo+": "
		if i == 0 {
			folder, label = dir, ""
		}
		t.checkTree(sess, tree, readonly.TreeKey(sess.ID, i), folder, label)
	}
}

// checkTree compares one tree with the baseline saved under key, resets a scratch tree that
// differs, and reports the violation once, with label in front of it.
func (t *tripwire) checkTree(sess store.Session, tree store.SessionWorktree, key, dir, label string) {
	base, ok := t.baseline(key)
	if !ok {
		return // launched before baselines existed, or not a git tree: nothing to compare
	}
	what, err := t.violation(dir, base)
	if err != nil {
		slog.Debug("tripwire could not read the tree", "session", sess.ID, "folder", dir, "err", err)
		return
	}
	if what == "" {
		t.mu.Lock()
		delete(t.lastSeen, key)
		t.mu.Unlock()
		return
	}
	detail := label + what
	if sessions.ScratchTree(sess, tree) {
		if err := t.reset(dir, base); err != nil {
			slog.Warn("tripwire could not reset the scratch tree", "session", sess.ID, "err", err)
			detail += " (reset failed: " + err.Error() + ")"
		} else {
			detail += " (scratch tree reset)"
		}
	} else {
		detail += " (this session works in a checkout of its own branch, which is not reset)"
	}
	t.mu.Lock()
	same := t.lastSeen[key] == what
	t.lastSeen[key] = what
	t.mu.Unlock()
	if same {
		return
	}
	slog.Warn("read-only session changed its tree", "session", sess.ID, "detail", detail)
	t.record(sess.ID, "violation", detail)
	t.announce(sess, detail)
}

// forget drops what the tripwire remembers about a session that is gone, for every tree of it.
func (t *tripwire) forget(id string) {
	t.mu.Lock()
	delete(t.lastRun, id)
	for key := range t.lastSeen {
		if key == id || strings.HasPrefix(key, id+".") {
			delete(t.lastSeen, key)
		}
	}
	t.mu.Unlock()
}

// watchTripwire starts the tripwire: a check at once when a read-only session settles, and a
// sweep on every daemon tick. It subscribes before returning and runs until the daemon quits.
func (s *Server) watchTripwire() {
	s.tw = newTripwire()
	s.tw.list = func() ([]store.Session, error) {
		rows, err := s.sess.List()
		out := make([]store.Session, 0, len(rows))
		for _, r := range rows {
			out = append(out, r.Session)
		}
		return out, err
	}
	s.tw.record = func(id, kind, detail string) {
		_ = s.store.AddSessionEvent(store.SessionEvent{SessionID: id, Kind: kind, Detail: detail})
	}
	s.tw.announce = func(sess store.Session, detail string) {
		if sess.Role == sessions.RoleManager && sess.WorkID != "" {
			// The work item owns what its manager does: the owner sees it in the ledger.
			_, _, _ = s.workSvc().Record(sess.WorkID, store.WorkEntry{Kind: work.KindViolation, FromRole: work.RoleSystem, ToRole: work.RoleOwner,
				Title: "The read-only manager changed its files", Body: detail + ". The scratch tree was reset."})
		}
		if sess.Role == sessions.RoleReviewer && sess.WorkID != "" {
			_, _, _ = s.workSvc().Record(sess.WorkID, store.WorkEntry{Kind: work.KindViolation, FromRole: work.RoleSystem, ToRole: work.RoleOwner,
				Title: "The read-only reviewer changed its files", Body: detail + ". The scratch tree was reset."})
		}
		msg := fmt.Sprintf("Read-only session %q changed its files: %s", sess.Name, detail)
		s.bus.Publish(events.Event{Type: "notify", Data: map[string]string{
			"id": sess.ID, "name": sess.Name, "status": sessions.StatusWaiting, "kind": "violation", "detail": detail,
		}})
		s.bus.Publish(events.Event{Type: "toast", Data: map[string]string{"message": msg}})
	}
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
				if sess, hit := tr.entered(ev); hit && sess.Policy == sessions.PolicyReadOnly && tr.begin(sess.ID) {
					go func() {
						defer tr.end(sess.ID)
						s.tw.maybeCheck(sess, true)
					}()
				}
			}
		}
	}()
}
