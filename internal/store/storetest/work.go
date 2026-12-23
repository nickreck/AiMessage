package storetest

import (
	"sync"

	"github.com/nickreck/guild/internal/store"
)

// WorkHolder gives a Mock the behaviour of a store that holds one work item and its ledger, in
// memory. A test that needs more than the mock's no-op defaults calls HoldWork on its own mock;
// the holder belongs to that mock alone, so nothing is shared between tests.
type WorkHolder struct {
	mu      sync.Mutex
	work    store.Work
	entries []store.WorkEntry
}

// HoldWork makes m answer GetWork, SaveWork, UpdateWork, AppendEntry, LastEntries and ListEntries
// for w and its entries. Every other method stays a no-op unless the test sets it.
func HoldWork(m *Mock, w store.Work) *WorkHolder {
	h := &WorkHolder{work: w}
	m.GetWorkFunc = func(id string) (store.Work, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if id != h.work.ID {
			return store.Work{}, store.ErrNoWork
		}
		return h.work, nil
	}
	m.SaveWorkFunc = func(w store.Work) error {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.work = w
		return nil
	}
	m.UpdateWorkFunc = func(id string, fn func(*store.Work) error) (store.Work, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if id != h.work.ID {
			return store.Work{}, store.ErrNoWork
		}
		w := h.work
		if err := fn(&w); err != nil {
			return store.Work{}, err
		}
		h.work = w
		return w, nil
	}
	m.AppendEntryFunc = func(e store.WorkEntry) (store.WorkEntry, bool, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if e.IdemKey != "" {
			for _, have := range h.entries {
				if have.IdemKey == e.IdemKey {
					return have, false, nil
				}
			}
		}
		e.ID = int64(len(h.entries) + 1)
		h.entries = append(h.entries, e)
		return e, true, nil
	}
	m.ListEntriesFunc = func(workID string, after int64, limit int) ([]store.WorkEntry, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		var out []store.WorkEntry
		for _, e := range h.entries {
			if e.WorkID == workID && e.ID > after && (limit <= 0 || len(out) < limit) {
				out = append(out, e)
			}
		}
		return out, nil
	}
	m.LastEntriesFunc = func(workID string, n int) ([]store.WorkEntry, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		var out []store.WorkEntry
		for _, e := range h.entries {
			if e.WorkID == workID {
				out = append(out, e)
			}
		}
		if n > 0 && len(out) > n {
			out = out[len(out)-n:]
		}
		return out, nil
	}
	return h
}

// Work is the held work item as it is now.
func (h *WorkHolder) Work() store.Work {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.work
}

// Entries are the ledger entries appended so far.
func (h *WorkHolder) Entries() []store.WorkEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]store.WorkEntry(nil), h.entries...)
}
