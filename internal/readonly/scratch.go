package readonly

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/nickreck/aimessage/internal/gitx"
	"github.com/nickreck/aimessage/internal/paths"
)

// ScratchPrefix starts the folder name of a read-only session's scratch worktree.
const ScratchPrefix = ".ro-"

// ScratchPath is where a read-only session's scratch worktree lives:
// <worktrees>/<repo>/.ro-<session id>.
func ScratchPath(repoName, sessionID string) string {
	return filepath.Join(paths.Worktrees(), gitx.Slug(repoName), ScratchPrefix+sessionID)
}

// IsScratch reports whether dir is a scratch worktree folder aimessage made: under the worktrees
// folder, named .ro-<id>. Anything else is never reset or force-removed.
func IsScratch(dir string) bool {
	if dir == "" || !strings.HasPrefix(filepath.Base(dir), ScratchPrefix) {
		return false
	}
	root := realPath(paths.Worktrees()) + string(filepath.Separator)
	return strings.HasPrefix(realPath(dir)+string(filepath.Separator), root)
}

func realPath(p string) string {
	// Resolve the nearest folder that exists and put the rest back: the path may not exist yet.
	rest := ""
	for cur := filepath.Clean(p); ; {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// CreateScratch makes the scratch worktree for a session: a detached HEAD at ref, no branch.
func CreateScratch(repoPath, dest, ref string) error {
	if !IsScratch(dest) {
		return fmt.Errorf("%s is not a scratch worktree path", dest)
	}
	_ = gitx.PruneWorktrees(repoPath)
	return gitx.AddDetachedWorktree(repoPath, dest, ref)
}

// RemoveScratch deletes a scratch worktree, build output and all. It refuses any other folder.
func RemoveScratch(repoPath, dest string) error {
	if !IsScratch(dest) {
		return fmt.Errorf("%s is not a scratch worktree", dest)
	}
	return gitx.RemoveScratchWorktree(repoPath, dest)
}

// Baseline is what a read-only session's tree looked like when it started: the commit HEAD pointed at
// and the tracked files that already differed from it.
type Baseline struct {
	Head    string   `json:"head"`
	Changes []string `json:"changes"`
}

// BaselinePath is the file holding a session's baseline.
func BaselinePath(sessionID string) string {
	return filepath.Join(paths.StateDir(), "readonly-"+filepath.Base(sessionID)+".json")
}

// TakeBaseline records HEAD and the tracked changes of dir.
func TakeBaseline(dir string) (Baseline, error) {
	head, err := gitx.Head(dir)
	if err != nil {
		return Baseline{}, err
	}
	changes, err := gitx.TrackedChanges(dir)
	if err != nil {
		return Baseline{}, err
	}
	return Baseline{Head: head, Changes: changes}, nil
}

// SaveBaseline writes a session's baseline.
func SaveBaseline(sessionID string, b Baseline) error {
	raw, err := json.Marshal(b)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(BaselinePath(sessionID)), 0o700); err != nil {
		return err
	}
	return os.WriteFile(BaselinePath(sessionID), raw, 0o600)
}

// LoadBaseline reads a session's baseline; ok is false when none was saved.
func LoadBaseline(sessionID string) (b Baseline, ok bool) {
	raw, err := os.ReadFile(BaselinePath(sessionID))
	if err != nil || json.Unmarshal(raw, &b) != nil || b.Head == "" {
		return Baseline{}, false
	}
	return b, true
}

// RemoveBaseline deletes a session's baseline file.
func RemoveBaseline(sessionID string) { _ = os.Remove(BaselinePath(sessionID)) }

// Violation compares dir with its baseline and describes what a read-only session changed: a moved
// HEAD, or tracked files that differ from how they started. "" means the tree is as it was.
func Violation(dir string, b Baseline) (string, error) {
	head, err := gitx.Head(dir)
	if err != nil {
		return "", err
	}
	changes, err := gitx.TrackedChanges(dir)
	if err != nil {
		return "", err
	}
	var parts []string
	if head != b.Head {
		parts = append(parts, fmt.Sprintf("HEAD moved from %s to %s", short(b.Head), short(head)))
	}
	was := map[string]bool{}
	for _, c := range b.Changes {
		was[c] = true
	}
	var files []string
	for _, c := range changes {
		if !was[c] {
			files = append(files, strings.TrimSpace(c))
		}
	}
	if len(files) > 0 {
		if len(files) > 5 {
			files = append(files[:5], fmt.Sprintf("and %d more", len(files)-5))
		}
		parts = append(parts, "tracked files changed: "+strings.Join(files, ", "))
	}
	return strings.Join(parts, "; "), nil
}

func short(sha string) string {
	if len(sha) > 8 {
		return sha[:8]
	}
	return sha
}

// Reset undoes a violation in a scratch worktree: tracked files and HEAD go back to the baseline and
// untracked files are removed. It refuses a folder that is not a scratch worktree.
func Reset(dir string, b Baseline) error {
	if !IsScratch(dir) {
		return fmt.Errorf("%s is not a scratch worktree; refusing to reset it", dir)
	}
	return gitx.ResetScratch(dir, b.Head)
}
