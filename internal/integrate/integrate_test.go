package integrate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/gitx"
)

// repo makes a real repository with one commit on main, in a temp dir, with an isolated git
// environment (no global config, fixed identity).
func repo(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
	dir := filepath.Join(t.TempDir(), "r")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "init", "-q", "-b", "main")
	write(t, dir, "a.txt", "base\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "base")
	return dir
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := gitx.Run(dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// branchWith makes a branch off the integration branch's current tip with one commit.
func branchWith(t *testing.T, repoDir, branch, from, file, text string) {
	t.Helper()
	wt := filepath.Join(t.TempDir(), "wt-"+branch)
	git(t, repoDir, "worktree", "add", "-q", "-b", branch, wt, from)
	write(t, wt, file, text)
	git(t, wt, "add", "-A")
	git(t, wt, "commit", "-q", "-m", "work on "+branch)
	git(t, repoDir, "worktree", "remove", "--force", wt)
}

func integration(t *testing.T, r string) (branch, wt string) {
	t.Helper()
	branch, wt = "agent/int-1", filepath.Join(t.TempDir(), "int")
	if err := Prepare(r, branch, "main", wt); err != nil {
		t.Fatal(err)
	}
	return branch, wt
}

func TestPrepareIsIdempotentAndSurvivesARemovedWorktree(t *testing.T) {
	r := repo(t)
	branch, wt := integration(t, r)
	if err := Prepare(r, branch, "main", wt); err != nil {
		t.Fatalf("second prepare: %v", err)
	}
	if got := git(t, wt, "symbolic-ref", "--short", "HEAD"); got != branch {
		t.Fatal(got)
	}
	if err := Remove(r, wt); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(r, branch, "main", wt); err != nil {
		t.Fatalf("prepare after the worktree was removed: %v", err)
	}
}

// A folder that already holds another repository's checkout of the branch is refused, never taken
// for this repository's integration worktree.
func TestPrepareRefusesAnotherRepositorysCheckout(t *testing.T) {
	other, r := repo(t), repo(t)
	branch, wt := integration(t, other)
	err := Prepare(r, branch, "main", wt)
	if err == nil || !strings.Contains(err.Error(), "another repository") {
		t.Fatalf("prepare in another repository's checkout: %v", err)
	}
	if out, _ := gitx.Run(r, "branch", "--list", branch); out != "" {
		t.Fatalf("nothing is created in the refused repository: %q", out)
	}
}

func TestMergeCleanThenAlreadyIsIdempotent(t *testing.T) {
	r := repo(t)
	branch, wt := integration(t, r)
	branchWith(t, r, "agent/p1", branch, "p1.txt", "one\n")
	res, err := Merge(wt, "agent/p1", "Merge piece p1")
	if err != nil || res.Conflict || res.Already || res.SHA == "" {
		t.Fatalf("%+v %v", res, err)
	}
	if parents := strings.Fields(git(t, wt, "log", "-1", "--format=%P")); len(parents) != 2 {
		t.Fatalf("a --no-ff merge commit has two parents: %v", parents)
	}
	if _, err := os.Stat(filepath.Join(wt, "p1.txt")); err != nil {
		t.Fatal("the piece's file is in the integration tree")
	}
	again, err := Merge(wt, "agent/p1", "Merge piece p1")
	if err != nil || !again.Already || again.SHA != res.SHA {
		t.Fatalf("a merge commit already present is recognised and gives the same sha: %+v (want %s) %v", again, res.SHA, err)
	}
	if n := git(t, wt, "rev-list", "--count", "HEAD"); n != "3" {
		t.Fatalf("no second merge commit: %s commits", n)
	}
}

func TestMergeConflictAbortsAndLeavesTheWorktreeClean(t *testing.T) {
	r := repo(t)
	branch, wt := integration(t, r)
	branchWith(t, r, "agent/p1", branch, "a.txt", "from p1\n")
	if _, err := Merge(wt, "agent/p1", "m1"); err != nil {
		t.Fatal(err)
	}
	tip := git(t, wt, "rev-parse", "HEAD")
	// p2 was cut from main before p1 merged and edits the same file.
	branchWith(t, r, "agent/p2", "main", "a.txt", "from p2\n")
	res, err := Merge(wt, "agent/p2", "m2")
	if err != nil || !res.Conflict || len(res.Files) != 1 || res.Files[0] != "a.txt" {
		t.Fatalf("%+v %v", res, err)
	}
	if git(t, wt, "status", "--porcelain") != "" || git(t, wt, "rev-parse", "HEAD") != tip {
		t.Fatal("the failed merge left the worktree dirty or moved HEAD")
	}
	if _, err := os.Stat(gitDirFile(wt, "MERGE_HEAD")); err == nil {
		t.Fatal("merge still in progress")
	}
}

func TestConflictResolvedByTheBuilderThenMergesAfterRetry(t *testing.T) {
	r := repo(t)
	branch, wt := integration(t, r)
	branchWith(t, r, "agent/p1", branch, "a.txt", "from p1\n")
	if _, err := Merge(wt, "agent/p1", "m1"); err != nil {
		t.Fatal(err)
	}
	branchWith(t, r, "agent/p2", "main", "a.txt", "from p2\n")
	if res, _ := Merge(wt, "agent/p2", "m2"); !res.Conflict {
		t.Fatal("expected a conflict")
	}
	// The builder merges the integration tip into its branch and resolves.
	b := filepath.Join(t.TempDir(), "builder")
	git(t, r, "worktree", "add", "-q", b, "agent/p2")
	_, _ = gitx.Run(b, "merge", "--no-edit", branch)
	write(t, b, "a.txt", "resolved\n")
	git(t, b, "add", "-A")
	git(t, b, "commit", "-q", "-m", "resolve")
	git(t, r, "worktree", "remove", "--force", b)
	res, err := Merge(wt, "agent/p2", "m2")
	if err != nil || res.Conflict || res.Already || res.SHA == "" {
		t.Fatalf("retry after resolving: %+v %v", res, err)
	}
	if got, _ := os.ReadFile(filepath.Join(wt, "a.txt")); string(got) != "resolved\n" {
		t.Fatalf("%q", got)
	}
}

func TestDirtyIntegrationWorktreeIsResetAndReported(t *testing.T) {
	r := repo(t)
	branch, wt := integration(t, r)
	branchWith(t, r, "agent/p1", branch, "p1.txt", "one\n")
	write(t, wt, "a.txt", "scribble\n")
	write(t, wt, "stray.txt", "x\n")
	res, err := Merge(wt, "agent/p1", "m1")
	if err != nil || res.Conflict || res.Reset == "" {
		t.Fatalf("%+v %v", res, err)
	}
	if git(t, wt, "status", "--porcelain") != "" {
		t.Fatal("not clean")
	}
	if got, _ := os.ReadFile(filepath.Join(wt, "a.txt")); string(got) != "base\n" {
		t.Fatalf("the scribble was discarded: %q", got)
	}
}

func TestCleanAbortsAnUnfinishedMerge(t *testing.T) {
	r := repo(t)
	branch, wt := integration(t, r)
	branchWith(t, r, "agent/p1", branch, "a.txt", "from p1\n")
	if _, err := Merge(wt, "agent/p1", "m1"); err != nil {
		t.Fatal(err)
	}
	branchWith(t, r, "agent/p2", "main", "a.txt", "from p2\n")
	_, _ = gitx.Run(wt, "merge", "--no-ff", "agent/p2") // leaves a conflicted merge in progress, as a crash would
	found, err := Clean(wt)
	if err != nil || found == "" {
		t.Fatalf("%q %v", found, err)
	}
	if git(t, wt, "status", "--porcelain") != "" {
		t.Fatal("not clean")
	}
}

func TestMergeMissingBranchIsAnError(t *testing.T) {
	r := repo(t)
	_, wt := integration(t, r)
	if _, err := Merge(wt, "agent/none", "m"); err == nil {
		t.Fatal("expected an error")
	}
}

func TestHasCommits(t *testing.T) {
	r := repo(t)
	branch, _ := integration(t, r)
	if HasCommits(r, branch, "main") {
		t.Fatal("a fresh integration branch has no commits of its own")
	}
	branchWith(t, r, "agent/p1", "main", "p1.txt", "x\n")
	if !HasCommits(r, "agent/p1", "main") {
		t.Fatal("p1 has a commit")
	}
}

// syncSetup is a repository whose integration branch is checked out in a worktree and pushed to a
// local bare origin, with a second clone that pushes to that origin as a Mend run or the owner would.
func syncSetup(t *testing.T) (dir, clone string) {
	t.Helper()
	r := repo(t)
	origin := filepath.Join(t.TempDir(), "origin.git")
	git(t, r, "init", "-q", "--bare", "-b", "main", origin)
	git(t, r, "remote", "add", "origin", origin)
	git(t, r, "push", "-q", "-u", "origin", "main")
	dir = filepath.Join(t.TempDir(), "int")
	if err := Prepare(r, "agent/int", "main", dir); err != nil {
		t.Fatal(err)
	}
	write(t, dir, "piece.txt", "piece\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "piece")
	git(t, dir, "push", "-q", "-u", "origin", "agent/int")
	clone = filepath.Join(t.TempDir(), "clone")
	git(t, r, "clone", "-q", "-b", "agent/int", origin, clone)
	return dir, clone
}

func commitAndPush(t *testing.T, dir, file, text string) string {
	t.Helper()
	write(t, dir, file, text)
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "change "+file)
	git(t, dir, "push", "-q", "origin", "HEAD")
	return git(t, dir, "rev-parse", "HEAD")
}

func TestSyncFastForwardsToCommitsPushedToOrigin(t *testing.T) {
	dir, clone := syncSetup(t)
	pushed := commitAndPush(t, clone, "mend.txt", "fixed by Mend\n")
	sha, err := Sync(dir, "agent/int")
	if err != nil {
		t.Fatal(err)
	}
	if head := git(t, dir, "rev-parse", "HEAD"); sha != pushed || head != pushed {
		t.Fatalf("fast-forwarded to %s: got %s, HEAD %s", pushed, sha, head)
	}
	if _, err := os.Stat(filepath.Join(dir, "mend.txt")); err != nil {
		t.Fatal("the worktree holds origin's commit")
	}
}

func TestSyncLeavesABranchAtOrAheadOfOrigin(t *testing.T) {
	dir, _ := syncSetup(t)
	write(t, dir, "local.txt", "not pushed yet\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "local")
	local := git(t, dir, "rev-parse", "HEAD")
	sha, err := Sync(dir, "agent/int")
	if err != nil || sha != local {
		t.Fatalf("a branch ahead of origin stays: %s %v", sha, err)
	}
}

func TestSyncRefusesADivergedBranchAndChangesNothing(t *testing.T) {
	dir, clone := syncSetup(t)
	commitAndPush(t, clone, "remote.txt", "remote\n")
	write(t, dir, "local.txt", "local\n")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "local")
	local := git(t, dir, "rev-parse", "HEAD")
	_, err := Sync(dir, "agent/int")
	if err == nil || !strings.Contains(err.Error(), "diverged") {
		t.Fatalf("diverged: %v", err)
	}
	if head := git(t, dir, "rev-parse", "HEAD"); head != local {
		t.Fatalf("nothing is reset: HEAD %s, was %s", head, local)
	}
}

func TestSyncWithoutOriginIsAnError(t *testing.T) {
	r := repo(t)
	dir := filepath.Join(t.TempDir(), "int")
	if err := Prepare(r, "agent/int", "main", dir); err != nil {
		t.Fatal(err)
	}
	if _, err := Sync(dir, "agent/int"); err == nil || !strings.Contains(err.Error(), "fetching origin") {
		t.Fatalf("no origin: %v", err)
	}
}
