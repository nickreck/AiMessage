package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// Notification is one push notification to one phone. Title is the item's title and Body plain
// words; nothing else of the item goes through Apple. Repo, Kind and ID name the item the phone
// opens when it is tapped.
type Notification struct {
	Token       string
	Environment string
	Title       string
	Body        string
	Repo        string
	Kind        string
	ID          string
}

// ErrDeviceGone is what a Pusher returns when the phone's token is no longer valid; the service
// then forgets the token.
var ErrDeviceGone = errors.New("the device token is no longer valid")

// Pusher sends push notifications to phones. APNs is the one that reaches them.
type Pusher interface {
	Push(ctx context.Context, n Notification) error
}

// noPush is the Pusher of a service with push turned off: it sends nothing.
type noPush struct{}

func (noPush) Push(context.Context, Notification) error { return nil }

const (
	// pushQueueSize is how many record changes may wait to be pushed; one more is dropped.
	pushQueueSize = 256
	// pushSendTimeout bounds one notification's delivery.
	pushSendTimeout = 10 * time.Second
	// pushDrainGrace is how long the queued pushes get to go out when the service stops.
	pushDrainGrace = 5 * time.Second
	// pushCauseWindow is how soon after a person's command finished a record change counts as
	// that command's doing, so the person is not told about what they did themselves.
	pushCauseWindow = 30 * time.Second
	// pushMemory is how long an event that is not lifelong is remembered as pushed.
	pushMemory = 7 * 24 * time.Hour
	// pushDeviceLife is how long a phone's registration lasts unless it registers again.
	pushDeviceLife = 30 * 24 * time.Hour
)

// pushJob is one record change that calls for notifications.
type pushJob struct {
	repo, kind, id string
	// ownerID is the account whose machine wrote the record.
	ownerID int64
	title   string
	events  []pushEvent
	at      time.Time
}

// notifier pushes record changes to phones off the request path, one change at a time, in the
// order they were written. It owns its goroutine: close stops it.
type notifier struct {
	store  *store
	pusher Pusher
	grace  time.Duration

	mu     sync.Mutex
	closed bool
	jobs   chan pushJob

	cancel context.CancelFunc
	done   chan struct{}
}

func newNotifier(st *store, p Pusher, grace time.Duration) *notifier {
	ctx, cancel := context.WithCancel(context.Background())
	n := &notifier{store: st, pusher: p, grace: grace, jobs: make(chan pushJob, pushQueueSize), cancel: cancel, done: make(chan struct{})}
	go n.run(ctx)
	return n
}

// recordChanged queues the notifications a record write calls for. A body seen for the first
// time, after a deletion or for a deletion calls for none, so a Mac publishing what it already
// had tells nobody anything.
func (n *notifier) recordChanged(repo string, ownerID int64, prev json.RawMessage, rec wire.Record) {
	derive, ok := pushDerivers[rec.Kind]
	if !ok || prev == nil || rec.Deleted {
		return
	}
	title, events, err := derive(prev, rec.Body)
	if err != nil {
		slog.Warn("cloud push skipped: the record body does not decode", "repo", repo, "kind", rec.Kind, "id", rec.ID, "err", err)
		return
	}
	if len(events) > 0 {
		n.enqueue(pushJob{repo: repo, kind: rec.Kind, id: rec.ID, ownerID: ownerID, title: title, events: events, at: rec.UpdatedAt})
	}
}

func (n *notifier) enqueue(j pushJob) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		slog.Warn("cloud push dropped: the service is stopping", "repo", j.repo, "kind", j.kind, "id", j.id)
		return
	}
	select {
	case n.jobs <- j:
	default:
		slog.Warn("cloud push dropped: the queue is full", "repo", j.repo, "kind", j.kind, "id", j.id)
	}
}

// close takes no more changes, gives the queued ones grace to go out, then cancels what is
// left, and returns once the goroutine has ended.
func (n *notifier) close() {
	n.mu.Lock()
	if !n.closed {
		n.closed = true
		close(n.jobs)
	}
	n.mu.Unlock()
	defer n.cancel()
	grace := time.NewTimer(n.grace)
	defer grace.Stop()
	select {
	case <-n.done:
	case <-grace.C:
		n.cancel()
		<-n.done
	}
}

func (n *notifier) run(ctx context.Context) {
	defer close(n.done)
	for j := range n.jobs {
		if err := n.store.pruneStale(ctx, j.at); err != nil {
			slog.Warn("cloud push skipped", "repo", j.repo, "kind", j.kind, "id", j.id, "err", err)
			continue // a stale phone could be told
		}
		for _, ev := range j.events {
			if err := n.pushEvent(ctx, j, ev); err != nil {
				slog.Warn("cloud push failed", "repo", j.repo, "kind", j.kind, "id", j.id, "event", ev.name, "err", err)
			}
		}
	}
}

// pushEvent tells the record's people about one event, unless it was pushed before.
func (n *notifier) pushEvent(ctx context.Context, j pushJob, ev pushEvent) error {
	first, err := n.store.firstPush(ctx, pushKey{j.repo, j.kind, j.id, ev.name, ev.ref}, j.at)
	if err != nil || !first {
		return err
	}
	var skip int64
	if ev.byCommand {
		if skip, err = n.store.recentSender(ctx, j.repo, j.kind, j.id, j.at.Add(-pushCauseWindow)); err != nil {
			return err
		}
	}
	to, err := n.store.pushRecipients(ctx, j.repo, j.ownerID, skip)
	if err != nil {
		return err
	}
	for _, t := range to {
		n.send(ctx, Notification{Token: t.token, Environment: t.environment, Title: j.title, Body: ev.body,
			Repo: j.repo, Kind: j.kind, ID: j.id})
	}
	return nil
}

// send delivers one notification. A failure is logged; a token Apple no longer knows is
// forgotten.
func (n *notifier) send(ctx context.Context, note Notification) {
	ctx, cancel := context.WithTimeout(ctx, pushSendTimeout)
	defer cancel()
	err := n.pusher.Push(ctx, note)
	switch {
	case errors.Is(err, ErrDeviceGone):
		if err := n.store.forgetPushToken(ctx, note.Token); err != nil {
			slog.Warn("cloud push token not forgotten", "repo", note.Repo, "err", err)
		}
	case err != nil:
		slog.Warn("cloud push not delivered", "repo", note.Repo, "kind", note.Kind, "id", note.ID, "err", err)
	}
}

func (s *Server) putPushDevice(w http.ResponseWriter, r *http.Request) error {
	c, slug := callerOf(r), repoOf(r)
	var in wire.PushDevice
	if err := readJSON(w, r, &in); err != nil {
		return err
	}
	if err := wire.CheckPushDevice(in); err != nil {
		return badRequest(err)
	}
	if device := r.PathValue("device"); in.DeviceID != device {
		return fail(http.StatusBadRequest, wire.CodeBadRequest, "device_id %q is not the device %q of the path", in.DeviceID, device)
	}
	switch err := s.store.putPushDevice(r.Context(), c.ID, slug, in, s.now()); {
	case errors.Is(err, errTooManyDevices):
		return fail(http.StatusTooManyRequests, wire.CodeTooManyDevices, "%s already has %d phones registered for %s",
			c.Login, wire.MaxPhones, slug)
	case err != nil:
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Server) deletePushDevice(w http.ResponseWriter, r *http.Request) error {
	c, slug := callerOf(r), repoOf(r)
	device := r.PathValue("device")
	if err := wire.CheckMachineID(device); err != nil {
		return badRequest(err)
	}
	if err := s.store.deletePushDevice(r.Context(), c.ID, slug, device); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
