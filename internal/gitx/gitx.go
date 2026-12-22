// Package gitx wraps the git commands guild needs.
package gitx

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// ErrBranchInUse means the branch is checked out in another worktree.
var ErrBranchInUse = errors.New("branch is already checked out")

// Run executes git in dir and trims the output.
func Run(dir string, args ...string) (string, error) {
	out, err := runRaw(dir, args...)
	return strings.TrimSpace(out), err
}

// runRaw keeps leading spaces, which porcelain status codes depend on.
func runRaw(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	out := strings.TrimRight(stdout.String(), "\n")
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = out
		}
		return out, fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
	}
	return out, nil
}

// IsRepo reports whether dir is inside a work tree.
func IsRepo(dir string) bool {
	_, err := Run(dir, "rev-parse", "--is-inside-work-tree")
	return err == nil
}

// Root returns the work tree root.
func Root(dir string) (string, error) {
	return Run(dir, "rev-parse", "--show-toplevel")
}

// OriginHead returns the branch origin/HEAD points at, or "" when unknown.
func OriginHead(dir string) string {
	ref, err := Run(dir, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(ref, "origin/")
}

// Subjects returns the commit subjects in base..HEAD, oldest first.
func Subjects(dir, base string) []string {
	out, err := Run(dir, "log", "--reverse", "--format=%s", base+"..HEAD")
	if err != nil || out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// LogEntry is one commit from git log.
type LogEntry struct {
	SHA     string
	Subject string
	Author  string
	At      time.Time
	// Size of the change, from --numstat. Binary files count as a file only.
	Additions, Deletions, Files int
}

// Log lists the commits on HEAD that are not on base, oldest first. It tries
// origin/<base> when base alone is not a ref, and returns nil when neither is.
func Log(dir, base string) []LogEntry {
	if base == "" {
		return nil
	}
	for _, ref := range []string{base, "origin/" + base} {
		out, err := Run(dir, "log", "--reverse", "--numstat", "--format=%x1e%H%x1f%an%x1f%ct%x1f%s", ref+"..HEAD")
		if err != nil {
			continue
		}
		var commits []LogEntry
		for _, rec := range strings.Split(out, "\x1e") {
			head, stats, _ := strings.Cut(rec, "\n")
			f := strings.SplitN(head, "\x1f", 4)
			if len(f) != 4 {
				continue
			}
			ts, _ := strconv.ParseInt(f[2], 10, 64)
			e := LogEntry{SHA: f[0], Author: f[1], At: time.Unix(ts, 0), Subject: f[3]}
			for _, line := range strings.Split(stats, "\n") {
				c := strings.SplitN(line, "\t", 3)
				if len(c) != 3 {
					continue
				}
				e.Files++
				if n, err := strconv.Atoi(c[0]); err == nil {
					e.Additions += n
				}
				if n, err := strconv.Atoi(c[1]); err == nil {
					e.Deletions += n
				}
			}
			commits = append(commits, e)
		}
		return commits
	}
	return nil
}

// DefaultBranch returns origin/HEAD when present, otherwise main or master.
func DefaultBranch(dir string) string {
	if b := OriginHead(dir); b != "" {
		return b
	}
	for _, b := range []string{"main", "master"} {
		if _, err := Run(dir, "rev-parse", "--verify", b); err == nil {
			return b
		}
	}
	if cur, err := Run(dir, "rev-parse", "--abbrev-ref", "HEAD"); err == nil {
		return cur
	}
	return "main"
}

// Branches lists local branch names.
func Branches(dir string) ([]string, error) {
	out, err := Run(dir, "for-each-ref", "--format=%(refname:short)", "refs/heads")
	if err != nil {
		return nil, err
	}
	if out == "" {
		return []string{}, nil
	}
	return strings.Split(out, "\n"), nil
}

// BranchesWithOrigin lists local branches plus branches that exist only on
// origin (as bare names, without "origin/").
func BranchesWithOrigin(dir string) ([]string, error) {
	list, err := Branches(dir)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	for _, b := range list {
		have[b] = true
	}
	out, err := Run(dir, "for-each-ref", "--format=%(refname:short)", "refs/remotes/origin")
	if err != nil || out == "" {
		return list, nil
	}
	for _, r := range strings.Split(out, "\n") {
		b := strings.TrimPrefix(r, "origin/")
		if b == "" || b == "HEAD" || b == "origin" || have[b] {
			continue
		}
		have[b] = true
		list = append(list, b)
	}
	return list, nil
}

// RemoteOrigin returns the origin URL as configured, or an empty string. url.<base>.insteadOf
// rewrites are not applied: this is the address the repo names, not where git fetches from.
func RemoteOrigin(dir string) string {
	out, err := Run(dir, "config", "--local", "--get", "remote.origin.url")
	if err != nil {
		return ""
	}
	return out
}

// Summary is a short git status for a session row.
type Summary struct {
	Branch  string `json:"branch"`
	Dirty   bool   `json:"dirty"`
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	Ahead   int    `json:"ahead"`
	Behind  int    `json:"behind"`
	Summary string `json:"summary"`
	Tone    string `json:"tone"`
	// Files is filled by Status but left out of session rows.
	Files []FileChange `json:"files,omitempty"`
}

// FileChange is one line of `git status --porcelain`.
type FileChange struct {
	Status string `json:"status"`
	Path   string `json:"path"`
}

// Equal compares summaries without the file list.
func (s Summary) Equal(o Summary) bool {
	return s.Branch == o.Branch && s.Dirty == o.Dirty && s.Added == o.Added && s.Deleted == o.Deleted &&
		s.Ahead == o.Ahead && s.Behind == o.Behind && s.Summary == o.Summary && s.Tone == o.Tone
}

// Status summarizes the work tree.
func Status(dir string) (Summary, error) {
	var s Summary
	branch, err := Run(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return s, err
	}
	s.Branch = branch
	porc, err := runRaw(dir, "status", "--porcelain")
	if err != nil {
		return s, err
	}
	for _, line := range strings.Split(porc, "\n") {
		if len(line) < 4 {
			continue
		}
		code, path := line[:2], line[3:]
		s.Dirty = true
		if strings.Contains(code, "D") {
			s.Deleted++
		} else {
			s.Added++
		}
		s.Files = append(s.Files, FileChange{Status: strings.TrimSpace(code), Path: path})
	}
	if counts, err := Run(dir, "rev-list", "--left-right", "--count", "@{upstream}...HEAD"); err == nil {
		fields := strings.Fields(counts)
		if len(fields) == 2 {
			s.Behind, _ = strconv.Atoi(fields[0])
			s.Ahead, _ = strconv.Atoi(fields[1])
		}
	}
	switch {
	case s.Dirty:
		s.Summary = fmt.Sprintf("%s, %d changed", s.Branch, s.Added+s.Deleted)
		s.Tone = "warning"
	case s.Ahead > 0:
		s.Summary = fmt.Sprintf("%s, %d to push", s.Branch, s.Ahead)
		s.Tone = "accent"
	default:
		s.Summary = s.Branch
		s.Tone = "muted"
	}
	return s, nil
}

// Diff returns a unified diff of tracked and unstaged changes, truncated.
func Diff(dir string, max int) (string, error) {
	out, err := Run(dir, "diff", "HEAD")
	if err != nil {
		out, err = Run(dir, "diff")
		if err != nil {
			return "", err
		}
	}
	if max > 0 && len(out) > max {
		out = out[:max] + "\n…\n"
	}
	return out, nil
}

// WorktreePath returns the directory where branch is checked out, if any.
func WorktreePath(dir, branch string) (string, error) {
	out, err := Run(dir, "worktree", "list", "--porcelain")
	if err != nil {
		return "", err
	}
	var path, headBranch string
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(line, "worktree "):
			path = strings.TrimPrefix(line, "worktree ")
			headBranch = ""
		case strings.HasPrefix(line, "branch "):
			headBranch = strings.TrimPrefix(line, "branch refs/heads/")
			if headBranch == branch {
				return path, nil
			}
		}
	}
	return "", nil
}

// FetchOrigin updates the origin remote-tracking branches. It is best effort:
// offline, no origin or a slow remote just leave the refs as they were.
func FetchOrigin(repo string) error {
	if _, err := Run(repo, "remote", "get-url", "origin"); err != nil {
		return err
	}
	cmd := exec.Command("git", "fetch", "--quiet", "--prune", "origin")
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0")
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(fetchTimeout):
		_ = cmd.Process.Kill()
		<-done
		return fmt.Errorf("git fetch origin: timed out after %s", fetchTimeout)
	}
}

const fetchTimeout = 20 * time.Second

// UpdateLocalBase fast-forwards the local branch base to origin/base. It never
// rewrites history or touches a dirty tree: a diverged base, or one checked out
// with uncommitted changes, is left alone.
func UpdateLocalBase(repo, base string) error {
	remote := "refs/remotes/origin/" + base
	if _, err := Run(repo, "rev-parse", "--verify", "--quiet", remote); err != nil {
		return err
	}
	if cur, err := Run(repo, "symbolic-ref", "--short", "-q", "HEAD"); err == nil && cur == base {
		if out, _ := Run(repo, "status", "--porcelain", "--untracked-files=no"); out != "" {
			return fmt.Errorf("%s has uncommitted changes", base)
		}
		_, err := Run(repo, "merge", "--ff-only", "--quiet", remote)
		return err
	}
	if _, err := Run(repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+base); err != nil {
		return err
	}
	if _, err := Run(repo, "merge-base", "--is-ancestor", "refs/heads/"+base, remote); err != nil {
		return fmt.Errorf("%s has diverged from origin", base)
	}
	// Not checked out here; another worktree may have it, which update-ref would corrupt.
	if path, _ := WorktreePath(repo, base); path != "" {
		return fmt.Errorf("%s is checked out at %s", base, path)
	}
	_, err := Run(repo, "update-ref", "refs/heads/"+base, remote)
	return err
}

// FreshBase returns origin/<base> when that ref exists and is at or ahead of the
// local base (so no local-only commits are skipped); otherwise it returns base.
func FreshBase(repo, base string) string {
	remote := "origin/" + base
	if _, err := Run(repo, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote); err != nil {
		return base
	}
	if _, err := Run(repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+base); err != nil {
		return remote
	}
	if _, err := Run(repo, "merge-base", "--is-ancestor", "refs/heads/"+base, "refs/remotes/"+remote); err != nil {
		return base
	}
	return remote
}

// AddWorktree creates a worktree. When create is true, branch is created from base.
func AddWorktree(repo, dest, branch, base string, create bool) error {
	if existing, err := WorktreePath(repo, branch); err == nil && existing != "" {
		return fmt.Errorf("%w: %s is checked out at %s", ErrBranchInUse, branch, existing)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	if create {
		_, err := Run(repo, "worktree", "add", "-b", branch, dest, base)
		return err
	}
	_, err := Run(repo, "worktree", "add", dest, branch)
	return err
}

// RemoveWorktree deletes a worktree. force uses --force.
func RemoveWorktree(repo, dest string, force bool) error {
	args := []string{"worktree", "remove"}
	if force {
		args = append(args, "--force")
	}
	args = append(args, dest)
	_, err := Run(repo, args...)
	return err
}

// PruneWorktrees runs git worktree prune.
func PruneWorktrees(repo string) error {
	_, err := Run(repo, "worktree", "prune")
	return err
}

// ListWorktrees returns worktree directories.
func ListWorktrees(repo string) ([]string, error) {
	out, err := Run(repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "worktree ") {
			paths = append(paths, strings.TrimPrefix(line, "worktree "))
		}
	}
	return paths, nil
}

// Commit stages everything and commits. An empty tree returns an error.
func Commit(dir, message string) error {
	if _, err := Run(dir, "add", "-A"); err != nil {
		return err
	}
	_, err := Run(dir, "commit", "-m", message)
	return err
}

// Push pushes the current branch, setting upstream when needed.
func Push(dir, branch string) error {
	_, err := Run(dir, "push", "-u", "origin", branch)
	return err
}

// CopyIgnored copies files from src that match gitignore and the user's globs,
// skipping heavy directories. Missing sources are ignored.
func CopyIgnored(src, dst string, globs []string) error {
	if len(globs) == 0 {
		return nil
	}
	return filepath.WalkDir(src, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		base := d.Name()
		if base == ".git" || base == "node_modules" || base == "vendor" || base == "dist" || base == "target" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if path == src {
			return nil
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return nil
		}
		if !matchAny(rel, base, globs) {
			return nil
		}
		ignored, err := Run(src, "check-ignore", rel)
		if err != nil || ignored == "" {
			return nil
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil || info.Size() > 2<<20 {
			return nil
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		return os.WriteFile(target, b, 0o644)
	})
}

func matchAny(rel, base string, globs []string) bool {
	for _, g := range globs {
		if ok, _ := filepath.Match(g, base); ok {
			return true
		}
		if ok, _ := filepath.Match(g, rel); ok {
			return true
		}
	}
	return false
}

// ShortID is a short random hex suffix, so a session name can be reused without its
// branch or worktree colliding with an earlier one.
func ShortID() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// Slug makes a branch-safe fragment from a session name.
func Slug(name string) string {
	var b strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(name) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return "session"
	}
	if len(s) > 40 {
		s = s[:40]
	}
	return s
}

// LastCommit returns the short hash and subject of HEAD in dir, or empty strings
// when dir is not a repository or has no commits.
func LastCommit(dir string) (sha, subject string) {
	out, err := Run(dir, "log", "-1", "--format=%h%x00%s")
	if err != nil {
		return "", ""
	}
	sha, subject, _ = strings.Cut(out, "\x00")
	return sha, subject
}

// DeleteBranch force-deletes a local branch. A squash merge leaves the branch
// "unmerged" as far as git can tell, so the safe -d would refuse.
func DeleteBranch(repo, branch string) error {
	_, err := Run(repo, "branch", "-D", branch)
	return err
}

// BranchTip returns the commit a local branch points at, or "" when it is gone.
func BranchTip(repo, branch string) string {
	out, err := Run(repo, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	if err != nil {
		return ""
	}
	return out
}
