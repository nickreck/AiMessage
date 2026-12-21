// Package kit runs evalkit, the Python evaluation engine, for Guild: it unpacks the copy built into
// the binary (or uses the owner's evalkit_command), hands it a bundle of forecasts and their
// actuals, and reads back its report and scores. It also builds the period report of forecast
// accuracy from those.
package kit

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickreck/guild/evalkit"
	"github.com/nickreck/guild/internal/eval"
	"github.com/nickreck/guild/internal/paths"
)

// DefaultTimeout is how long one evalkit run may take before it is stopped; ReportTimeout is how
// long a whole period report, which is six runs, may take.
const (
	DefaultTimeout = 60 * time.Second
	ReportTimeout  = 90 * time.Second
)

// unavailableError is why the forecast report cannot be made right now, in a sentence for the
// owner. It is a problem with the machine or the engine, not with the request for the report.
type unavailableError struct{ msg string }

func (e unavailableError) Error() string { return e.msg }

func unavailable(format string, a ...any) error { return unavailableError{fmt.Sprintf(format, a...)} }

// IsUnavailable reports whether err says the forecast report cannot be made: no Python, an engine
// that failed, timed out or answered with something unreadable.
func IsUnavailable(err error) bool {
	var u unavailableError
	return errors.As(err, &u)
}

// errNoPython is the plain message for a machine without Python 3.9 or newer. Python that is too
// old is the same problem for the owner as no Python.
var errNoPython = unavailable("Forecast reports need Python 3.9 or newer (python3), and it was not found. " +
	"Install it, or set evalkit_command to an installed evalkit.")

// reportSchemaVersion is the evalkit report format this package reads.
const reportSchemaVersion = 1

// Runner runs evalkit.
type Runner struct {
	// Command is the evalkit_command words. Empty runs the copy built into Guild with python3.
	Command []string
	// Timeout stops work that takes too long: one Run, or a whole Evaluate. Zero means
	// DefaultTimeout for a Run and ReportTimeout for an Evaluate.
	Timeout time.Duration
}

// limit is the Timeout, or def when none is set.
func (r Runner) limit(def time.Duration) time.Duration {
	if r.Timeout != 0 {
		return r.Timeout
	}
	return def
}

// engine is evalkit found once: the command and environment that run it. A report of several runs
// finds it once.
type engine struct{ argv, env []string }

// Scores are the numeric scores evalkit gave each trial: trial id, then score name.
type Scores map[string]map[string]float64

// Result is what one evalkit run made.
type Result struct {
	Report Report
	Scores Scores
}

// Check says what Run would use, and an error when it cannot work: no Python 3.9 or newer for the
// built-in copy, or no such program for the owner's command.
func (r Runner) Check() (string, error) {
	if len(r.Command) > 0 {
		path, err := exec.LookPath(r.Command[0])
		if err != nil {
			return "", unavailable("evalkit_command %q was not found", r.Command[0])
		}
		return path + " (evalkit_command)", nil
	}
	python, version, err := findPython()
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s (%s)", python, version), nil
}

// findPython finds python3 and its version, and refuses one older than 3.9.
func findPython() (path, version string, err error) {
	path, err = exec.LookPath("python3")
	if err != nil {
		return "", "", errNoPython
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	const probe = "import sys; print('%d.%d.%d' % sys.version_info[:3]); sys.exit(0 if sys.version_info >= (3, 9) else 1)"
	out, err := exec.CommandContext(ctx, path, "-c", probe).Output()
	if err != nil {
		return "", "", errNoPython
	}
	return path, strings.TrimSpace(string(out)), nil
}

// Run evaluates the bundle with evalkit and reads the report and the scores.
func (r Runner) Run(b eval.Bundle) (Result, error) {
	eng, err := r.engine()
	if err != nil {
		return Result{}, err
	}
	limit := r.limit(DefaultTimeout)
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return eng.run(ctx, limit, b)
}

// run evaluates the bundle. The subprocess is killed when ctx ends, and that is reported as taking
// longer than limit.
func (e engine) run(ctx context.Context, limit time.Duration, b eval.Bundle) (Result, error) {
	dir, err := os.MkdirTemp("", "guild-evalkit-")
	if err != nil {
		return Result{}, unavailable("Could not make a folder for the forecast report: %v", err)
	}
	defer os.RemoveAll(dir)
	if err := b.WriteDir(dir); err != nil {
		return Result{}, unavailable("Could not write the forecasts for the forecast report: %v", err)
	}
	out := filepath.Join(dir, "out")
	cmd := exec.CommandContext(ctx, e.argv[0], append(e.argv[1:len(e.argv):len(e.argv)], "eval", filepath.Join(dir, eval.SuiteFile), "--out", out)...)
	cmd.Dir, cmd.Env = dir, e.env
	// A command that started children would keep its output open after being killed.
	cmd.WaitDelay = 2 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err = cmd.Run()
	switch {
	case ctx.Err() != nil:
		return Result{}, unavailable("The forecast report took longer than %s and was stopped.", limit)
	case err != nil:
		return Result{}, unavailable("The forecast report could not be made: %s", failure(err, stderr.String()))
	}
	return readResult(out)
}

// failure is the reason an evalkit run failed: the last line it printed to stderr, else the
// error of running it.
func failure(err error, stderr string) string {
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return last
	}
	return err.Error()
}

// engine finds the command that runs evalkit (without its arguments): the owner's, or python3 with
// the built-in copy unpacked.
func (r Runner) engine() (engine, error) {
	if len(r.Command) > 0 {
		return engine{argv: append([]string(nil), r.Command...), env: os.Environ()}, nil
	}
	python, _, err := findPython()
	if err != nil {
		return engine{}, err
	}
	src, err := unpack()
	if err != nil {
		return engine{}, unavailable("Could not unpack the forecast report engine: %v", err)
	}
	return engine{argv: []string{python, "-m", "evalkit"}, env: append(withoutEnv(os.Environ(), "PYTHONPATH"), "PYTHONPATH="+src)}, nil
}

func withoutEnv(env []string, key string) []string {
	var out []string
	for _, kv := range env {
		if !strings.HasPrefix(kv, key+"=") {
			out = append(out, kv)
		}
	}
	return out
}

// unpack writes the evalkit source built into Guild to a folder named after its version, once, and
// returns the folder to put on PYTHONPATH. It is written aside and renamed, so a folder that exists
// is complete, even when two daemons or commands unpack at once.
func unpack() (string, error) {
	root := filepath.Join(paths.EvalDir(), "evalkit")
	dest := filepath.Join(root, evalkit.Version)
	if _, err := os.Stat(dest); err == nil {
		return dest, nil
	}
	if err := os.MkdirAll(root, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp(root, ".unpack-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	src, err := fs.Sub(evalkit.Source, "src")
	if err != nil {
		return "", err
	}
	err = fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(tmp, filepath.FromSlash(name))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := fs.ReadFile(src, name)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		return "", err
	}
	if err := os.Rename(tmp, dest); err != nil {
		if _, statErr := os.Stat(dest); statErr == nil {
			return dest, nil // another process unpacked it first
		}
		return "", err
	}
	return dest, nil
}

// readResult reads the report and the scores evalkit wrote to its output folder.
func readResult(out string) (Result, error) {
	raw, err := os.ReadFile(filepath.Join(out, "report.json"))
	if err != nil {
		return Result{}, unreadable(err)
	}
	var rep Report
	if err := json.Unmarshal(raw, &rep); err != nil {
		return Result{}, unreadable(err)
	}
	if rep.SchemaVersion != reportSchemaVersion {
		return Result{}, unreadable(fmt.Errorf("report format %d is not the one Guild reads (%d)", rep.SchemaVersion, reportSchemaVersion))
	}
	scores, err := readScores(filepath.Join(out, "scores.jsonl"))
	if err != nil {
		return Result{}, unreadable(err)
	}
	return Result{Report: rep, Scores: scores}, nil
}

func unreadable(err error) error {
	return unavailable("The forecast report could not be read: %v", err)
}

func readScores(path string) (Scores, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	scores := Scores{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for line := 1; sc.Scan(); line++ {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var s struct {
			TrialID string   `json:"trial_id"`
			Name    string   `json:"name"`
			Value   *float64 `json:"value"`
		}
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return nil, fmt.Errorf("scores.jsonl line %d: %w", line, err)
		}
		if s.Value == nil {
			continue
		}
		if scores[s.TrialID] == nil {
			scores[s.TrialID] = map[string]float64{}
		}
		scores[s.TrialID][s.Name] = *s.Value
	}
	return scores, sc.Err()
}
