package sessions

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/readonly"
	"github.com/nickreck/guild/internal/store"
)

// RepoRef is one more project a session works in: the repository, named as CreateRequest.Repo is,
// and the base branch there (empty for that repository's default branch).
type RepoRef struct {
	Repo string `json:"repo"`
	Base string `json:"base,omitempty"`
}

// treePlan is one folder Create makes for a session in one repository.
type treePlan struct {
	repo config.Repo
	// base is the base branch as asked; empty for the repository's default branch.
	base string
	// branch and worktree name the branch and the folder of a writable session. A plan without
	// a worktree is a read-only scratch.
	branch, worktree string
	// create makes branch new from base.
	create bool
}

// madeTree is a folder Create made, and whether it made the branch too, so a failed launch can
// take both away again.
type madeTree struct {
	store.SessionWorktree
	newBranch bool
}

// Trees are a session's folders: its primary project first, then each extra one in the order
// they were picked.
func Trees(rec store.Session) []store.SessionWorktree {
	primary := store.SessionWorktree{Repo: rec.Repo, RepoPath: rec.RepoPath, Branch: rec.Branch, BaseBranch: rec.BaseBranch, Worktree: rec.Worktree}
	return append([]store.SessionWorktree{primary}, rec.ExtraWorktrees...)
}

// ScratchTree reports whether one of a read-only session's folders is a scratch worktree guild
// made: no branch, and a folder under guild's worktrees named for scratch use.
func ScratchTree(rec store.Session, tree store.SessionWorktree) bool {
	return rec.Policy == PolicyReadOnly && tree.Branch == "" && readonly.IsScratch(tree.Worktree)
}

// checkExtraRequest refuses extra projects on a request that cannot have them.
func checkExtraRequest(req CreateRequest, tool string) error {
	if len(req.ExtraRepos) == 0 {
		return nil
	}
	switch {
	case req.NoRepo:
		return errors.New("a session without a project cannot work in more projects")
	case req.NoWorktree:
		return errors.New("a session in several projects needs a worktree in each, so it cannot start without one")
	case tool != agents.Claude:
		return errors.New("several projects need Claude: other agents cannot work in more than one folder")
	}
	return nil
}

// extraPlans resolves the extra projects of a request, refusing an unknown one, one named twice,
// the primary named again, and two projects of the same name, whose folders would be the same.
// The plans carry no branch yet.
func (m *Manager) extraPlans(cfg config.Config, primary config.Repo, refs []RepoRef) ([]treePlan, error) {
	seen := map[string]bool{filepath.Clean(primary.Path): true}
	names := map[string]bool{gitx.Slug(primary.Name): true}
	plans := make([]treePlan, 0, len(refs))
	for _, ref := range refs {
		if ref.Repo == "" {
			return nil, errors.New("name each extra project")
		}
		repo, err := m.lookupRepo(cfg, ref.Repo)
		if err != nil {
			return nil, err
		}
		key := filepath.Clean(repo.Path)
		if key == filepath.Clean(primary.Path) {
			return nil, fmt.Errorf("%s is already the session's main project", repo.Name)
		}
		if seen[key] {
			return nil, fmt.Errorf("%s is listed twice", repo.Name)
		}
		if names[gitx.Slug(repo.Name)] {
			return nil, fmt.Errorf("two of the projects are called %s; give one another name in the project list", repo.Name)
		}
		seen[key], names[gitx.Slug(repo.Name)] = true, true
		plans = append(plans, treePlan{repo: repo, base: ref.Base})
	}
	return plans, nil
}

// onBranch gives every extra plan the primary's branch, in its own folder, and returns a conflict
// for each repository where that branch cannot be checked out. createPrimary says whether the
// primary makes the branch new; an extra also makes it new where it does not exist yet, except
// for a read-only session, which never creates branches.
func onBranch(plans []treePlan, branch string, createPrimary, readOnly bool) []string {
	var conflicts []string
	for i := range plans {
		p := &plans[i]
		p.branch = branch
		p.worktree = worktreeFor(p.repo.Name, branch)
		exists := gitx.BranchTip(p.repo.Path, branch) != ""
		p.create = createPrimary || !exists
		switch {
		case p.create && exists:
			conflicts = append(conflicts, fmt.Sprintf("%s already exists in %s", branch, p.repo.Name))
		case p.create && readOnly:
			conflicts = append(conflicts, fmt.Sprintf("%s does not exist in %s, and a read-only session does not create branches", branch, p.repo.Name))
		}
		if existing, err := gitx.WorktreePath(p.repo.Path, branch); err == nil && existing != "" {
			conflicts = append(conflicts, fmt.Sprintf("%s is already checked out at %s", branch, existing))
		}
	}
	return conflicts
}

// makeTrees makes every planned folder in order. When one fails, the ones made before it are
// removed again and nothing is returned.
func makeTrees(cfg config.Config, sessID string, plans []treePlan) ([]madeTree, error) {
	made := make([]madeTree, 0, len(plans))
	for _, p := range plans {
		t, err := makeTree(cfg, sessID, p)
		if err != nil {
			removeTrees(made)
			return nil, fmt.Errorf("preparing the folder in %s: %w", p.repo.Name, err)
		}
		made = append(made, t)
	}
	return made, nil
}

// makeTree makes one folder: a scratch worktree at a fresh copy of the base for a read-only plan,
// otherwise a worktree on the plan's branch, which a new branch starts from current code.
func makeTree(cfg config.Config, sessID string, p treePlan) (madeTree, error) {
	base := p.base
	if base == "" {
		base = gitx.DefaultBranch(p.repo.Path)
	}
	t := madeTree{SessionWorktree: store.SessionWorktree{Repo: p.repo.Name, RepoPath: p.repo.Path, BaseBranch: base}}
	if p.worktree == "" {
		from := base
		if gitx.FetchOrigin(p.repo.Path) == nil {
			from = gitx.FreshBase(p.repo.Path, base)
		}
		dest := readonly.ScratchPath(p.repo.Name, sessID)
		if err := readonly.CreateScratch(p.repo.Path, dest, from); err != nil {
			return t, err
		}
		t.Worktree = dest
		return t, nil
	}
	from := base
	if p.create {
		if gitx.FetchOrigin(p.repo.Path) == nil {
			_ = gitx.UpdateLocalBase(p.repo.Path, base)
		}
		from = gitx.FreshBase(p.repo.Path, base) // also covers a base that exists only on origin
	}
	existed := gitx.BranchTip(p.repo.Path, p.branch) != ""
	if err := gitx.AddWorktree(p.repo.Path, p.worktree, p.branch, from, p.create); err != nil {
		if p.create && !existed && gitx.BranchTip(p.repo.Path, p.branch) != "" {
			// git makes the branch before the folder, so a folder that failed can leave it behind.
			if derr := gitx.DeleteBranch(p.repo.Path, p.branch); derr != nil {
				slog.Warn("could not delete the branch of a folder that failed", "repo", p.repo.Path, "branch", p.branch, "err", derr)
			}
		}
		return t, err
	}
	_ = gitx.CopyIgnored(p.repo.Path, p.worktree, cfg.WorktreeCopy)
	t.Branch, t.Worktree, t.newBranch = p.branch, p.worktree, p.create
	return t, nil
}

// removeTrees removes folders Create made, and the branches it made with them.
func removeTrees(made []madeTree) {
	for _, t := range made {
		if err := gitx.RemoveWorktree(t.RepoPath, t.Worktree, true); err != nil {
			slog.Warn("could not remove a folder of a session that did not start", "worktree", t.Worktree, "err", err)
		}
		if !t.newBranch {
			continue
		}
		if err := gitx.DeleteBranch(t.RepoPath, t.Branch); err != nil {
			slog.Warn("could not delete a branch of a session that did not start", "repo", t.RepoPath, "branch", t.Branch, "err", err)
		}
	}
}

// worktreeFor is the folder of a session's worktree on branch in the named repository.
func worktreeFor(repoName, branch string) string {
	return filepath.Join(paths.Worktrees(), gitx.Slug(repoName), gitx.Slug(branch))
}

// ExtraDirs are the folders of a session's extra projects, which the agent is given besides its
// working folder.
func ExtraDirs(rec store.Session) []string {
	dirs := make([]string, 0, len(rec.ExtraWorktrees))
	for _, t := range rec.ExtraWorktrees {
		if t.Worktree != "" {
			dirs = append(dirs, t.Worktree)
		}
	}
	return dirs
}

// ensureWorktrees brings back each writable worktree of trees that is gone (a closed session's
// worktrees are removed), from its branch. A builder whose branch is gone is refused: starting it
// again on a new empty branch would throw its work away without a word.
func ensureWorktrees(rec store.Session, trees []store.SessionWorktree) error {
	for _, t := range trees {
		if t.Worktree == "" || t.RepoPath == "" || t.Branch == "" {
			continue
		}
		if _, err := os.Stat(t.Worktree); err == nil {
			continue
		}
		create := gitx.BranchTip(t.RepoPath, t.Branch) == ""
		if create && rec.Role == RoleWorker && rec.WorkID != "" {
			return fmt.Errorf("the branch %s of this builder no longer exists, so its work cannot be brought back", t.Branch)
		}
		from := t.BaseBranch
		if create {
			from = gitx.FreshBase(t.RepoPath, from)
		}
		_ = gitx.PruneWorktrees(t.RepoPath)
		if err := gitx.AddWorktree(t.RepoPath, t.Worktree, t.Branch, from, create); err != nil {
			return err
		}
	}
	return nil
}

// ensureScratch brings back each scratch worktree of a read-only session that is gone (closed and
// cleaned up, or deleted by hand), at a fresh copy of its base, and takes a new baseline of it.
func ensureScratch(rec store.Session) error {
	for i, t := range Trees(rec) {
		if !ScratchTree(rec, t) || t.RepoPath == "" {
			continue
		}
		if _, err := os.Stat(t.Worktree); err == nil {
			continue
		}
		base := t.BaseBranch
		if base == "" {
			base = gitx.DefaultBranch(t.RepoPath)
		}
		_ = gitx.FetchOrigin(t.RepoPath)
		base = gitx.FreshBase(t.RepoPath, base)
		if err := readonly.CreateScratch(t.RepoPath, t.Worktree, base); err != nil {
			return err
		}
		recordBaseline(readonly.TreeKey(rec.ID, i), t.Worktree)
	}
	return nil
}

// recordBaselines saves what each folder of a read-only session looks like before it runs, for
// the tripwire. The primary folder is its working folder (Workdir).
func recordBaselines(rec store.Session) {
	for i, t := range Trees(rec) {
		dir := t.Worktree
		if i == 0 {
			dir = Workdir(rec)
		}
		recordBaseline(readonly.TreeKey(rec.ID, i), dir)
	}
}

// recordBaseline saves the baseline of one folder under key. A folder that is not a git work
// tree has nothing to compare.
func recordBaseline(key, dir string) {
	if dir == "" || !gitx.IsRepo(dir) {
		return
	}
	b, err := readonly.TakeBaseline(dir)
	if err != nil {
		slog.Warn("no tripwire baseline: the folder could not be read", "folder", dir, "err", err)
		return
	}
	if err := readonly.SaveBaseline(key, b); err != nil {
		slog.Warn("no tripwire baseline: it could not be saved", "folder", dir, "err", err)
	}
}

// removeScratches removes every scratch worktree of a read-only session and its baselines.
func removeScratches(rec store.Session) {
	for _, t := range Trees(rec) {
		if !ScratchTree(rec, t) || t.RepoPath == "" {
			continue
		}
		if err := readonly.RemoveScratch(t.RepoPath, t.Worktree); err != nil {
			slog.Warn("could not remove a scratch worktree of a removed session", "worktree", t.Worktree, "err", err)
		}
	}
	readonly.RemoveBaseline(rec.ID)
}
