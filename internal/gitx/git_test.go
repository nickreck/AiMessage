package gitx

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestScenarioAAndBAndConflict(t *testing.T) {
	root := initRepo(t)
	ctx := context.Background()

	destA := filepath.Join(t.TempDir(), "implement-memory")
	if err := AddWorktree(ctx, AddRequest{
		Root: root, Dest: destA, Branch: "agent/implement-memory", Base: "main", Create: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(destA, "notes.txt"), []byte("session"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "notes.txt")); !os.IsNotExist(err) {
		t.Fatalf("session file leaked into primary checkout: %v", err)
	}
	head, err := run(ctx, destA, "branch", "--show-current")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(head) != "agent/implement-memory" {
		t.Fatalf("branch = %q", head)
	}

	if _, err := run(ctx, root, "branch", "feature"); err != nil {
		t.Fatal(err)
	}
	destB := filepath.Join(t.TempDir(), "feature")
	if err := AddWorktree(ctx, AddRequest{Root: root, Dest: destB, Branch: "feature"}); err != nil {
		t.Fatal(err)
	}
	branches, err := Branches(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, b := range branches {
		if b.Name == "feature" {
			count++
			got, _ := filepath.EvalSymlinks(b.CheckedOut)
			want, _ := filepath.EvalSymlinks(destB)
			if got != want {
				t.Fatalf("feature checkout = %q", b.CheckedOut)
			}
		}
	}
	if count != 1 {
		t.Fatalf("feature branch count = %d", count)
	}

	err = AddWorktree(ctx, AddRequest{Root: root, Dest: filepath.Join(t.TempDir(), "again"), Branch: "feature"})
	if err == nil || !strings.Contains(err.Error(), "already checked out") {
		t.Fatalf("conflict error = %v", err)
	}

	dirty, err := Dirty(ctx, destA)
	if err != nil || !dirty {
		t.Fatalf("dirty=%v err=%v", dirty, err)
	}
	if err := RemoveWorktree(ctx, root, destA); err == nil {
		t.Fatal("removed dirty worktree")
	}
	if err := os.Remove(filepath.Join(destA, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	if err := RemoveWorktree(ctx, root, destA); err != nil {
		t.Fatal(err)
	}
}

func TestPrimaryCheckoutDoesNotBlockNewBranch(t *testing.T) {
	root := initRepo(t)
	dest := filepath.Join(t.TempDir(), "wt")
	if err := AddWorktree(context.Background(), AddRequest{
		Root: root, Dest: dest, Branch: "agent/task", Base: "main", Create: true,
	}); err != nil {
		t.Fatal(err)
	}
}

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=agentctl",
			"GIT_AUTHOR_EMAIL=agentctl@example.com",
			"GIT_COMMITTER_NAME=agentctl",
			"GIT_COMMITTER_EMAIL=agentctl@example.com",
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
	git("init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("repo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", "README.md")
	git("commit", "-m", "init")
	return dir
}
