package cloudsync

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/store"
)

// feed is one repo's open event stream.
type feed struct {
	base, machine string
	cancel        context.CancelFunc
	done          chan struct{}
	connected     bool // guarded by Agent.stateMu
}

// maxRetry is the longest wait before a lost feed reconnects.
const maxRetry = time.Minute

// runFeeds keeps a feed open for each synced repo, on the cloud and machine given, and stops the
// others.
func (a *Agent) runFeeds(base string, c *client, machine string, repos []Repo) {
	a.stopFeeds(func(slug string) bool {
		f := a.feeds[slug]
		return f.base != base || f.machine != machine || !containsSlug(repos, slug)
	})
	a.feedsMu.Lock()
	defer a.feedsMu.Unlock()
	for _, r := range repos {
		if a.feeds[r.Slug] != nil {
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		f := &feed{base: base, machine: machine, cancel: cancel, done: make(chan struct{})}
		a.feeds[r.Slug] = f
		go a.follow(ctx, f, c, r)
	}
}

func containsSlug(repos []Repo, slug string) bool {
	for _, r := range repos {
		if r.Slug == slug {
			return true
		}
	}
	return false
}

// stopFeeds stops the feeds whose slug drop picks and waits until they have ended.
func (a *Agent) stopFeeds(drop func(slug string) bool) {
	a.feedsMu.Lock()
	var stopped []*feed
	for slug, f := range a.feeds {
		if drop(slug) {
			f.cancel()
			stopped = append(stopped, f)
			delete(a.feeds, slug)
		}
	}
	a.feedsMu.Unlock()
	for _, f := range stopped {
		<-f.done
	}
}

// follow reads the repo's feed until ctx ends, reconnecting after a wait that doubles while it
// keeps failing.
func (a *Agent) follow(ctx context.Context, f *feed, c *client, r Repo) {
	defer close(f.done)
	wait := a.o.RetryEvery
	for {
		err := a.read(ctx, f, c, r)
		a.setConnected(f, false)
		a.setPresence(r.Slug, nil) // what the feed said may be stale by now
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, errConnected) {
			wait = a.o.RetryEvery // it was up: start the backoff afresh
		} else {
			a.setRepoErr(r.Slug, err)
		}
		slog.Info("cloud feed lost; reconnecting", "repo", r.Slug, "in", wait, "err", err)
		select {
		case <-ctx.Done():
			return
		case <-a.o.After(wait):
		}
		wait = min(wait*2, maxRetry)
	}
}

func (a *Agent) setConnected(f *feed, on bool) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	f.connected = on
}

// errConnected wraps the end of a feed that had connected.
var errConnected = errors.New("the feed ended")

// maxEventBytes bounds one event; the cloud never sends a record over wire.MaxBody.
const maxEventBytes = 2 * wire.MaxBody

// sseEvent is one server-sent event.
type sseEvent struct {
	name, id, data string
}

// read opens the feed after the last mirrored seq and handles its events until it ends, is silent
// for FeedIdle or ctx ends.
func (a *Agent) read(ctx context.Context, f *feed, c *client, r Repo) error {
	seq, err := a.o.Store.CloudSeq(r.Slug)
	if err != nil {
		return err
	}
	body, err := c.feed(ctx, r.Slug, f.machine, seq)
	if err != nil {
		return err
	}
	defer body.Close()
	a.setConnected(f, true)
	a.setRepoErr(r.Slug, nil)
	defer a.heartbeat(ctx, c, f.machine, r)()
	evs := make(chan sseEvent)
	lines := make(chan struct{}, 1) // any line, a ping too, shows the stream is alive
	ended := make(chan error, 1)
	stop := make(chan struct{})
	defer close(stop)
	go func() { ended <- scanEvents(body, evs, lines, stop) }()
	idle := time.NewTimer(a.o.FeedIdle)
	defer idle.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-ended:
			return fmt.Errorf("%w: %v", errConnected, err)
		case <-idle.C:
			return fmt.Errorf("%w: silent for %s", errConnected, a.o.FeedIdle)
		case <-lines:
			idle.Reset(a.o.FeedIdle)
		case ev := <-evs:
			idle.Reset(a.o.FeedIdle)
			if err := a.handle(ctx, c, f.machine, r, ev); err != nil {
				return fmt.Errorf("%w: %v", errConnected, err)
			}
		}
	}
}

// scanEvents reads server-sent events from rd until it ends or stop closes. It signals lines for
// every line read and sends each complete event on evs.
func scanEvents(rd io.Reader, evs chan<- sseEvent, lines chan<- struct{}, stop <-chan struct{}) error {
	br := bufio.NewReader(rd)
	var ev sseEvent
	size := 0
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			if err == io.EOF {
				return errors.New("the cloud closed the feed")
			}
			return err
		}
		select {
		case lines <- struct{}{}:
		default:
		}
		if size += len(line); size > maxEventBytes {
			return errors.New("an event is too large")
		}
		line = strings.TrimRight(line, "\r\n")
		switch field, value, _ := strings.Cut(line, ":"); {
		case line == "":
			if ev.data != "" || ev.name != "" {
				select {
				case evs <- ev:
				case <-stop:
					return nil
				}
			}
			ev, size = sseEvent{}, 0
		case field == "": // a comment: the ping
		default:
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "event":
				ev.name = value
			case "id":
				ev.id = value
			case "data":
				if ev.data != "" {
					ev.data += "\n"
				}
				ev.data += value
			}
		}
	}
}

// handle acts on one event: a record is mirrored, a command run, a result or presence announced. An error
// here is the store failing, which ends the feed so the event is read again.
func (a *Agent) handle(ctx context.Context, c *client, machine string, r Repo, ev sseEvent) error {
	switch ev.name {
	case wire.EventRecord:
		var rec wire.Record
		if err := json.Unmarshal([]byte(ev.data), &rec); err != nil {
			slog.Warn("cloud sent an unreadable record", "repo", r.Slug, "err", err)
			return nil
		}
		if err := a.o.Store.PutCloudRecord(store.CloudRecord{Repo: r.Slug, Record: rec}); err != nil {
			return err
		}
		if err := a.o.Store.SetCloudSeq(r.Slug, rec.Seq); err != nil {
			return err
		}
		a.publish(map[string]string{"repo": r.Slug, "kind": rec.Kind, "id": rec.ID})
	case wire.EventCommand:
		var cmd wire.Command
		if err := json.Unmarshal([]byte(ev.data), &cmd); err != nil {
			slog.Warn("cloud sent an unreadable command", "repo", r.Slug, "err", err)
			return nil
		}
		return a.answer(ctx, c, machine, r, cmd)
	case wire.EventPresence:
		var p wire.Presence
		if err := json.Unmarshal([]byte(ev.data), &p); err != nil {
			slog.Warn("cloud sent an unreadable presence", "repo", r.Slug, "err", err)
			return nil
		}
		a.setPresence(r.Slug, slices.DeleteFunc(p.Viewers, func(v wire.Viewer) bool { return v.MachineID == machine && v.Device != wire.DevicePhone }))
	case wire.EventCommandResult:
		var cmd wire.Command
		if err := json.Unmarshal([]byte(ev.data), &cmd); err == nil {
			a.publish(map[string]string{"repo": r.Slug, "command": cmd.ID, "status": cmd.Status})
		}
	}
	return nil
}

// interruptedRun is the result of a command that was running when the Mac stopped: it may or may
// not have taken effect, so it is not run again.
const interruptedRun = "the Mac restarted while running this command; check the item and try again"

// answer runs a command at most once and sends its result. A marker saved before it runs, and the
// result saved after, are kept until the cloud has the result: a command the feed replays after a
// lost reply gets the same result, and one replayed after a crash mid-run is reported failed rather
// than run a second time.
func (a *Agent) answer(ctx context.Context, c *client, machine string, r Repo, cmd wire.Command) error {
	res, err := a.resultOf(ctx, c, machine, r, cmd)
	if err != nil {
		return err
	}
	err = c.commandResult(ctx, r.Slug, cmd.ID, res)
	if err != nil && !isCode(err, wire.CodeAnswered) && !isCode(err, wire.CodeNotFound) {
		slog.Warn("cloud command result not delivered; sent again when the feed replays it", "repo", r.Slug, "command", cmd.ID, "err", err)
		return nil
	}
	return a.o.Store.DropCloudResult(cmd.ID)
}

// resultOf is the kept result of a command, or else the result of running it now, saved.
func (a *Agent) resultOf(ctx context.Context, c *client, machine string, r Repo, cmd wire.Command) (wire.CommandResult, error) {
	var res wire.CommandResult
	saved, ok, err := a.o.Store.CloudResult(cmd.ID)
	switch {
	case err != nil:
		return res, err
	case ok:
		return res, json.Unmarshal([]byte(saved), &res)
	}
	started, err := a.o.Store.CloudStarted(cmd.ID)
	switch {
	case err != nil:
		return res, err
	case started:
		res = wire.CommandResult{Status: wire.StatusFailed, Message: interruptedRun}
	default:
		if err := a.o.Store.MarkCloudStarted(cmd.ID); err != nil {
			return res, err
		}
		res = a.run(ctx, c, machine, r, cmd)
		a.Wake() // push what the command changed
	}
	raw, err := json.Marshal(res)
	if err != nil {
		return res, err
	}
	return res, a.o.Store.SaveCloudResult(cmd.ID, string(raw))
}

// run carries out a command after checking it is this Mac's to run: the repo still syncs here,
// and the target is a record this Mac pushed (and has not deleted) or, for a machine command,
// this Mac. A command that asks for a reply sends it to c before its result is sent.
func (a *Agent) run(ctx context.Context, c *client, machine string, r Repo, cmd wire.Command) wire.CommandResult {
	failed := func(format string, args ...any) wire.CommandResult {
		return wire.CommandResult{Status: wire.StatusFailed, Message: fmt.Sprintf(format, args...)}
	}
	cfg, err := a.o.Store.LoadConfig()
	if err != nil {
		return failed("%v", err)
	}
	if !a.syncs(cfg, r.Name) {
		return failed("cloud sync is off for %s on %s", r.Slug, a.o.MachineName)
	}
	if cmd.Kind == wire.KindMachine {
		if cmd.TargetID != machine {
			return failed("the command is for another machine")
		}
	} else if p, ok, err := a.o.Store.GetCloudPushed(r.Slug, cmd.Kind, cmd.TargetID); err != nil {
		return failed("%v", err)
	} else if !ok || p.Deleted {
		return failed("%s %s is not on %s", cmd.Kind, cmd.TargetID, a.o.MachineName)
	}
	if err := wire.CheckCommand(cmd.Kind, cmd.Action, cmd.Args); err != nil {
		return failed("%v", err)
	}
	if kind, ok := wire.ReplyKind(cmd.Action); ok {
		return resultOfRun("", a.runReplying(ctx, c, machine, r, cmd, kind))
	}
	return resultOfRun(a.o.Local.Run(r, cmd))
}

// resultOfRun is the result of a command that ran: rejected when the item refused it, failed on
// any other error, else done, with what it started either way (a work.compare can fail after one
// of its sessions started).
func resultOfRun(workID string, err error) wire.CommandResult {
	switch {
	case IsRejected(err):
		return wire.CommandResult{Status: wire.StatusRejected, Message: err.Error(), WorkID: workID}
	case err != nil:
		return wire.CommandResult{Status: wire.StatusFailed, Message: err.Error(), WorkID: workID}
	}
	return wire.CommandResult{Status: wire.StatusDone, WorkID: workID}
}
