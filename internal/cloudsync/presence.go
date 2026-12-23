package cloudsync

import (
	"context"
	"log/slog"
	"maps"
	"slices"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// presenceRepeat is how often an unchanged presence that is not empty is told again, well inside
// the cloud's 45s expiry.
const presenceRepeat = 15 * time.Second

// Viewer is another machine looking at an item of a synced repo: a teammate's, or one of the
// owner's other Macs.
type Viewer struct {
	// Repo is the synced repo's slug (owner/repo).
	Repo string `json:"repo"`
	wire.Viewer
}

// Viewers lists who else is looking at the synced repos' items, as their open feeds last said;
// this Mac's own machine is left out. It is sorted by repo, then by kind, id, login and machine.
func (a *Agent) Viewers() []Viewer {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	out := []Viewer{}
	for _, slug := range slices.Sorted(maps.Keys(a.presence)) {
		for _, v := range a.presence[slug] {
			out = append(out, Viewer{Repo: slug, Viewer: v})
		}
	}
	return out
}

// setPresence keeps who else is looking at the repo's items (nil for no one), and tells the bus
// when that changed.
func (a *Agent) setPresence(slug string, viewers []wire.Viewer) {
	a.stateMu.Lock()
	same := sameViewers(a.presence[slug], viewers)
	if len(viewers) == 0 {
		delete(a.presence, slug)
	} else {
		a.presence[slug] = viewers
	}
	a.stateMu.Unlock()
	if !same {
		a.publish(map[string]string{"repo": slug, "presence": "changed"})
	}
}

func sameViewers(a, b []wire.Viewer) bool {
	return slices.EqualFunc(a, b, func(x, y wire.Viewer) bool {
		return x.Login == y.Login && x.MachineID == y.MachineID && x.Device == y.Device && x.Kind == y.Kind && x.ID == y.ID &&
			x.Active == y.Active && x.Since.Equal(y.Since)
	})
}

// heartbeat starts telling the cloud what this Mac shows of the repo, and returns the func that
// stops it and waits for it to end.
func (a *Agent) heartbeat(ctx context.Context, c *client, machine string, r Repo) (stop func()) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.sendPresence(ctx, c, machine, r)
	}()
	return func() {
		cancel()
		<-done
	}
}

// sendPresence reads Local.Presence every PresenceEvery until ctx ends, and PUTs it when it
// changed, or when presenceRepeat has passed since the last PUT and it is not empty. A PUT that
// fails is tried again on the next read.
func (a *Agent) sendPresence(ctx context.Context, c *client, machine string, r Repo) {
	var sent []wire.PresenceItem
	var sentAt time.Time
	for {
		select {
		case <-ctx.Done():
			return
		case <-a.o.After(a.o.PresenceEvery):
		}
		items, now := a.o.Local.Presence(r), a.o.Now()
		if slices.Equal(items, sent) && (len(items) == 0 || now.Sub(sentAt) < presenceRepeat) {
			continue
		}
		if err := c.putPresence(ctx, r.Slug, wire.PresencePut{MachineID: machine, Device: wire.DeviceMac, Items: items}); err != nil {
			slog.Debug("cloud presence not sent; sent again on the next read", "repo", r.Slug, "err", err)
			continue
		}
		sent, sentAt = items, now
	}
}
