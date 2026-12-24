package daemon

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/pyrun"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// checkTimeout is how long one rubric check may run.
const checkTimeout = 10 * time.Minute

// runRubricChecks runs the owner's rubric checks (Python scripts) on the branch or commit of t, in
// a throwaway detached checkout of t's project, each from the checkout's root, with the shared runner (pyrun); exit
// code 0 passes. A builder's uncommitted work is saved to its branch first, as a merge does. A check
// that cannot run (no python3, no checkout, a timeout) fails with the reason, never passes. The
// runner writes the scripts outside the checkout so they cannot dirty it, and the checkout is
// always removed.
func (s *Server) runRubricChecks(w store.Work, t work.ChecksTarget, checks []factory.RubricCheck) []factory.CheckResult {
	fail := func(why string) []factory.CheckResult {
		out := make([]factory.CheckResult, 0, len(checks))
		for _, c := range checks {
			rubric, _, _ := strings.Cut(c.Name, "/")
			out = append(out, factory.CheckResult{Rubric: rubric, Name: c.Name, Output: why})
		}
		return out
	}
	if t.Builder != "" {
		if _, err := (workAgents{m: s.sess, srv: s}).Salvage(t.Builder); err != nil {
			slog.Warn("work: saving a builder's uncommitted work before its checks", "work", w.ID, "err", err)
		}
	}
	proj, ok := w.RepoNamed(t.Repo)
	if !ok {
		return fail("the checks could not run: the work item does not change project " + t.Repo)
	}
	repo, err := s.repoPath(proj.Repo)
	if err != nil {
		return fail("the checks could not run: " + err.Error())
	}
	if t.Ref == "" {
		return fail("the checks could not run: nothing to check out")
	}
	if err := os.MkdirAll(paths.Worktrees(), 0o700); err != nil {
		return fail("the checks could not run: " + err.Error())
	}
	dir := filepath.Join(paths.Worktrees(), "checks-"+id.New())
	if _, err := gitx.Run(repo, "worktree", "add", "--detach", dir, t.Ref); err != nil {
		return fail("the checks could not run: checking out " + t.Ref + " failed: " + err.Error())
	}
	defer func() {
		if _, err := gitx.Run(repo, "worktree", "remove", "--force", dir); err != nil {
			_ = os.RemoveAll(dir)
			_, _ = gitx.Run(repo, "worktree", "prune")
		}
	}()
	env := pyrun.Env("GUILD_BRANCH="+t.Ref, "GUILD_BASE="+proj.Base)
	timeout := checkTimeout
	if s.checkTimeout > 0 {
		timeout = s.checkTimeout
	}
	out := make([]factory.CheckResult, 0, len(checks))
	for _, c := range checks {
		rubric, _, _ := strings.Cut(c.Name, "/")
		res := pyrun.Run(pyrun.Spec{Script: c.Script, Dir: dir, Env: env, Timeout: timeout})
		output := res.Failure()
		if res.OK() {
			output = res.Tail
		}
		out = append(out, factory.CheckResult{Rubric: rubric, Name: c.Name, Passed: res.OK(), Output: output})
	}
	return out
}
