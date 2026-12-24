package daemon

import (
	"testing"
	"time"

	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/store/storetest"
	"github.com/nickreck/guild/internal/work"
)

// prStateServer is a server over a store mock whose work item w1 has the ledger entries, by kind.
func prStateServer(t *testing.T, entries map[string][]store.WorkEntry) *Server {
	t.Helper()
	t.Setenv("GUILD_HOME", t.TempDir())
	m := storetest.New()
	m.EntriesOfKindFunc = func(workID, kind string) ([]store.WorkEntry, error) {
		if workID != "w1" {
			return nil, nil
		}
		return entries[kind], nil
	}
	return &Server{store: m, quit: make(chan struct{})}
}

// prOpened is the deliverable entry of pull request n of project repo ("" the main one).
func prOpened(repo string, n int) store.WorkEntry {
	data := map[string]any{"kind": "pr", "url": "https://github.com/o/" + repo + "/pull/1", "number": float64(n), "state": "OPEN"}
	if repo != "" {
		data["repo"] = repo
	}
	return store.WorkEntry{WorkID: "w1", Kind: work.KindDeliverable, Data: data}
}

// mendRunning is an unfinished Mend run of project repo's pull request.
func mendRunning(repo string) store.WorkEntry {
	return store.WorkEntry{WorkID: "w1", Kind: work.KindMendStarted, At: time.Now(), Data: map[string]any{"session": "s-" + repo, "repo": repo}}
}

// With a pull request in each project, the cloud publishes the main project's in its own state:
// its CI, and none of the other project's Mend run.
func TestPRStateIsTheMainProjectsPullRequest(t *testing.T) {
	srv := prStateServer(t, map[string][]store.WorkEntry{
		work.KindDeliverable: {prOpened("mobile", 3), prOpened("", 7)},
		work.KindMendStarted: {mendRunning("mobile")},
	})
	srv.prWatch.record(prKey("w1", ""), prPoll{detail: github.Detail{CI: work.CIPassing}, at: time.Now()})
	srv.prWatch.record(prKey("w1", "mobile"), prPoll{detail: github.Detail{CI: work.CIFailing, Draft: true}, at: time.Now()})
	got := srv.prState("w1")
	if got.Repo != "" || got.CI != work.CIPassing || got.Draft || got.MendRunning {
		t.Errorf("state %+v, want the main project's: passing, not a draft, no Mend run", got)
	}
}

// With only an extra project's pull request, the cloud publishes that one in its own state, not
// the empty state of the main project's, which has none.
func TestPRStateIsTheOnlyPullRequestsWhenTheMainProjectHasNone(t *testing.T) {
	srv := prStateServer(t, map[string][]store.WorkEntry{
		work.KindDeliverable: {prOpened("mobile", 3)},
		work.KindMendStarted: {mendRunning("mobile")},
	})
	srv.prWatch.record(prKey("w1", "mobile"), prPoll{detail: github.Detail{CI: work.CIFailing, Draft: true}, at: time.Now()})
	got := srv.prState("w1")
	if got.Repo != "mobile" || got.CI != work.CIFailing || !got.Draft || !got.MendRunning {
		t.Errorf("state %+v, want mobile's: failing, a draft, its Mend run", got)
	}
}
