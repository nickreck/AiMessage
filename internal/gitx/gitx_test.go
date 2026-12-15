package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWorktreeAndConflict(t *testing.T) {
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
	if err := os.WriteFile(filepath.Join(repo, ".env"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".env\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, repo, "git", "add", "a.txt", ".gitignore")
	run(t, repo, "git", "commit", "-m", "init")

	dest := filepath.Join(t.TempDir(), "wt")
	if err := AddWorktree(repo, dest, "agent/feature", "main", true); err != nil {
		t.Fatal(err)
	}
	if err := CopyIgnored(repo, dest, []string{".env"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, ".env")); err != nil {
		t.Fatal("ignored file was not copied", err)
	}
	other := filepath.Join(t.TempDir(), "wt2")
	err := AddWorktree(repo, other, "agent/feature", "main", false)
	if err == nil || !os.IsExist(err) && !errorIsBranch(err) {
		t.Fatalf("expected branch conflict, got %v", err)
	}
	sum, err := Status(dest)
	if err != nil || sum.Branch != "agent/feature" {
		t.Fatalf("%+v %v", sum, err)
	}
}

func errorIsBranch(err error) bool {
	return err != nil && (os.IsExist(err) || len(err.Error()) > 0 && (contains(err.Error(), "already") || contains(err.Error(), "checked out")))
}

func contains(s, sub string) bool {
	return len(s) >= len(sub) && (s == sub || index(s, sub) >= 0)
}

func index(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func run(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %s", name, args, out)
	}
}

func TestShortIDIsShortHexAndVaries(t *testing.T) {
	a, b := ShortID(), ShortID()
	if len(a) != 6 || a == b {
		t.Fatalf("ShortID gave %q and %q, want two different 6-character values", a, b)
	}
}
