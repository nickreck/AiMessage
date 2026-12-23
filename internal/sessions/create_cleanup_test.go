//go:build integration

package sessions

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/status"
	"github.com/nickreck/guild/internal/store"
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
	t.Setenv("GUILD_HOME", home)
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

// A work builder whose branch was deleted outside is not silently started again on a new empty
// branch: its work would be gone without a word. An ordinary session still gets its branch back.
func TestRelaunchOfABuilderWhoseBranchWasDeletedFails(t *testing.T) {
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	home := t.TempDir()
	t.Setenv("GUILD_HOME", home)
	t.Setenv("HOME", home)
	bin := t.TempDir()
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
	// A builder whose branch is gone is refused for that reason. An ordinary session is not: it gets
	// past the branch check and fails only at the launch, since this PATH has no agent.
	for _, tc := range []struct {
		role, work, wantErr string
	}{{RoleWorker, "w1", "no longer exists"}, {RoleQuick, "", "claude not found"}} {
		rec := store.Session{ID: "s-" + tc.role, Name: "b", Tool: agents.Claude, Role: tc.role, WorkID: tc.work, RepoPath: repo, Branch: "agent/gone",
			Worktree: filepath.Join(t.TempDir(), "gone"), BaseBranch: "main", Status: StatusWaiting, StartedAt: time.Now(), StateAt: time.Now()}
		if err := st.SaveSession(rec); err != nil {
			t.Fatal(err)
		}
		_, err := m.relaunch(rec, "", true)
		if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
			t.Fatalf("role %q: error %v, want one containing %q", tc.role, err, tc.wantErr)
		}
	}
}

// Every conversation a manager launches has an id of its own, so the work orchestrator can tell a
// relaunched one from the one before even when the old chat's memory is reused.
func TestEveryChatHasItsOwnID(t *testing.T) {
	m, _ := newTestManager(t)
	var ids []string
	for i := 0; i < 3; i++ {
		ch, err := chat.Start([]string{"sleep", "30"}, t.TempDir(), nil, chat.Options{})
		if err != nil {
			t.Skipf("cannot start a process: %v", err)
		}
		t.Cleanup(func() { _ = ch.Kill() })
		rec := store.Session{ID: "s", Status: StatusWaiting}
		m.mu.Lock()
		m.live["s"] = m.liveFor(rec, ch, status.New(time.Now(), "launch"))
		m.mu.Unlock()
		ids = append(ids, m.Liveness("s").ChatID)
	}
	if ids[0] == "" || ids[0] == ids[1] || ids[1] == ids[2] || ids[0] == ids[2] {
		t.Fatalf("chat ids: %v", ids)
	}
}
