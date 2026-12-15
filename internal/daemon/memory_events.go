package daemon

import (
	"log/slog"
	"strconv"
	"strings"

	"github.com/nickreck/aimessage/internal/memory"
	"github.com/nickreck/aimessage/internal/store"
)

// trackMemory has the store keep a note of every memory lookup mem serves.
func trackMemory(mem *memory.Service, st *store.Store) {
	mem.OnEvent(func(e memory.Event) { recordMemoryEvent(st, e) })
}

// recordMemoryEvent keeps a note of every time memory was consulted, for the
// analytics Memory tab. A failure is logged and never reaches the agent.
func recordMemoryEvent(st *store.Store, e memory.Event) {
	ids := make([]string, len(e.IDs))
	for i, id := range e.IDs {
		ids[i] = strconv.FormatInt(id, 10)
	}
	err := st.AddMemoryEvent(store.MemoryEvent{Kind: e.Kind, Source: e.Source, Event: e.Name, SessionID: e.SessionID,
		Repo: e.Repo, Query: e.Query, Hits: e.Hits, IDs: strings.Join(ids, ","), Chars: e.Chars})
	if err != nil {
		slog.Warn("recording memory event", "err", err)
	}
}
