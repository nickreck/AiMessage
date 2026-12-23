package cloud

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
)

// hub wakes the feeds of a repo when its records or commands change. A wake carries nothing:
// each feed reads what changed from the store, so a feed that is slow to wake misses nothing.
type hub struct {
	mu   sync.Mutex
	subs map[string]map[chan struct{}]bool // repo → wake channels
}

func newHub() *hub { return &hub{subs: map[string]map[chan struct{}]bool{}} }

// subscribe returns a channel woken after each change to the repo, and the function that stops
// it.
func (h *hub) subscribe(repo string) (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.subs[repo] == nil {
		h.subs[repo] = map[chan struct{}]bool{}
	}
	h.subs[repo][ch] = true
	return ch, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		delete(h.subs[repo], ch)
		if len(h.subs[repo]) == 0 {
			delete(h.subs, repo)
		}
	}
}

// notify wakes every feed of the repo. A feed already due to wake is not woken twice.
func (h *hub) notify(repo string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs[repo] {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// feed streams the repo's changes as server-sent events: who is looking at what, first and
// whenever it changes, every record written after the Last-Event-ID (or, without one, after the
// stream starts), every command result, and, to the caller's machine named by ?machine_id=, the
// commands it is to run, pending ones first. A ping comment keeps an idle stream open, and each
// ping re-checks the caller's access and sends the presence again when entries expired.
func (s *Server) feed(w http.ResponseWriter, r *http.Request) error {
	c, slug := callerOf(r), repoOf(r)
	var err error
	ctx := r.Context()
	machineID := r.URL.Query().Get("machine_id")
	if machineID != "" {
		if _, err := s.ownMachine(ctx, c, machineID); err != nil {
			return err
		}
	}
	// Subscribe before reading where the stream starts, so no change in between is missed.
	wake, stop := s.hub.subscribe(slug)
	defer stop()
	f := &feedStream{s: s, w: w, rc: http.NewResponseController(w), repo: slug, machineID: machineID, sent: map[string]bool{}}
	if last := r.Header.Get("Last-Event-ID"); last != "" {
		if f.seq, err = strconv.ParseInt(last, 10, 64); err != nil || f.seq < 0 {
			return fail(http.StatusBadRequest, wire.CodeBadRequest, "Last-Event-ID %q is not a record seq", last)
		}
	} else if f.seq, err = s.store.counter(ctx, slug, recordSeq); err != nil {
		return err
	}
	if f.change, err = s.store.counter(ctx, slug, commandChange); err != nil {
		return err
	}

	// A stream outlives any write timeout the server has.
	_ = f.rc.SetWriteDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	err = f.start(ctx)
	ping := time.NewTicker(s.ping)
	defer ping.Stop()
	for err == nil {
		select {
		case <-ctx.Done():
			return nil
		case <-s.ending:
			return nil
		case <-wake:
			err = f.catchUp(ctx)
		case <-ping.C:
			if err = s.checkAccess(ctx, c, slug, needPull); err == nil {
				err = f.sendPresenceChange()
			}
			if err == nil {
				err = f.write(": ping\n\n")
			}
		}
		if err == nil {
			err = f.rc.Flush()
		}
	}
	if ctx.Err() == nil {
		slog.Info("cloud feed ended", "repo", slug, "err", err)
	}
	return nil // the response has begun: the stream just ends
}

// feedStream is one open feed.
type feedStream struct {
	s         *Server
	w         http.ResponseWriter
	rc        *http.ResponseController
	repo      string
	machineID string          // the reading machine, or "" for a reader that runs nothing
	seq       int64           // last record seq sent
	change    int64           // last command change read
	sent      map[string]bool // ids of the pending commands sent to the machine
	presence  wire.Presence   // last presence sent
}

// start sends the repo's presence, the machine its pending commands and the records after the
// stream's start.
func (f *feedStream) start(ctx context.Context) error {
	if err := f.sendPresence(f.currentPresence()); err != nil {
		return err
	}
	if f.machineID != "" {
		pending, err := f.s.store.pendingCommands(ctx, f.repo, f.machineID)
		if err != nil {
			return err
		}
		for _, c := range pending {
			if err := f.sendCommand(c); err != nil {
				return err
			}
		}
		f.s.touch(ctx, f.machineID, f.s.now())
	}
	if err := f.sendRecords(ctx); err != nil {
		return err
	}
	return f.rc.Flush()
}

// catchUp sends what changed since the last wake.
func (f *feedStream) catchUp(ctx context.Context) error {
	if err := f.sendRecords(ctx); err != nil {
		return err
	}
	changed, err := f.s.store.commandsChangedAfter(ctx, f.repo, f.change)
	if err != nil {
		return err
	}
	if err := f.sendPresenceChange(); err != nil {
		return err
	}
	for _, c := range changed {
		f.change = c.Change
		switch {
		case c.Status != wire.StatusPending:
			delete(f.sent, c.ID)
			err = f.event(wire.EventCommandResult, "", c.Command)
		case c.TargetMachine == f.machineID && f.machineID != "":
			err = f.sendCommand(c)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// sendRecords sends every record after f.seq, a page at a time.
func (f *feedStream) sendRecords(ctx context.Context) error {
	for {
		recs, err := f.s.store.recordsAfter(ctx, f.repo, f.seq, wire.MaxRecordPage)
		if err != nil {
			return err
		}
		for _, rec := range recs {
			if err := f.event(wire.EventRecord, strconv.FormatInt(rec.Seq, 10), rec); err != nil {
				return err
			}
			f.seq = rec.Seq
		}
		if len(recs) < wire.MaxRecordPage {
			return nil
		}
	}
}

// currentPresence is the repo's presence now.
func (f *feedStream) currentPresence() wire.Presence {
	return f.s.presence.current(f.repo, stamp(f.s.now()))
}

// sendPresence sends p as the repo's presence.
func (f *feedStream) sendPresence(p wire.Presence) error {
	f.presence = p
	return f.event(wire.EventPresence, "", p)
}

// sendPresenceChange sends the repo's presence when it differs from the last sent.
func (f *feedStream) sendPresenceChange() error {
	if p := f.currentPresence(); !samePresence(p, f.presence) {
		return f.sendPresence(p)
	}
	return nil
}

// sendCommand sends a pending command to the machine once.
func (f *feedStream) sendCommand(c command) error {
	if f.sent[c.ID] {
		return nil
	}
	f.sent[c.ID] = true
	return f.event(wire.EventCommand, "", c.Command)
}

// event writes one event; id is the record seq, and empty for the events that are not replayed.
func (f *feedStream) event(name, id string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	msg := "event: " + name + "\n"
	if id != "" {
		msg += "id: " + id + "\n"
	}
	return f.write(msg + "data: " + string(data) + "\n\n")
}

// write writes to the stream; the caller flushes.
func (f *feedStream) write(s string) error {
	_, err := io.WriteString(f.w, s)
	return err
}
