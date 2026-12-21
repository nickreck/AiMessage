package cloudsync

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"path/filepath"
	"slices"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/store"
)

// scrubberFor replaces the folders of this Mac a body of the repo could name.
func (a *Agent) scrubberFor(r Repo) scrubber {
	return newScrubber(
		root{r.Path, "[repo]"},
		root{filepath.Join(a.o.GuildHome, "worktrees"), "[worktrees]"},
		root{a.o.GuildHome, "[guild]"},
		root{a.o.Home, "~"},
	)
}

// push sends the repo's records that changed since they were last pushed, and a deletion for each
// pushed record that is gone (closed, removed or no longer synced).
func (a *Agent) push(ctx context.Context, c *client, machine string, r Repo) error {
	snaps, err := a.o.Local.Snapshots(r)
	if err != nil {
		return err
	}
	mem, err := a.memorySnapshots(r)
	if err != nil {
		return err
	}
	snaps = append(snaps, mem...)
	pushed, err := a.o.Store.CloudPushedOf(r.Slug)
	if err != nil {
		return err
	}
	last := map[[2]string]store.CloudPushed{}
	for _, p := range pushed {
		last[[2]string{p.Kind, p.ID}] = p
	}
	sc := a.scrubberFor(r)
	for _, snap := range snaps {
		key := [2]string{snap.Kind, snap.ID}
		prev, had := last[key]
		delete(last, key)
		body, hash, err := sc.clean(snap.Body)
		if err != nil {
			return err
		}
		if had && !prev.Deleted && prev.Hash == hash {
			continue
		}
		if err := a.put(ctx, c, machine, r.Slug, store.CloudPushed{Kind: snap.Kind, ID: snap.ID, Version: prev.Version, Hash: hash}, snap.Version, body); err != nil {
			return err
		}
	}
	for _, prev := range last {
		if prev.Deleted {
			continue
		}
		if err := a.put(ctx, c, machine, r.Slug, store.CloudPushed{Kind: prev.Kind, ID: prev.ID, Version: prev.Version, Deleted: true}, 0, nil); err != nil {
			return err
		}
	}
	return nil
}

// put writes one record, at version when it is set and else at one above the one last pushed (and
// no earlier than now), and records the push. A write
// the cloud refuses for good (another machine owns the id, the body is too large or malformed)
// is recorded too, so it is not sent again until the record changes.
func (a *Agent) put(ctx context.Context, c *client, machine, slug string, p store.CloudPushed, version int64, body json.RawMessage) error {
	p.Version = max(a.o.Now().UnixNano(), p.Version+1)
	if version > 0 {
		p.Version = version
	}
	_, err := c.putRecord(ctx, slug, p.Kind, p.ID, wire.RecordPut{MachineID: machine, Version: p.Version, Deleted: p.Deleted, Body: body})
	var ae *APIError
	if errors.As(err, &ae) && slices.Contains([]int{http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusBadRequest}, ae.Status) {
		slog.Warn("cloud refused a record; it is sent again when it changes", "repo", slug, "kind", p.Kind, "id", p.ID, "err", err)
		err = nil
	}
	if err != nil {
		return err
	}
	return a.o.Store.SetCloudPushed(slug, p)
}

// retireOthers ends the sync of every repo something is kept for that no longer syncs: its feed
// stops, its pushed records are deleted from the cloud (so teammates neither see them nor send them
// commands), and the mirror, pushed versions and cursor are forgotten. A repo whose deletions fail
// is retried on the next pass.
func (a *Agent) retireOthers(ctx context.Context, c *client, machine string, synced []Repo) error {
	kept, err := a.o.Store.CloudRepos()
	if err != nil {
		return err
	}
	slugs := slugsOf(synced)
	var errs []error
	for _, slug := range kept {
		if slices.Contains(slugs, slug) {
			continue
		}
		a.stopFeeds(func(s string) bool { return s == slug })
		if err := a.retire(ctx, c, machine, slug); err != nil {
			a.setRepoErr(slug, err)
			errs = append(errs, err)
			continue
		}
		a.setRepoErr(slug, nil)
	}
	return errors.Join(errs...)
}

func (a *Agent) retire(ctx context.Context, c *client, machine, slug string) error {
	pushed, err := a.o.Store.CloudPushedOf(slug)
	if err != nil {
		return err
	}
	for _, p := range pushed {
		if p.Deleted {
			continue
		}
		p.Deleted, p.Hash = true, ""
		if err := a.put(ctx, c, machine, slug, p, 0, nil); err != nil {
			return err
		}
	}
	return a.o.Store.ForgetCloudRepo(slug)
}
