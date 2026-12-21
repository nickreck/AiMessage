package work

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/pyrun"
	"github.com/nickreck/guild/internal/store"
)

// The owner's estimating and routing scripts run once, when the planner submits a graph: the
// estimating scripts before grading (they set grading facts per piece), the routing scripts after
// it (they choose builder and reviewer models per piece). What they said is stored on the graph's
// pieces, so viewing the graph or routing it again never runs them. A script that fails is left
// out, the owner is told (KindScriptFailed) and so is the planner; the graph is stored without it.

// KindScriptFailed is the ledger entry of an owner's script that failed when a graph was submitted:
// data.use (estimating or routing), data.script, data.reason, data.output and data.version.
const KindScriptFailed = "script_failed"

// The uses of the scripts that run on a graph.
const (
	scriptUseEstimating = "estimating"
	scriptUseRouting    = "routing"
)

// DefaultScriptTimeout is how long one estimating or routing script may run.
const DefaultScriptTimeout = 2 * time.Minute

// MaxScriptStdout is the most a script may print on stdout; more is a failure.
const MaxScriptStdout = 64 << 10

// scriptFailure is one script that failed, and why.
type scriptFailure struct {
	use, script string
	// reason says in plain words what went wrong; output is the end of what the script printed.
	reason, output string
}

func (f scriptFailure) title() string {
	return fmt.Sprintf("Your %s script %s failed", f.use, f.script)
}

// scriptTimeout is ScriptTimeout, or DefaultScriptTimeout when it is zero.
func (s *Service) scriptTimeout() time.Duration {
	if s.ScriptTimeout > 0 {
		return s.ScriptTimeout
	}
	return DefaultScriptTimeout
}

// scriptRepo is the checkout the scripts are told about; "" when the daemon cannot say.
func (s *Service) scriptRepo(w store.Work) string {
	if s.RepoPath == nil {
		return w.Repo
	}
	p, err := s.RepoPath(w)
	if err != nil {
		slog.Warn("work: the repository of a work item's scripts", "work", w.ID, "err", err)
		return ""
	}
	return p
}

// runGraphScripts runs the work item's estimating and routing scripts (from its recorded rubrics,
// in file-name order) on a valid graph and stores what they said on its pieces. Whatever was there
// before (a planner cannot give it) is cleared first. It returns the scripts that failed.
func (s *Service) runGraphScripts(w store.Work, g *factory.Graph) []scriptFailure {
	factory.ClearScriptResults(g)
	rub := RubricsOf(w)
	if len(rub.EstimatingScripts) == 0 && len(rub.RoutingScripts) == 0 {
		return nil
	}
	repo := s.scriptRepo(w)
	var failed []scriptFailure
	if len(rub.EstimatingScripts) > 0 {
		in := factory.NewEstimatingInput(repo, *g, rub.Grading)
		for _, sc := range rub.EstimatingScripts {
			out, fail := s.runScript(scriptUseEstimating, sc, in)
			if fail == nil {
				facts, err := factory.ParseEstimatingOutput(out.Stdout, *g, rub.Grading)
				if err == nil {
					factory.AddScriptFacts(g, sc.Name, facts)
					continue
				}
				fail = &scriptFailure{use: scriptUseEstimating, script: sc.Name, reason: err.Error(), output: out.Tail}
			}
			failed = append(failed, *fail)
		}
	}
	if len(rub.RoutingScripts) > 0 {
		grades, _ := factory.GradeGraphWith(*g, rub.Grading, rub.Sensitive, skillRiskOf(s.allowedSkills(w)))
		in := factory.NewRoutingInput(repo, *g, grades)
		for _, sc := range rub.RoutingScripts {
			out, fail := s.runScript(scriptUseRouting, sc, in)
			if fail == nil {
				routes, err := factory.ParseRoutingOutput(out.Stdout, *g)
				if err == nil {
					factory.AddScriptRoutes(g, sc.Name, routes)
					continue
				}
				fail = &scriptFailure{use: scriptUseRouting, script: sc.Name, reason: err.Error(), output: out.Tail}
			}
			failed = append(failed, *fail)
		}
	}
	return failed
}

// runScript runs one script with input as JSON on stdin, in a fresh empty folder. It returns the
// run, or why it failed: it could not run, did not finish, exited non-zero or printed too much.
func (s *Service) runScript(use string, sc factory.RubricCheck, input any) (pyrun.Result, *scriptFailure) {
	fail := func(reason, output string) (pyrun.Result, *scriptFailure) {
		return pyrun.Result{}, &scriptFailure{use: use, script: sc.Name, reason: reason, output: output}
	}
	stdin, err := json.Marshal(input)
	if err != nil {
		return fail("its input could not be written: "+err.Error(), "")
	}
	dir, err := os.MkdirTemp("", "guild-"+use+"-")
	if err != nil {
		return fail("it could not run: "+err.Error(), "")
	}
	defer os.RemoveAll(dir)
	res := pyrun.Run(pyrun.Spec{Script: sc.Script, Dir: dir, Env: pyrun.Env(), Stdin: stdin, Timeout: s.scriptTimeout(), MaxStdout: MaxScriptStdout})
	switch {
	case res.Err != nil:
		return fail(res.Err.Error(), res.Tail)
	case res.ExitCode != 0:
		return fail(fmt.Sprintf("it exited with status %d", res.ExitCode), res.Tail)
	case res.StdoutOver:
		return fail(fmt.Sprintf("it printed more than %d KB", MaxScriptStdout>>10), res.Tail)
	}
	return res, nil
}

// recordScriptFailures tells the owner about each script that failed on a graph of the version.
// The same failure on the same graph is recorded once (by its reason: the order of a script's
// stdout and stderr in its output can differ between runs).
func (s *Service) recordScriptFailures(w store.Work, version int, graphHash string, failed []scriptFailure) {
	for _, f := range failed {
		body := fmt.Sprintf("When the plan was graded, your %s script %s was left out: %s. The plan was graded and routed without it.", f.use, f.script, f.reason)
		if f.output != "" {
			body += "\n\nThe end of what it printed:\n" + f.output
		}
		s.note(w, store.WorkEntry{Kind: KindScriptFailed, FromRole: RoleSystem, ToRole: RoleOwner, Title: f.title(), Body: body,
			Data:    map[string]any{"use": f.use, "script": f.script, "reason": f.reason, "output": f.output, "version": version},
			IdemKey: key(w.ID, fmt.Sprintf("scriptfailed:%s:%s:%s:%s", graphHash, f.use, f.script, shortHash([]byte(f.reason))), "")})
	}
}

// scriptFailureNote is what the planner is told about the scripts that failed; "" when none did.
func scriptFailureNote(failed []scriptFailure) string {
	if len(failed) == 0 {
		return ""
	}
	parts := make([]string, len(failed))
	for i, f := range failed {
		parts[i] = fmt.Sprintf("%s script %s (%s)", f.use, f.script, f.reason)
	}
	return " Left out because they failed (the owner was told, and the graph was graded and routed without them): " + strings.Join(parts, "; ") + "."
}
