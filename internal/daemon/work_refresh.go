package daemon

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/readonly"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// refreshWorkspace is the daemon side of the manager's refresh_workspace tool: it checks the
// worker's branch tip (or ref) out into the manager's scratch tree of the work item's project
// number project (0 the main one), detached, after forcing the tree clean, then takes a new
// tripwire baseline so the checkout is not reported as a violation. The agent never runs the git
// commands. It refuses while the tripwire sees an unreported change.
func (s *Server) refreshWorkspace(w store.Work, project int, ref string) (work.RefreshResult, error) {
	mgr, err := s.store.GetSession(w.ManagerSession)
	if err != nil {
		return work.RefreshResult{}, err
	}
	trees := sessions.Trees(mgr)
	if project >= len(trees) {
		return work.RefreshResult{}, fmt.Errorf("the manager has no scratch tree in %s", w.Repos()[project].Repo)
	}
	return s.refreshTree(mgr, project, "the manager", ref, func() (string, error) {
		if w.IntegrationBranch != "" { // built by pieces: the integrated result is what the planner verifies
			if sha := gitx.BranchTip(trees[project].RepoPath, w.IntegrationBranch); sha != "" {
				return sha, nil
			}
			return "", errors.New("the integration branch does not exist yet")
		}
		if project > 0 {
			return "", errors.New("there is no branch in that project yet: pass ref")
		}
		wk, err := s.store.GetSession(w.WorkerSession)
		if err != nil {
			return "", errors.New("there is no worker branch yet: pass ref")
		}
		if sha := gitx.BranchTip(wk.RepoPath, wk.Branch); sha != "" {
			return sha, nil
		}
		return gitx.Head(wk.Worktree)
	})
}

// refreshSession checks ref out into a read-only session's main scratch tree (the manager's or a
// reviewer's). tip is what an empty ref means.
func (s *Server) refreshSession(sess store.Session, who, ref string, tip func() (string, error)) (work.RefreshResult, error) {
	return s.refreshTree(sess, 0, who, ref, tip)
}

// refreshTree checks ref out into the scratch tree of a read-only session's project number tree
// (0 its main one), under the tripwire's tree lock so it does not look while HEAD is moving. tip
// is what an empty ref means.
func (s *Server) refreshTree(sess store.Session, tree int, who, ref string, tip func() (string, error)) (work.RefreshResult, error) {
	t := sessions.Trees(sess)[tree]
	dir := t.Worktree
	if tree == 0 {
		dir = sessions.Workdir(sess)
	}
	if !sessions.ScratchTree(sess, t) || dir == "" {
		return work.RefreshResult{}, fmt.Errorf("%s has no scratch tree to refresh", who)
	}
	if s.tw != nil {
		defer s.tw.lockTree(sess.ID)() // the tripwire must not look while HEAD is moving
	}
	return refreshScratch(dir, readonly.TreeKey(sess.ID, tree), ref, tip)
}

// refreshScratch does the git work of a refresh in the scratch tree dir, whose tripwire baseline
// is saved under key (a readonly.TreeKey).
func refreshScratch(dir, key, ref string, workerTip func() (string, error)) (work.RefreshResult, error) {
	if base, ok := readonly.LoadBaseline(key); ok {
		if what, err := readonly.Violation(dir, base); err != nil {
			return work.RefreshResult{}, err
		} else if what != "" {
			return work.RefreshResult{}, fmt.Errorf("the scratch tree has an unreported change (%s): the tripwire resets it and tells the owner first; refresh after that", what)
		}
	}
	var sha string
	if ref == "" {
		tip, err := workerTip()
		if err != nil {
			return work.RefreshResult{}, err
		}
		sha = tip
	} else {
		if strings.HasPrefix(ref, "-") {
			return work.RefreshResult{}, fmt.Errorf("%q is not a commit or branch", ref)
		}
		out, err := gitx.Run(dir, "rev-parse", "--verify", "--end-of-options", ref+"^{commit}")
		if err != nil {
			return work.RefreshResult{}, fmt.Errorf("%q is not a commit or branch of this repository", ref)
		}
		sha = out
	}
	if err := gitx.ResetScratch(dir, sha); err != nil { // forced clean, detached
		return work.RefreshResult{}, err
	}
	b, err := readonly.TakeBaseline(dir)
	if err != nil {
		return work.RefreshResult{}, err
	}
	if err := readonly.SaveBaseline(key, b); err != nil {
		return work.RefreshResult{}, err
	}
	return work.RefreshResult{SHA: sha, Ref: ref, Path: dir}, nil
}
