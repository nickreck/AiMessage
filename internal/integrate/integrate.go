// Package integrate is the git side of a work item's integration branch: the daemon's own
// worktree of that branch, where finished pieces are merged with --no-ff. Only the daemon writes
// there; no agent ever does. Nothing here rewrites history or force-pushes, and a merge that fails
// is aborted and the worktree checked clean again before returning.
package integrate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nickreck/guild/internal/gitx"
)

// Prepare makes sure the integration branch exists, cut from base, and is checked out in the
// worktree dest. It is idempotent: an existing branch and worktree are left as they are. A dest
// that is a checkout of another repository is an error, never taken for this one's.
func Prepare(repo, branch, base, dest string) error {
	if gitx.IsRepo(dest) {
		if !sameRepository(dest, repo) {
			return fmt.Errorf("%s is a checkout of another repository than %s", dest, repo)
		}
		if cur, err := gitx.Run(dest, "symbolic-ref", "--short", "-q", "HEAD"); err == nil && cur == branch {
			return nil
		}
	}
	if gitx.BranchTip(repo, branch) != "" {
		// The branch survived (a restart, or the worktree was removed): attach a worktree to it.
		if existing, _ := gitx.WorktreePath(repo, branch); existing != "" {
			if existing == dest {
				return nil
			}
			return fmt.Errorf("%s is checked out at %s", branch, existing)
		}
		_ = gitx.PruneWorktrees(repo)
		return gitx.AddWorktree(repo, dest, branch, "", false)
	}
	if base == "" {
		base = gitx.DefaultBranch(repo)
	}
	if gitx.FetchOrigin(repo) == nil {
		_ = gitx.UpdateLocalBase(repo, base)
		base = gitx.FreshBase(repo, base)
	}
	_ = gitx.PruneWorktrees(repo)
	return gitx.AddWorktree(repo, dest, branch, base, true)
}

// sameRepository reports whether dir is a checkout of repo: repo itself or one of its worktrees.
func sameRepository(dir, repo string) bool {
	a, _, errA := gitx.GitDirs(dir)
	b, _, errB := gitx.GitDirs(repo)
	return errA == nil && errB == nil && a[len(a)-1] == b[len(b)-1]
}

// Worktree is where the integration worktree of a branch lives.
func Worktree(root, repoName, branch string) string {
	return filepath.Join(root, gitx.Slug(repoName), gitx.Slug(branch))
}

// Result is what one merge attempt did.
type Result struct {
	// SHA is the merge commit (or, for Already, the commit that holds the piece).
	SHA string
	// Already means the piece's branch was part of the integration branch before this call.
	Already bool
	// Conflict means the merge conflicted; Files are the conflicting paths. The merge was aborted
	// and the worktree is clean.
	Conflict bool
	Files    []string
	// Reset describes what was found in the worktree before merging and discarded ("" when it was clean).
	Reset string
}

// Clean makes the integration worktree clean: an unfinished merge is aborted, and uncommitted
// changes and untracked files are discarded. It returns what it found ("" when clean), so the
// caller can log it. Nothing committed is touched.
func Clean(dir string) (string, error) {
	var found []string
	if _, err := os.Stat(gitDirFile(dir, "MERGE_HEAD")); err == nil {
		found = append(found, "an unfinished merge")
		_, _ = gitx.Run(dir, "merge", "--abort")
	}
	out, err := gitx.Run(dir, "status", "--porcelain")
	if err != nil {
		return "", err
	}
	if out != "" {
		found = append(found, fmt.Sprintf("%d uncommitted change(s)", len(strings.Split(out, "\n"))))
		if _, err := gitx.Run(dir, "reset", "--hard", "HEAD"); err != nil {
			return "", err
		}
		if _, err := gitx.Run(dir, "clean", "-fd"); err != nil {
			return "", err
		}
	}
	if out, err = gitx.Run(dir, "status", "--porcelain"); err != nil || out != "" {
		return strings.Join(found, ", "), fmt.Errorf("the integration worktree is not clean after a reset: %q %v", out, err)
	}
	return strings.Join(found, ", "), nil
}

func gitDirFile(dir, name string) string {
	out, err := gitx.Run(dir, "rev-parse", "--git-path", name)
	if err != nil {
		return filepath.Join(dir, ".git", name)
	}
	if filepath.IsAbs(out) {
		return out
	}
	return filepath.Join(dir, out)
}

// Merge merges the branch into the integration worktree dir with --no-ff. A branch already
// contained in the integration branch is not merged again. On a conflict the merge is aborted.
func Merge(dir, branch, message string) (Result, error) {
	var res Result
	reset, err := Clean(dir)
	res.Reset = reset
	if err != nil {
		return res, err
	}
	tip, err := gitx.Run(dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if err != nil || tip == "" {
		return res, fmt.Errorf("branch %s does not exist", branch)
	}
	if _, err := gitx.Run(dir, "merge-base", "--is-ancestor", tip, "HEAD"); err == nil {
		res.Already = true
		res.SHA = containing(dir, tip)
		return res, nil
	}
	_, mergeErr := gitx.Run(dir, "-c", "user.name=Guild", "-c", "user.email=guild@localhost", "merge", "--no-ff", "-m", message, tip)
	if mergeErr == nil {
		res.SHA, err = gitx.Head(dir)
		return res, err
	}
	files, _ := gitx.Run(dir, "diff", "--name-only", "--diff-filter=U")
	_, _ = gitx.Run(dir, "merge", "--abort")
	if _, cerr := Clean(dir); cerr != nil {
		return res, cerr
	}
	if strings.TrimSpace(files) == "" {
		return res, mergeErr // not a conflict: a real failure
	}
	res.Conflict = true
	res.Files = strings.Split(strings.TrimSpace(files), "\n")
	return res, nil
}

// containing is the merge commit that brought tip into HEAD, or HEAD when tip is HEAD's own
// history without a merge commit (a fast-forwarded or empty branch).
func containing(dir, tip string) string {
	if out, err := gitx.Run(dir, "rev-list", "--ancestry-path", "--merges", "--reverse", tip+"..HEAD"); err == nil && out != "" {
		return strings.Split(out, "\n")[0]
	}
	head, _ := gitx.Head(dir)
	return head
}

// Sync fetches origin and fast-forwards the integration branch, checked out in the worktree dir, to
// origin/<branch> when origin is ahead (commits pushed there by a Mend run or by hand). It returns the
// branch's commit afterwards. A branch already at or ahead of origin, or one origin does not have, is
// left as it is. A branch that diverged from origin is an error: nothing is reset or forced.
func Sync(dir, branch string) (string, error) {
	if err := gitx.FetchOrigin(dir); err != nil {
		return "", fmt.Errorf("fetching origin: %w", err)
	}
	remote := "refs/remotes/origin/" + branch
	if _, err := gitx.Run(dir, "rev-parse", "--verify", "--quiet", remote); err != nil {
		return gitx.Head(dir)
	}
	if _, err := gitx.Run(dir, "merge-base", "--is-ancestor", remote, "HEAD"); err == nil {
		return gitx.Head(dir)
	}
	if _, err := gitx.Run(dir, "merge-base", "--is-ancestor", "HEAD", remote); err != nil {
		return "", fmt.Errorf("%s has diverged from origin/%s: both have commits the other lacks, so it cannot be fast-forwarded", branch, branch)
	}
	if _, err := gitx.Run(dir, "merge", "--ff-only", "--quiet", remote); err != nil {
		return "", fmt.Errorf("fast-forwarding %s to origin/%s: %w", branch, branch, err)
	}
	return gitx.Head(dir)
}

// Tip is the commit the integration branch points at, or "" when it does not exist.
func Tip(repo, branch string) string { return gitx.BranchTip(repo, branch) }

// HasCommits reports whether branch has commits that base does not have.
func HasCommits(repo, branch, base string) bool {
	if gitx.BranchTip(repo, branch) == "" {
		return false
	}
	out, err := gitx.Run(repo, "rev-list", "--count", base+".."+branch)
	return err != nil || out != "0"
}

// Remove removes the integration worktree (forced: only the daemon ever wrote there). The branch
// is left alone.
func Remove(repo, dest string) error {
	if dest == "" {
		return nil
	}
	if _, err := os.Stat(dest); errors.Is(err, os.ErrNotExist) {
		return gitx.PruneWorktrees(repo)
	}
	return gitx.RemoveWorktree(repo, dest, true)
}
