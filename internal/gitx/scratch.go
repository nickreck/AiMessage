package gitx

import (
	"os"
	"path/filepath"
	"strings"
)

// AddDetachedWorktree creates a worktree at dest with a detached HEAD at ref. No branch is made,
// so nothing the worktree does can move a branch. Read-only sessions work in one.
func AddDetachedWorktree(repo, dest, ref string) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	_, err := Run(repo, "worktree", "add", "--detach", dest, ref)
	return err
}

// RemoveScratchWorktree deletes a scratch worktree and everything in it (build output included),
// even when it has changes, and forgets it. It tolerates a worktree that is already gone.
func RemoveScratchWorktree(repo, dest string) error {
	if _, err := os.Stat(dest); err != nil {
		return PruneWorktrees(repo)
	}
	if err := RemoveWorktree(repo, dest, true); err != nil {
		// A build can leave read-only files (Go's module cache style) that git cannot delete.
		_ = filepath.WalkDir(dest, func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				_ = os.Chmod(p, 0o755)
			}
			return nil
		})
		if rmErr := os.RemoveAll(dest); rmErr != nil {
			return err
		}
	}
	return PruneWorktrees(repo)
}

// GitDirs returns the absolute git directory of the work tree in dir and the common git
// directory it shares with other worktrees (the same path in a plain checkout). Each is given
// as git prints it and, when that differs, with symbolic links resolved, so a sandbox rule
// matches whichever spelling a process uses.
func GitDirs(dir string) (common, gitDir []string, err error) {
	out, err := Run(dir, "rev-parse", "--git-common-dir", "--git-dir")
	if err != nil {
		return nil, nil, err
	}
	lines := strings.Split(out, "\n")
	if len(lines) < 2 {
		return nil, nil, os.ErrInvalid
	}
	spell := func(p string) []string {
		p = strings.TrimSpace(p)
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		out := []string{filepath.Clean(p)}
		if real, err := filepath.EvalSymlinks(p); err == nil && real != out[0] {
			out = append(out, real)
		}
		return out
	}
	return spell(lines[0]), spell(lines[1]), nil
}

// Head returns the commit HEAD points at.
func Head(dir string) (string, error) {
	return Run(dir, "rev-parse", "HEAD")
}

// TrackedChanges lists the tracked files that differ from HEAD, staged or not, as porcelain
// lines. Untracked and ignored files (build output) are not included.
func TrackedChanges(dir string) ([]string, error) {
	out, err := runRaw(dir, "status", "--porcelain", "--untracked-files=no")
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, l)
		}
	}
	return lines, nil
}

// ResetScratch puts a scratch worktree back to commit head: tracked files restored, HEAD moved
// back, and untracked files removed. It is only for worktrees aimessage created for a read-only
// session; it discards everything in dir that is not committed at head.
func ResetScratch(dir, head string) error {
	if _, err := Run(dir, "reset", "--hard", head); err != nil {
		return err
	}
	if _, err := Run(dir, "checkout", "--detach", head); err != nil {
		return err
	}
	_, err := Run(dir, "clean", "-fd")
	return err
}
