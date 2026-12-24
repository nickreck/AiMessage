//go:build integration

package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/readonly"
)

// wantNothingLeft fails when repo has an agent branch or a worktree besides its own checkout.
func wantNothingLeft(t *testing.T, repo string) {
	t.Helper()
	if branches := gitIn(t, repo, "branch", "--list", "agent/*"); branches != "" {
		t.Errorf("%s: a branch was left: %q", repo, branches)
	}
	if wts := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(wts, "worktree ") != 1 {
		t.Errorf("%s: a worktree was left:\n%s", repo, wts)
	}
}

// A session in two projects whose agent cannot be launched removes the worktree and the new branch
// in both.
func TestFailedLaunchRemovesEveryProjectsWorktreeAndBranch(t *testing.T) {
	onlyGit(t)
	app, mobile := newRepo(t, "app"), newRepo(t, "mobile")
	m := storeManager(t)
	_, err := m.Create(CreateRequest{Repo: app, ExtraRepos: []RepoRef{{Repo: mobile}}, Name: "both", Tool: agents.Claude, Prompt: "p"})
	if err == nil || !strings.Contains(err.Error(), "claude") {
		t.Fatalf("error %v, want the launch to fail without an agent", err)
	}
	wantNothingLeft(t, app)
	wantNothingLeft(t, mobile)
}

// When the folder of a later project cannot be made, the ones made before it are removed again,
// with their new branches.
func TestAFolderThatCannotBeMadeUndoesTheOnesBefore(t *testing.T) {
	onlyGit(t)
	app, mobile := newRepo(t, "app"), newRepo(t, "mobile")
	blocked := filepath.Join(paths.Worktrees(), "mobile", "agent-x")
	if err := os.MkdirAll(blocked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(blocked, "taken"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	m := storeManager(t)
	_, err := m.Create(CreateRequest{Repo: app, ExtraRepos: []RepoRef{{Repo: mobile}}, Branch: "agent/x", NewBranch: true, Name: "both", Tool: agents.Claude, Prompt: "p"})
	if err == nil || !strings.Contains(err.Error(), "preparing the folder in mobile") {
		t.Fatalf("error %v, want the mobile folder to fail", err)
	}
	wantNothingLeft(t, app)
	wantNothingLeft(t, mobile)
}

// A read-only session in two projects whose agent cannot be launched removes both scratches and
// every baseline.
func TestFailedReadonlyLaunchRemovesEveryScratch(t *testing.T) {
	onlyGit(t)
	app, mobile := newRepo(t, "app"), newRepo(t, "mobile")
	m := storeManager(t)
	_, err := m.Create(CreateRequest{ID: "ro1", Repo: app, ExtraRepos: []RepoRef{{Repo: mobile}}, Policy: PolicyReadOnly, Name: "ro", Tool: agents.Claude, Prompt: "p"})
	if err == nil {
		t.Fatal("the launch was expected to fail without an agent")
	}
	wantNothingLeft(t, app)
	wantNothingLeft(t, mobile)
	for i := range 2 {
		if _, ok := readonly.LoadBaseline(readonly.TreeKey("ro1", i)); ok {
			t.Errorf("the baseline of folder %d was left", i)
		}
	}
}
