package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// scratchRepo makes a repo with one commit on main.
func scratchRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	run(t, repo, "git", "init", "-b", "main")
	run(t, repo, "git", "config", "user.email", "t@example.com")
	run(t, repo, "git", "config", "user.name", "Test")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", "a.txt")
	run(t, repo, "git", "commit", "-m", "init")
	return repo
}

func TestDetachedWorktreeLifecycle(t *testing.T) {
	repo := scratchRepo(t)
	dest := filepath.Join(t.TempDir(), "wt", ".ro-1")
	if err := AddDetachedWorktree(repo, dest, "main"); err != nil {
		t.Fatal(err)
	}
	st, err := Status(dest)
	if err != nil {
		t.Fatal(err)
	}
	if st.Branch != "HEAD" {
		t.Fatalf("branch %q, want a detached HEAD", st.Branch)
	}
	if branches, _ := Branches(repo); len(branches) != 1 {
		t.Fatalf("a detached worktree must not add a branch: %v", branches)
	}
	// A build artifact and a modified file: forced removal takes both.
	if err := os.WriteFile(filepath.Join(dest, "out.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dest, "a.txt"), []byte("changed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RemoveScratchWorktree(repo, dest); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("scratch tree still there: %v", err)
	}
	// Removing it again is fine, and the worktree list is clean.
	if err := RemoveScratchWorktree(repo, dest); err != nil {
		t.Fatal(err)
	}
	list, _ := ListWorktrees(repo)
	if len(list) != 1 {
		t.Fatalf("worktrees left: %v", list)
	}
}

func TestGitDirsOfLinkedWorktree(t *testing.T) {
	repo := scratchRepo(t)
	dest := filepath.Join(t.TempDir(), "wt")
	if err := AddDetachedWorktree(repo, dest, "main"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = RemoveScratchWorktree(repo, dest) })
	common, gitDir, err := GitDirs(dest)
	if err != nil {
		t.Fatal(err)
	}
	realRepo, _ := filepath.EvalSymlinks(repo)
	if !containsPath(common, filepath.Join(realRepo, ".git")) {
		t.Errorf("common dir %v does not include %s", common, filepath.Join(realRepo, ".git"))
	}
	for _, p := range append(append([]string{}, common...), gitDir...) {
		if !filepath.IsAbs(p) {
			t.Errorf("%q is not absolute", p)
		}
	}
	if containsPath(gitDir, filepath.Join(realRepo, ".git")) {
		t.Errorf("a linked worktree's git dir is its own folder, got %v", gitDir)
	}
	// A plain checkout: both are the same .git folder.
	common, gitDir, err = GitDirs(repo)
	if err != nil {
		t.Fatal(err)
	}
	if !containsPath(common, filepath.Join(realRepo, ".git")) || !containsPath(gitDir, filepath.Join(realRepo, ".git")) {
		t.Errorf("plain checkout: %v %v", common, gitDir)
	}
}

func containsPath(list []string, want string) bool {
	for _, p := range list {
		if p == want {
			return true
		}
		if a, err := filepath.EvalSymlinks(p); err == nil && a == want {
			return true
		}
	}
	return false
}

func TestTrackedChangesAndResetScratch(t *testing.T) {
	repo := scratchRepo(t)
	dest := filepath.Join(t.TempDir(), "wt")
	if err := AddDetachedWorktree(repo, dest, "main"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = RemoveScratchWorktree(repo, dest) })
	head, err := Head(dest)
	if err != nil || head == "" {
		t.Fatalf("head %q %v", head, err)
	}
	if ch, _ := TrackedChanges(dest); len(ch) != 0 {
		t.Fatalf("fresh tree has changes: %v", ch)
	}
	// Untracked files (build output) are not changes.
	if err := os.WriteFile(filepath.Join(dest, "build.out"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if ch, _ := TrackedChanges(dest); len(ch) != 0 {
		t.Fatalf("untracked file counted: %v", ch)
	}
	if err := os.WriteFile(filepath.Join(dest, "a.txt"), []byte("edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, dest, "git", "-c", "user.email=t@example.com", "-c", "user.name=T", "commit", "-qam", "sneaky")
	if now, _ := Head(dest); now == head {
		t.Fatal("test setup: HEAD did not move")
	}
	if err := ResetScratch(dest, head); err != nil {
		t.Fatal(err)
	}
	if now, _ := Head(dest); now != head {
		t.Errorf("HEAD %s, want %s", now, head)
	}
	if b, _ := os.ReadFile(filepath.Join(dest, "a.txt")); string(b) != "a\n" {
		t.Errorf("a.txt = %q", b)
	}
	if _, err := os.Stat(filepath.Join(dest, "build.out")); !os.IsNotExist(err) {
		t.Errorf("untracked file survived the reset: %v", err)
	}
	// The repo's own checkout and branch are untouched.
	if tip := BranchTip(repo, "main"); tip != head {
		t.Errorf("main moved to %s", tip)
	}
}
