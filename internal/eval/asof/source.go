// Package asof gives predictors a view of Guild's history as it stood at a moment, so that a
// forecast for time T can only use what was known at T. Load reads the store once; Source.At(t)
// is the only way a predictor gets data; Source.Outcomes(asOf) is the one reader allowed past a
// forecast's time, to settle what actually happened.
//
// Only what is immutable or dated is used: a request's id, repository, creation time, shape and
// autonomy; ledger entries with their write time; usage rows with theirs. Mutable state (the
// request's phase and type, the piece rows, stored graphs) is never read.
package asof

import (
	"fmt"
	"sort"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// Request is what never changes about a request.
type Request struct {
	ID        string
	Repo      string
	Shape     string
	Autonomy  int
	CreatedAt time.Time
}

// request is everything loaded about one request.
type request struct {
	Request
	// finalType is the planner's type tag. It is set at completion, so only outcomes read it.
	finalType      string
	managerSession string
	// entries are in time order (then id).
	entries  []store.WorkEntry
	sessions []store.Session
	// usage is the usage of the request's sessions, in time order.
	usage []store.Usage
}

// Source is Guild's history, read once.
type Source struct {
	// requests are in creation order (then id).
	requests []*request
	byID     map[string]*request
}

// Load reads every request with its ledger, sessions and usage. Times are in UTC.
func Load(st *store.Store) (*Source, error) {
	works, err := st.ListWork(true)
	if err != nil {
		return nil, fmt.Errorf("reading requests: %w", err)
	}
	sessions, err := st.AllSessions()
	if err != nil {
		return nil, fmt.Errorf("reading sessions: %w", err)
	}
	usage, err := st.ListUsage("", time.Unix(0, 0))
	if err != nil {
		return nil, fmt.Errorf("reading usage: %w", err)
	}
	usageBy := map[string][]store.Usage{}
	for _, u := range usage {
		u.At = u.At.UTC()
		usageBy[u.SessionID] = append(usageBy[u.SessionID], u)
	}
	src := &Source{byID: map[string]*request{}}
	for _, w := range works {
		entries, err := st.ListEntries(w.ID, 0, 0)
		if err != nil {
			return nil, fmt.Errorf("reading the ledger of %s: %w", w.ID, err)
		}
		for i := range entries {
			entries[i].At = entries[i].At.UTC()
			entries[i].ResolvedAt = utcPtr(entries[i].ResolvedAt)
			entries[i].DeliveredAt = utcPtr(entries[i].DeliveredAt)
		}
		sort.SliceStable(entries, func(i, j int) bool { return entryBefore(entries[i], entries[j]) })
		r := &request{Request: Request{ID: w.ID, Repo: w.Repo, Shape: w.Shape, Autonomy: w.Autonomy, CreatedAt: w.CreatedAt.UTC()},
			finalType: w.Type, managerSession: w.ManagerSession, entries: entries}
		src.requests = append(src.requests, r)
		src.byID[w.ID] = r
	}
	for _, s := range sessions {
		if r := src.byID[s.WorkID]; r != nil {
			r.sessions = append(r.sessions, s)
			r.usage = append(r.usage, usageBy[s.ID]...)
		}
	}
	for _, r := range src.requests {
		sort.SliceStable(r.usage, func(i, j int) bool { return r.usage[i].At.Before(r.usage[j].At) })
	}
	sort.SliceStable(src.requests, func(i, j int) bool {
		a, b := src.requests[i], src.requests[j]
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.Before(b.CreatedAt)
		}
		return a.ID < b.ID
	})
	return src, nil
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func entryBefore(a, b store.WorkEntry) bool {
	if !a.At.Equal(b.At) {
		return a.At.Before(b.At)
	}
	return a.ID < b.ID
}

// At is the history as it stood at t.
func (s *Source) At(t time.Time) View { return View{src: s, t: t} }

// RequestIDs lists every request, known at any time, in creation order. It is for choosing what
// to forecast or evaluate; what a request looked like at a moment comes from a View.
func (s *Source) RequestIDs() []string {
	out := make([]string, 0, len(s.requests))
	for _, r := range s.requests {
		out = append(out, r.ID)
	}
	return out
}

// entriesUntil are the request's entries written at or before t, as they stood at t: a time
// stamped later is cleared and data merged in later is left out. The slice and each entry's
// top-level data are copies.
func (r *request) entriesUntil(t time.Time) []store.WorkEntry {
	out := []store.WorkEntry{}
	for _, e := range r.entries {
		if e.At.After(t) {
			break
		}
		c := e
		if c.ResolvedAt != nil && c.ResolvedAt.After(t) {
			c.ResolvedAt = nil
		}
		if c.DeliveredAt != nil && c.DeliveredAt.After(t) {
			c.DeliveredAt = nil
		}
		if len(e.Data) > 0 {
			c.Data = make(map[string]any, len(e.Data))
			for k, v := range e.Data {
				c.Data[k] = v
			}
			for _, k := range lateKeys[e.Kind] {
				delete(c.Data, k)
			}
		}
		out = append(out, c)
	}
	return out
}
