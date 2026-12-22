package cloud

import (
	"cmp"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// PresenceTTL is how long a machine's presence lasts after its last PUT. Machines repeat it
// well inside this, so only a machine that vanished without saying so expires.
const PresenceTTL = 45 * time.Second

// presenceBook is who is looking at what, per repo. It lives in memory only: presence is gone a
// few seconds after its viewer is, so a restart loses nothing a heartbeat does not send again.
type presenceBook struct {
	mu    sync.Mutex
	repos map[string]map[presenceKey]presenceEntry // repo → viewing machine → what it shows
}

// presenceKey is one account's machine.
type presenceKey struct{ login, machineID string }

// presenceEntry is what one machine shows of a repo, and when it last said so.
type presenceEntry struct {
	viewers []wire.Viewer
	seen    time.Time
}

func newPresenceBook() *presenceBook {
	return &presenceBook{repos: map[string]map[presenceKey]presenceEntry{}}
}

// put replaces what the machine shows of the repo, keeping the Since of each item it still
// shows, and reports whether the repo's snapshot changed, expiries included. Expired entries
// of every repo go.
func (b *presenceBook) put(repo string, k presenceKey, items []wire.PresenceItem, now time.Time) (wire.Presence, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	before := b.snapshot(repo)
	for slug := range b.repos {
		b.prune(slug, now)
	}
	if len(items) == 0 {
		b.remove(repo, k)
	} else {
		b.set(repo, k, items, now)
	}
	after := b.snapshot(repo)
	return after, !samePresence(before, after)
}

// set stores the machine's items, keeping the Since of the ones it showed before.
func (b *presenceBook) set(repo string, k presenceKey, items []wire.PresenceItem, now time.Time) {
	since := map[wire.PresenceItem]time.Time{}
	for _, v := range b.repos[repo][k].viewers {
		since[wire.PresenceItem{Kind: v.Kind, ID: v.ID}] = v.Since
	}
	viewers := make([]wire.Viewer, len(items))
	for i, it := range items {
		at, ok := since[wire.PresenceItem{Kind: it.Kind, ID: it.ID}]
		if !ok {
			at = now
		}
		viewers[i] = wire.Viewer{Login: k.login, MachineID: k.machineID, Kind: it.Kind, ID: it.ID, Active: it.Active, Since: at}
	}
	if b.repos[repo] == nil {
		b.repos[repo] = map[presenceKey]presenceEntry{}
	}
	b.repos[repo][k] = presenceEntry{viewers: viewers, seen: now}
}

// remove drops the machine from the repo, and the repo when nobody is left in it.
func (b *presenceBook) remove(repo string, k presenceKey) {
	delete(b.repos[repo], k)
	if len(b.repos[repo]) == 0 {
		delete(b.repos, repo)
	}
}

// prune drops the repo's entries that expired by now.
func (b *presenceBook) prune(repo string, now time.Time) {
	for k, e := range b.repos[repo] {
		if !now.Before(e.seen.Add(PresenceTTL)) {
			b.remove(repo, k)
		}
	}
}

// current is the repo's snapshot as of now.
func (b *presenceBook) current(repo string, now time.Time) wire.Presence {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.prune(repo, now)
	return b.snapshot(repo)
}

// snapshot is every viewer of the repo in the Presence order. The caller holds mu.
func (b *presenceBook) snapshot(repo string) wire.Presence {
	viewers := []wire.Viewer{}
	for _, e := range b.repos[repo] {
		viewers = append(viewers, e.viewers...)
	}
	slices.SortFunc(viewers, func(a, b wire.Viewer) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID),
			cmp.Compare(a.Login, b.Login), cmp.Compare(a.MachineID, b.MachineID))
	})
	return wire.Presence{Viewers: viewers}
}

func samePresence(a, b wire.Presence) bool {
	return slices.EqualFunc(a.Viewers, b.Viewers, func(x, y wire.Viewer) bool {
		return x.Login == y.Login && x.MachineID == y.MachineID && x.Kind == y.Kind && x.ID == y.ID &&
			x.Active == y.Active && x.Since.Equal(y.Since)
	})
}

// putPresence replaces what the caller's machine shows of the repo and answers the repo's
// presence. Read access is enough: presence only says something about the caller.
func (s *Server) putPresence(w http.ResponseWriter, r *http.Request) error {
	c, slug := callerOf(r), repoOf(r)
	var in wire.PresencePut
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := wire.CheckPresence(in); err != nil {
		return badRequest(err)
	}
	if _, err := s.ownMachine(r.Context(), c, in.MachineID); err != nil {
		return err
	}
	p, changed := s.presence.put(slug, presenceKey{c.Login, in.MachineID}, in.Items, stamp(s.now()))
	if changed {
		s.hub.notify(slug)
	}
	writeJSON(w, http.StatusOK, p)
	return nil
}
