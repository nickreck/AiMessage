package cloudsynctest

import (
	"cmp"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
)

// feed streams the repo's changes as server-sent events, as the service does: the presence first
// and whenever it changes, to the caller's machine named by ?machine_id= its pending commands,
// every record written after the Last-Event-ID (or the stream's start), every command result,
// and the new commands for the machine. An idle stream pings, and each ping re-checks the
// caller's access.
func (f *fakeCloud) feed(w http.ResponseWriter, r *http.Request, c caller, slug string) error {
	ctx := r.Context()
	s := &feedStream{repo: slug, machineID: r.URL.Query().Get("machine_id"), sent: map[string]bool{}}
	last := r.Header.Get("Last-Event-ID")
	if last != "" {
		seq, err := strconv.ParseInt(last, 10, 64)
		if err != nil || seq < 0 {
			return refuse(http.StatusBadRequest, wire.CodeBadRequest, "Last-Event-ID %q is not a record seq", last)
		}
		s.seq = seq
	}
	f.mu.Lock()
	if s.machineID != "" {
		if _, err := f.ownMachineLocked(c, s.machineID); err != nil {
			f.mu.Unlock()
			return err
		}
		f.touchLocked(s.machineID)
	}
	repo := f.repoLocked(slug)
	if last == "" {
		s.seq = int64(len(repo.log))
	}
	s.change = int64(len(repo.commandLog))
	wake := f.changed
	msg, err := f.feedStartLocked(s, repo)
	f.mu.Unlock()
	if err != nil {
		return err
	}

	rc := http.NewResponseController(w)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	ping := time.NewTicker(f.ping)
	defer ping.Stop()
	for {
		if _, err := io.WriteString(w, msg); err != nil {
			return nil // the reader has gone
		}
		if err := rc.Flush(); err != nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-f.ending:
			return nil
		case <-wake:
			f.mu.Lock()
			wake = f.changed
			msg, err = f.feedCatchUpLocked(s, f.repoLocked(slug))
			f.mu.Unlock()
		case <-ping.C:
			if err := f.checkAccess(ctx, c, slug, needPull); err != nil {
				return nil // the caller lost access, or GitHub cannot say: the stream just ends
			}
			f.mu.Lock()
			msg, err = f.presenceChangeLocked(s, f.repoLocked(slug))
			f.mu.Unlock()
			msg += ": ping\n\n"
		}
		if err != nil {
			slog.Warn("fake cloud feed ended: an event did not encode", "repo", slug, "err", err)
			return nil // the response has begun: the stream just ends
		}
	}
}

// feedStream is one open feed.
type feedStream struct {
	repo      string
	machineID string          // the reading machine, or "" for a reader that runs nothing
	seq       int64           // last record seq sent
	change    int64           // last command change read
	sent      map[string]bool // ids of the pending commands sent to the machine
	presence  wire.Presence   // last presence sent
	// presenceVersion is the repo's presenceVersion when presence was sent.
	presenceVersion int64
}

// feedStartLocked is what a feed sends first: the presence, the machine's pending commands,
// oldest first, and the records after the stream's start. The pending commands come from the
// machine's index, O(its pending commands). The caller holds mu.
func (f *fakeCloud) feedStartLocked(s *feedStream, repo *fakeRepo) (string, error) {
	var b strings.Builder
	s.presence, s.presenceVersion = repo.snapshot(), repo.presenceVersion
	if err := writeEvent(&b, wire.EventPresence, "", s.presence); err != nil {
		return "", err
	}
	for _, id := range repo.pending[s.machineID] {
		cmd := f.commands[id]
		s.sent[id] = true
		if err := writeEvent(&b, wire.EventCommand, "", cmd.Command); err != nil {
			return "", err
		}
	}
	if err := s.writeRecords(&b, repo); err != nil {
		return "", err
	}
	return b.String(), nil
}

// feedCatchUpLocked is what changed since the feed last looked: new records, the presence when
// it changed, command results, and new commands for the machine. The caller holds mu.
func (f *fakeCloud) feedCatchUpLocked(s *feedStream, repo *fakeRepo) (string, error) {
	var b strings.Builder
	if err := s.writeRecords(&b, repo); err != nil {
		return "", err
	}
	presence, err := f.presenceChangeLocked(s, repo)
	if err != nil {
		return "", err
	}
	b.WriteString(presence)
	for _, cmd := range f.commandsAfterLocked(repo, s.change) {
		s.change = cmd.change
		switch {
		case cmd.Status != wire.StatusPending:
			delete(s.sent, cmd.ID)
			err = writeEvent(&b, wire.EventCommandResult, "", cmd.Command)
		case cmd.target == s.machineID && s.machineID != "" && !s.sent[cmd.ID]:
			s.sent[cmd.ID] = true
			err = writeEvent(&b, wire.EventCommand, "", cmd.Command)
		}
		if err != nil {
			return "", err
		}
	}
	return b.String(), nil
}

// writeRecords writes every record after s.seq.
func (s *feedStream) writeRecords(b *strings.Builder, repo *fakeRepo) error {
	for _, rec := range repo.recordsAfter(s.seq, int64(len(repo.log))) {
		if err := writeEvent(b, wire.EventRecord, strconv.FormatInt(rec.Seq, 10), rec); err != nil {
			return err
		}
		s.seq = rec.Seq
	}
	return nil
}

// presenceChangeLocked is the presence event when the repo's presence differs from the last the
// feed sent, and "" otherwise. It is O(1) until the presence changes; only then does it build
// and sort a snapshot, O(v log v) for v viewers. The caller holds mu.
func (f *fakeCloud) presenceChangeLocked(s *feedStream, repo *fakeRepo) (string, error) {
	if s.presenceVersion == repo.presenceVersion {
		return "", nil
	}
	s.presenceVersion = repo.presenceVersion
	p := repo.snapshot()
	if samePresence(p, s.presence) {
		return "", nil // changes that undid each other
	}
	s.presence = p
	var b strings.Builder
	err := writeEvent(&b, wire.EventPresence, "", p)
	return b.String(), err
}

// writeEvent writes one event; id is the record seq, and empty for the events that are not
// replayed.
func writeEvent(b *strings.Builder, name, id string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	b.WriteString("event: " + name + "\n")
	if id != "" {
		b.WriteString("id: " + id + "\n")
	}
	b.WriteString("data: " + string(data) + "\n\n")
	return nil
}

// putPresence replaces what the caller's Mac or phone shows of the repo and answers the repo's
// presence. A Mac must be one of the caller's machines; a phone's id is only its own.
func (f *fakeCloud) putPresence(w http.ResponseWriter, r *http.Request, c caller, slug string) error {
	var in wire.PresencePut
	if err := readBody(w, r, &in, false); err != nil {
		return err
	}
	if err := wire.CheckPresence(in); err != nil {
		return badRequest(err)
	}
	k := presenceKey{c.Login, in.MachineID, cmp.Or(in.Device, wire.DeviceMac)}
	f.mu.Lock()
	defer f.mu.Unlock()
	if k.device == wire.DeviceMac {
		if _, err := f.ownMachineLocked(c, in.MachineID); err != nil {
			return err
		}
	}
	repo := f.repoLocked(slug)
	if repo.show(k, in.Items, f.stamp()) {
		repo.presenceVersion++
		f.changedLocked()
	}
	writeJSON(w, http.StatusOK, repo.snapshot())
	return nil
}

// show replaces what the machine k shows, keeping the Since of each item it still shows, and
// reports whether that changed what k shows; no items take it out of the presence.
func (r *fakeRepo) show(k presenceKey, items []wire.PresenceItem, now time.Time) bool {
	before := r.presence[k]
	if len(items) == 0 {
		delete(r.presence, k)
		return len(before) > 0
	}
	since := map[wire.PresenceItem]time.Time{}
	for _, v := range r.presence[k] {
		since[wire.PresenceItem{Kind: v.Kind, ID: v.ID}] = v.Since
	}
	viewers := make([]wire.Viewer, len(items))
	for i, it := range items {
		at, ok := since[wire.PresenceItem{Kind: it.Kind, ID: it.ID}]
		if !ok {
			at = now
		}
		viewers[i] = wire.Viewer{Login: k.login, MachineID: k.machineID, Device: k.device, Kind: it.Kind, ID: it.ID, Active: it.Active, Since: at}
	}
	r.presence[k] = viewers
	return !slices.EqualFunc(before, viewers, sameViewer)
}

// snapshot is every viewer of the repo, sorted by kind, id, login, machine and device.
func (r *fakeRepo) snapshot() wire.Presence {
	viewers := []wire.Viewer{}
	for _, vs := range r.presence {
		viewers = append(viewers, vs...)
	}
	slices.SortFunc(viewers, func(a, b wire.Viewer) int {
		return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID),
			cmp.Compare(a.Login, b.Login), cmp.Compare(a.MachineID, b.MachineID), cmp.Compare(a.Device, b.Device))
	})
	return wire.Presence{Viewers: viewers}
}

func samePresence(a, b wire.Presence) bool { return slices.EqualFunc(a.Viewers, b.Viewers, sameViewer) }

func sameViewer(x, y wire.Viewer) bool {
	sx, sy := x.Since, y.Since
	x.Since, y.Since = time.Time{}, time.Time{}
	return x == y && sx.Equal(sy)
}
