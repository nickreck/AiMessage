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

func TestFetchOriginAndFreshBase(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	remote := t.TempDir()
	run(t, remote, "git", "init", "-b", "main")
	run(t, remote, "git", "config", "user.email", "t@example.com")
	run(t, remote, "git", "config", "user.name", "Test")
	run(t, remote, "git", "commit", "--allow-empty", "-m", "one")
	clone := filepath.Join(t.TempDir(), "clone")
	run(t, filepath.Dir(clone), "git", "clone", remote, clone)
	if got := FreshBase(clone, "main"); got != "origin/main" {
		t.Fatalf("up-to-date base: got %q", got)
	}
	run(t, remote, "git", "commit", "--allow-empty", "-m", "two")
	if err := FetchOrigin(clone); err != nil {
		t.Fatal(err)
	}
	want, _ := Run(remote, "rev-parse", "main")
	if got, _ := Run(clone, "rev-parse", "origin/main"); got != want {
		t.Fatalf("origin/main not updated: %s != %s", got, want)
	}
	if got := FreshBase(clone, "main"); got != "origin/main" {
		t.Fatalf("behind base: got %q", got)
	}
	run(t, clone, "git", "config", "user.email", "t@example.com")
	run(t, clone, "git", "config", "user.name", "Test")
	run(t, clone, "git", "reset", "--hard", "origin/main")
	run(t, clone, "git", "commit", "--allow-empty", "-m", "local only")
	if got := FreshBase(clone, "main"); got != "main" {
		t.Fatalf("local-ahead base: got %q", got)
	}
	if err := FetchOrigin(t.TempDir()); err == nil {
		t.Fatal("expected error without origin")
	}
}

func TestUpdateLocalBase(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	remote := t.TempDir()
	run(t, remote, "git", "init", "-b", "main")
	run(t, remote, "git", "config", "user.email", "t@example.com")
	run(t, remote, "git", "config", "user.name", "Test")
	run(t, remote, "git", "commit", "--allow-empty", "-m", "one")
	clone := filepath.Join(t.TempDir(), "clone")
	run(t, filepath.Dir(clone), "git", "clone", remote, clone)
	run(t, clone, "git", "config", "user.email", "t@example.com")
	run(t, clone, "git", "config", "user.name", "Test")

	// Checked out and clean: fast-forwards.
	run(t, remote, "git", "commit", "--allow-empty", "-m", "two")
	if err := FetchOrigin(clone); err != nil {
		t.Fatal(err)
	}
	if err := UpdateLocalBase(clone, "main"); err != nil {
		t.Fatal(err)
	}
	want, _ := Run(remote, "rev-parse", "main")
	if got, _ := Run(clone, "rev-parse", "main"); got != want {
		t.Fatalf("checked-out main not updated")
	}

	// Not checked out: moves the ref.
	run(t, clone, "git", "checkout", "-b", "work")
	run(t, remote, "git", "commit", "--allow-empty", "-m", "three")
	if err := FetchOrigin(clone); err != nil {
		t.Fatal(err)
	}
	if err := UpdateLocalBase(clone, "main"); err != nil {
		t.Fatal(err)
	}
	want, _ = Run(remote, "rev-parse", "main")
	if got, _ := Run(clone, "rev-parse", "main"); got != want {
		t.Fatalf("idle main not updated")
	}

	// Diverged: left alone.
	run(t, clone, "git", "checkout", "main")
	run(t, clone, "git", "commit", "--allow-empty", "-m", "local")
	run(t, remote, "git", "commit", "--allow-empty", "-m", "four")
	if err := FetchOrigin(clone); err != nil {
		t.Fatal(err)
	}
	before, _ := Run(clone, "rev-parse", "main")
	if err := UpdateLocalBase(clone, "main"); err == nil {
		t.Fatal("expected diverged error")
	}
	if got, _ := Run(clone, "rev-parse", "main"); got != before {
		t.Fatal("diverged main was moved")
	}
}

func TestBranchesWithOrigin(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "gitconfig"))
	remote := t.TempDir()
	run(t, remote, "git", "init", "-b", "main")
	run(t, remote, "git", "config", "user.email", "t@example.com")
	run(t, remote, "git", "config", "user.name", "Test")
	run(t, remote, "git", "commit", "--allow-empty", "-m", "one")
	clone := filepath.Join(t.TempDir(), "clone")
	run(t, filepath.Dir(clone), "git", "clone", remote, clone)
	run(t, remote, "git", "branch", "feature")
	if err := FetchOrigin(clone); err != nil {
		t.Fatal(err)
	}
	got, err := BranchesWithOrigin(clone)
	if err != nil || len(got) != 2 || got[0] != "main" || got[1] != "feature" {
		t.Fatalf("%v %v", got, err)
	}
	if FreshBase(clone, "feature") != "origin/feature" {
		t.Fatal("origin-only base should resolve to origin/feature")
	}
}

func TestShortIDIsShortHexAndVaries(t *testing.T) {
	a, b := ShortID(), ShortID()
	if len(a) != 6 || a == b {
		t.Fatalf("ShortID gave %q and %q, want two different 6-character values", a, b)
	}
}

func TestRemoteOriginIsTheConfiguredAddress(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := t.TempDir()
	run(t, repo, "git", "init", "-q")
	if got := RemoteOrigin(repo); got != "" {
		t.Errorf("no origin: %q", got)
	}
	run(t, repo, "git", "remote", "add", "origin", "https://github.com/Acme/App.git")
	run(t, repo, "git", "config", "url.file:///somewhere/else.git.insteadOf", "https://github.com/Acme/App.git")
	if got := RemoteOrigin(repo); got != "https://github.com/Acme/App.git" {
		t.Errorf("origin %q, want the configured address, not the insteadOf rewrite", got)
	}
	if got := RemoteOrigin(t.TempDir()); got != "" {
		t.Errorf("not a repo: %q", got)
	}
}
