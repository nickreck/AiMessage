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
		failed = append(failed, runScripts(s, scriptUseEstimating, rub.EstimatingScripts, factory.NewEstimatingInput(repo, *g, rub.Grading),
			func(out []byte) (map[string][]string, error) {
				return factory.ParseEstimatingOutput(out, *g, rub.Grading)
			},
			func(script string, facts map[string][]string) { factory.AddScriptFacts(g, script, facts) })...)
	}
	if len(rub.RoutingScripts) > 0 {
		grades, _ := factory.GradeGraphWith(*g, rub.Grading, sensitiveByRepo(w), skillRiskOf(s.allowedSkills(w)))
		failed = append(failed, runScripts(s, scriptUseRouting, rub.RoutingScripts, factory.NewRoutingInput(repo, *g, grades, s.runnableModels(w)),
			func(out []byte) (map[string]factory.ScriptModels, error) { return factory.ParseRoutingOutput(out, *g) },
			func(script string, routes map[string]factory.ScriptModels) {
				factory.AddScriptRoutes(g, script, routes)
			})...)
	}
	return failed
}

// ScriptProblem is a routing script that was left out of a simulation, and why.
type ScriptProblem struct {
	Script string `json:"script"`
	Reason string `json:"reason"`
}

// RunRoutingScripts runs routing scripts on a graph the way a submitted plan's are, without a work
// item, and stores what they chose on its pieces. A script that fails is left out and returned.
func (s *Service) RunRoutingScripts(scripts []factory.RubricCheck, g *factory.Graph, grades []factory.Grade, models []string) []ScriptProblem {
	factory.ClearScriptResults(g)
	failed := runScripts(s, scriptUseRouting, scripts, factory.NewRoutingInput("", *g, grades, models),
		func(out []byte) (map[string]factory.ScriptModels, error) { return factory.ParseRoutingOutput(out, *g) },
		func(script string, routes map[string]factory.ScriptModels) {
			factory.AddScriptRoutes(g, script, routes)
		})
	problems := []ScriptProblem{}
	for _, f := range failed {
		problems = append(problems, ScriptProblem{Script: f.script, Reason: f.reason})
	}
	return problems
}

// runnableModels are the planner models whose tool is installed and not rate limited now, which a
// routing script is told so it picks something that can run. nil (every model) when what runs is
// not known.
func (s *Service) runnableModels(w store.Work) []string {
	env, err := s.routingEnv(w)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, m := range factory.PlannerModels {
		if env.Avail.Installed(m) && !env.Avail.RateLimited(m) {
			out = append(out, m)
		}
	}
	return out
}

// runScripts runs the scripts of one use in order, each with input as JSON on stdin. parse checks
// what a script printed and apply stores it; a script that fails anywhere is left out whole.
func runScripts[T any](s *Service, use string, scripts []factory.RubricCheck, input any, parse func(stdout []byte) (T, error), apply func(script string, out T)) []scriptFailure {
	stdin, _ := json.Marshal(input) // plain structs of strings and numbers: they always encode
	var failed []scriptFailure
	for _, sc := range scripts {
		fail := func(reason, output string) {
			failed = append(failed, scriptFailure{use: use, script: sc.Name, reason: reason, output: output})
		}
		res, why := s.runScript(use, sc.Script, stdin)
		if why != "" {
			fail(why, res.Tail)
			continue
		}
		out, err := parse(res.Stdout)
		if err != nil {
			fail(err.Error(), res.Tail)
			continue
		}
		apply(sc.Name, out)
	}
	return failed
}

// runScript runs one script in a fresh empty folder that is removed afterwards. It returns the run
// and, when it failed, why in plain words: it could not run, did not finish, exited non-zero or
// printed too much.
func (s *Service) runScript(use, script string, stdin []byte) (pyrun.Result, string) {
	dir, err := os.MkdirTemp("", "guild-"+use+"-")
	if err != nil {
		return pyrun.Result{}, "it could not run: " + err.Error()
	}
	defer os.RemoveAll(dir)
	res := pyrun.Run(pyrun.Spec{Script: script, Dir: dir, Env: pyrun.Env(), Stdin: stdin, Timeout: s.scriptTimeout(), MaxStdout: MaxScriptStdout})
	switch {
	case res.Err != nil:
		return res, res.Err.Error()
	case res.ExitCode != 0:
		return res, fmt.Sprintf("it exited with status %d", res.ExitCode)
	case res.StdoutOver:
		return res, fmt.Sprintf("it printed more than %d KB", MaxScriptStdout>>10)
	}
	return res, ""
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
