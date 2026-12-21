package daemon

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/procgroup"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// checkTimeout is how long one rubric check may run.
const checkTimeout = 10 * time.Minute

// checkOutputBytes is how much of the end of a check's output is kept.
const checkOutputBytes = 4 << 10

// runRubricChecks runs the owner's rubric checks (Python scripts) on the branch or commit of t, in
// a throwaway detached checkout, each from the checkout's root; exit code 0 passes. A builder's
// uncommitted work is saved to its branch first, as a merge does. A check that cannot run (no
// python3, no checkout, a timeout) fails with the reason, never passes. The scripts are written
// outside the checkout so they cannot dirty it, and the checkout is always removed.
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
	repo, err := s.workRepoPath(w)
	if err != nil {
		return fail("the checks could not run: " + err.Error())
	}
	if t.Ref == "" {
		return fail("the checks could not run: nothing to check out")
	}
	tmp, err := os.MkdirTemp("", "guild-checks-")
	if err != nil {
		return fail("the checks could not run: " + err.Error())
	}
	defer os.RemoveAll(tmp)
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
	env := checkEnv(t.Ref, w.Base)
	timeout := checkTimeout
	if s.checkTimeout > 0 {
		timeout = s.checkTimeout
	}
	var out []factory.CheckResult
	for i, c := range checks {
		rubric, _, _ := strings.Cut(c.Name, "/")
		script := filepath.Join(tmp, fmt.Sprintf("check-%d.py", i))
		if err := os.WriteFile(script, []byte(c.Script), 0o600); err != nil {
			out = append(out, factory.CheckResult{Rubric: rubric, Name: c.Name, Output: "the check could not be written: " + err.Error()})
			continue
		}
		passed, output := runCheck(dir, script, env, timeout)
		out = append(out, factory.CheckResult{Rubric: rubric, Name: c.Name, Passed: passed, Output: output})
	}
	return out
}

// checkEnv is the environment of a check: the daemon's, without Guild's own variables, plus
// the branch and base the check is about.
func checkEnv(ref, base string) []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GUILD_") {
			env = append(env, e)
		}
	}
	return append(env, "GUILD_BRANCH="+ref, "GUILD_BASE="+base, "PYTHONDONTWRITEBYTECODE=1")
}

// findPython finds a Python 3 interpreter. Windows usually names it python (or
// the py launcher) rather than python3, and its python3 may be the Store stub.
func findPython() (string, error) {
	names := []string{"python3"}
	if runtime.GOOS == "windows" {
		names = []string{"python", "py", "python3"}
	}
	var err error
	for _, n := range names {
		var p string
		if p, err = exec.LookPath(n); err == nil {
			return p, nil
		}
	}
	return "", err
}

// runCheck runs one script with python3 in dir and returns whether it exited 0 and the end of its
// output.
func runCheck(dir, script string, env []string, timeout time.Duration) (bool, string) {
	py, err := findPython()
	if err != nil {
		return false, "python3 was not found on this computer, so the check could not run"
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, py, script)
	cmd.Dir, cmd.Env = dir, env
	tail := &tailWriter{max: checkOutputBytes}
	cmd.Stdout, cmd.Stderr = tail, tail
	// Stop the whole process group on timeout: a script's own children would otherwise keep the pipe
	// open, so every timed-out check waited out WaitDelay and left them running.
	procgroup.New(cmd)
	cmd.Cancel = func() error { return procgroup.KillGroup(cmd.Process) }
	cmd.WaitDelay = 5 * time.Second // a child that escaped the group must not hold the check forever
	err = cmd.Run()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return false, fmt.Sprintf("the check was stopped after %s\n%s", timeout, tail.String())
	case err == nil:
		return true, tail.String()
	default:
		return false, strings.TrimSpace(tail.String() + "\n" + err.Error())
	}
}

// tailWriter keeps the last max bytes written to it.
type tailWriter struct {
	mu  sync.Mutex
	max int
	buf bytes.Buffer
}

func (t *tailWriter) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf.Write(p)
	if over := t.buf.Len() - t.max; over > 0 {
		t.buf.Next(over)
	}
	return len(p), nil
}

func (t *tailWriter) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(t.buf.String())
}
