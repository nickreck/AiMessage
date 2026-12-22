package daemon

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/sessions"
)

// presenceActiveFor is how long after the owner last typed or sent in an item they count as
// active in it, not only watching.
const presenceActiveFor = time.Minute

// CloudViewItem is a synced item of another machine: a teammate's, or one of the owner's other
// Macs'. Repo is its repo's slug (owner/repo), kind is work or session.
type CloudViewItem struct {
	Repo string `json:"repo"`
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

// checkCloudViewItem checks an item and returns it with its slug lowercased.
func checkCloudViewItem(it CloudViewItem) (CloudViewItem, error) {
	slug, err := wire.ParseSlug(it.Repo)
	if err != nil {
		return it, err
	}
	if it.Kind != wire.KindWork && it.Kind != wire.KindSession {
		return it, fmt.Errorf("a cloud item's kind must be %s or %s, not %q", wire.KindWork, wire.KindSession, it.Kind)
	}
	it.Repo = slug
	return it, wire.CheckID(it.ID)
}

// cloudViews is what this Mac shows of other machines' synced items: the ones a client reported
// on screen (POST /v1/viewing's cloud) and when the owner last sent each a command. Its zero
// value is ready.
type cloudViews struct {
	mu    sync.Mutex
	shown map[CloudViewItem]time.Time
	sent  map[CloudViewItem]time.Time
}

// show replaces the items on screen.
func (v *cloudViews) show(items []CloudViewItem, now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.shown = make(map[CloudViewItem]time.Time, len(items))
	for _, it := range items {
		v.shown[it] = now
	}
}

// noteSent records that the owner sent the item a command, forgetting the sends too old to count.
func (v *cloudViews) noteSent(it CloudViewItem, now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.sent == nil {
		v.sent = map[CloudViewItem]time.Time{}
	}
	maps.DeleteFunc(v.sent, func(_ CloudViewItem, at time.Time) bool { return now.Sub(at) >= presenceActiveFor })
	v.sent[it] = now
}

// onScreen is the items of the repo slug a client reported within sessions.ShownFor, each active
// when the owner sent it a command within presenceActiveFor.
func (v *cloudViews) onScreen(slug string, now time.Time) []wire.PresenceItem {
	v.mu.Lock()
	defer v.mu.Unlock()
	var out []wire.PresenceItem
	for it, at := range v.shown {
		if it.Repo != slug || now.Sub(at) >= sessions.ShownFor {
			continue
		}
		sent, ok := v.sent[it]
		out = append(out, wire.PresenceItem{Kind: it.Kind, ID: it.ID, Active: ok && now.Sub(sent) < presenceActiveFor})
	}
	return out
}

// Presence is what this Mac shows of the repo: its own sessions and commission pages on screen
// that it pushed there and that still sync (so never a private session, a helper or a deleted
// item, even before the deletion reaches the cloud), and other machines' items of the repo on
// screen. A session is active when the owner typed in it within presenceActiveFor, a commission
// when they typed in one of its sessions.
func (l cloudLocal) Presence(r cloudsync.Repo) []wire.PresenceItem {
	sm := l.s.sess
	typed := func(id string) bool { return sm.TypedWithin(id, presenceActiveFor) }
	ids, workIDs := sm.OnScreen()
	var out []wire.PresenceItem
	for _, id := range ids {
		if l.pushed(r, wire.KindSession, id) && l.syncs(r, id) {
			out = append(out, wire.PresenceItem{Kind: wire.KindSession, ID: id, Active: typed(id)})
		}
	}
	for _, id := range workIDs {
		if l.pushed(r, wire.KindWork, id) {
			active := slices.ContainsFunc(l.s.workSessions(id), func(row sessions.Row) bool { return typed(row.ID) })
			out = append(out, wire.PresenceItem{Kind: wire.KindWork, ID: id, Active: active})
		}
	}
	out = append(out, l.s.cloudViews.onScreen(r.Slug, sm.Now())...)
	slices.SortFunc(out, byItem)
	out = slices.CompactFunc(out, func(a, b wire.PresenceItem) bool { return byItem(a, b) == 0 })
	return out[:min(len(out), wire.MaxPresenceItems)]
}

// byItem orders presence items by kind, then id.
func byItem(a, b wire.PresenceItem) int {
	return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID))
}

// syncs reports whether the session is still here and syncs with the repo, so one made private
// is left out before its deletion reaches the cloud.
func (l cloudLocal) syncs(r cloudsync.Repo, id string) bool {
	sess, err := l.s.store.GetSession(id)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			slog.Warn("cloud presence leaves out a session that cannot be read", "repo", r.Slug, "id", id, "err", err)
		}
		return false
	}
	return syncsSession(r, sess)
}

// pushed reports whether this Mac pushed the item to the repo and has not deleted it there.
func (l cloudLocal) pushed(r cloudsync.Repo, kind, id string) bool {
	p, ok, err := l.s.store.GetCloudPushed(r.Slug, kind, id)
	if err != nil {
		slog.Warn("cloud presence leaves out an item whose push cannot be read", "repo", r.Slug, "kind", kind, "id", id, "err", err)
		return false
	}
	return ok && !p.Deleted
}

// CloudPresence is GET /v1/cloud/presence.
type CloudPresence struct {
	Viewers []cloudsync.Viewer `json:"viewers"`
}

func (s *Server) cloudPresence(w http.ResponseWriter, r *http.Request) {
	a, ok := s.cloudAgent(w)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, CloudPresence{Viewers: a.Viewers()})
}
