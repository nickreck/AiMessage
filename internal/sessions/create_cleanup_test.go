package sessions

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/events"
	"github.com/nickreck/aimessage/internal/store"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@t"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// A session whose agent cannot be launched leaves nothing behind: the worktree is removed and so is
// the branch this call created, so retrying a builder does not leak one branch per attempt.
func TestFailedLaunchRemovesTheBranchItCreated(t *testing.T) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	home := t.TempDir()
	t.Setenv("AIMESSAGE_HOME", home)
	t.Setenv("HOME", home)
	bin := t.TempDir() // only git is on the PATH: no claude, so the launch fails after the worktree exists
	if err := os.Symlink(gitPath, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	agents.ForgetCached()
	t.Cleanup(agents.ForgetCached)

	repo := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "init", "-q", "-b", "main", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "init")

	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	m := New(st, events.New(), "")
	_, err = m.Create(CreateRequest{Repo: repo, Name: "leak check", Tool: agents.Claude, Prompt: "p", Base: "main"})
	if err == nil {
		t.Fatal("the launch was expected to fail without an agent")
	}
	if branches := gitIn(t, repo, "branch", "--list", "agent/*"); branches != "" {
		t.Fatalf("the failed launch leaked a branch: %q (error was %v)", branches, err)
	}
	if wts := gitIn(t, repo, "worktree", "list", "--porcelain"); strings.Count(wts, "worktree ") != 1 {
		t.Fatalf("the failed launch leaked a worktree:\n%s", wts)
	}
}
