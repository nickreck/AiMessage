//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// tweakBranch is a commission's integration branch, prepared in its worktree and pushed to the
// harness's local bare origin, with a second clone of origin that pushes to it as a Mend run would.
func tweakBranch(t *testing.T, h *buildersHarness) (workAgents, store.Work, string) {
	t.Helper()
	a := workAgents{m: h.srv.sess, srv: h.srv}
	w := store.Work{ID: "tw1", Repo: h.repo, Base: "main", IntegrationBranch: "agent/tweak-tw1"}
	dir, err := a.PrepareIntegration(w, w.IntegrationBranch)
	if err != nil {
		t.Fatal(err)
	}
	w.IntegrationWorktree = dir
	commitFile(t, dir, "piece.txt", "piece a\n")
	gitOut(t, dir, "push", "-q", "-u", "origin", w.IntegrationBranch)
	clone := filepath.Join(t.TempDir(), "clone")
	gitOut(t, h.repo, "clone", "-q", "-b", w.IntegrationBranch, h.origin, clone)
	return a, w, clone
}

func commitFile(t *testing.T, dir, name, text string) string {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, dir, "add", "-A")
	gitOut(t, dir, "commit", "-q", "-m", "change "+name)
	return gitOut(t, dir, "rev-parse", "HEAD")
}

func TestSyncIntegrationFastForwardsToOrigin(t *testing.T) {
	h := newBuildersHarness(t)
	a, w, clone := tweakBranch(t, h)
	pushed := commitFile(t, clone, "mend.txt", "fixed by Mend\n")
	gitOut(t, clone, "push", "-q", "origin", "HEAD")
	sha, err := a.SyncIntegration(w)
	if err != nil {
		t.Fatal(err)
	}
	if head := gitOut(t, w.IntegrationWorktree, "rev-parse", "HEAD"); sha != pushed || head != pushed {
		t.Fatalf("fast-forwarded to %s: returned %s, HEAD %s", pushed, sha, head)
	}
}

func TestSyncIntegrationRefusesADivergedBranch(t *testing.T) {
	h := newBuildersHarness(t)
	a, w, clone := tweakBranch(t, h)
	commitFile(t, clone, "remote.txt", "remote\n")
	gitOut(t, clone, "push", "-q", "origin", "HEAD")
	local := commitFile(t, w.IntegrationWorktree, "local.txt", "local\n")
	if _, err := a.SyncIntegration(w); err == nil || !strings.Contains(err.Error(), "diverged") {
		t.Fatalf("diverged: %v", err)
	}
	if head := gitOut(t, w.IntegrationWorktree, "rev-parse", "HEAD"); head != local {
		t.Fatalf("nothing is reset: HEAD %s, was %s", head, local)
	}
}

func TestUpdatePRPushesTheRoundAndRewritesTheBody(t *testing.T) {
	h := newBuildersHarness(t)
	a, w, _ := tweakBranch(t, h)
	tip := commitFile(t, w.IntegrationWorktree, "piece-b.txt", "piece b\n")
	if err := a.UpdatePR(w, work.PRUpdate{Dir: w.IntegrationWorktree, Branch: w.IntegrationBranch, Number: 7, Body: "Round two body", Labels: []string{"minor"}}); err != nil {
		t.Fatal(err)
	}
	if got := gitOut(t, h.origin, "rev-parse", "refs/heads/"+w.IntegrationBranch); got != tip {
		t.Fatalf("origin has the round: %s, want %s", got, tip)
	}
	log, _ := os.ReadFile(h.ghLog)
	if !strings.Contains(string(log), "pr edit 7 --body Round two body") || !strings.Contains(string(log), "pr edit 7 --add-label minor") {
		t.Fatalf("the body is rewritten and the label added: %s", log)
	}
	if strings.Contains(string(log), "pr create") {
		t.Fatalf("no new pull request: %s", log)
	}
}

// A branch GitHub moved on is refused by the push, which is never forced: origin keeps its commit.
func TestUpdatePRNeverForcesThePush(t *testing.T) {
	h := newBuildersHarness(t)
	a, w, clone := tweakBranch(t, h)
	remote := commitFile(t, clone, "remote.txt", "remote\n")
	gitOut(t, clone, "push", "-q", "origin", "HEAD")
	commitFile(t, w.IntegrationWorktree, "piece-b.txt", "piece b\n")
	if err := a.UpdatePR(w, work.PRUpdate{Dir: w.IntegrationWorktree, Branch: w.IntegrationBranch, Number: 7, Body: "x"}); err == nil {
		t.Fatal("a push over GitHub's commits is refused")
	}
	if got := gitOut(t, h.origin, "rev-parse", "refs/heads/"+w.IntegrationBranch); got != remote {
		t.Fatalf("origin keeps its commit: %s, want %s", got, remote)
	}
	if log, _ := os.ReadFile(h.ghLog); strings.Contains(string(log), "pr edit 7") {
		t.Fatalf("the body is not rewritten for a push that failed: %s", log)
	}
}

func TestTheOwnersMendRunWaitsForATweakRound(t *testing.T) {
	h := newPRHarness(t)
	if _, err := h.srv.store.UpdateWork(h.work, func(w *store.Work) error { w.Phase = work.PhaseTweaking; return nil }); err != nil {
		t.Fatal(err)
	}
	h.want(409, "POST", "/v1/work/"+h.work+"/mend", WorkMendRequest{}, nil)
	if !strings.Contains(h.lastBody, "tweak round") {
		t.Fatalf("the refusal says why: %s", h.lastBody)
	}
	if len(h.mendRuns()) != 0 || len(h.mendSessions()) != 0 {
		t.Fatal("nothing starts while a tweak round builds")
	}
}
