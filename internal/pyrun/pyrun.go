// Package pyrun runs the owner's Python scripts: the code-review checks on a branch, and the
// estimating and routing scripts when a planner submits a plan graph. A script runs with python3
// from a temporary file, in a given folder, with a payload on stdin and a time limit. It runs with
// the owner's permissions, so the scripts should only read.
package pyrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

// TailBytes is how much of the end of a script's output a Result keeps.
const TailBytes = 4 << 10

// ErrNoPython says python3 is not on PATH, so the script could not run.
var ErrNoPython = errors.New("python3 was not found on this Mac, so the script could not run")

// Spec is one run of a script.
type Spec struct {
	// Script is the Python source.
	Script string
	// Dir is the working folder; Env the environment (see Env).
	Dir string
	Env []string
	// Stdin is what the script reads on stdin; nil gives it an empty stdin.
	Stdin []byte
	// Timeout stops the script and everything it started.
	Timeout time.Duration
	// MaxStdout is the most stdout kept in Result.Stdout; 0 keeps none (the tail still has it).
	MaxStdout int
}

// Result is what a run did.
type Result struct {
	// ExitCode is the script's exit code; -1 when it did not run or did not finish.
	ExitCode int
	// Stdout is what it printed on stdout, at most Spec.MaxStdout bytes; StdoutOver says it printed more.
	Stdout     []byte
	StdoutOver bool
	// Tail is the end of what it printed on stdout and stderr, trimmed.
	Tail string
	// Err says why it did not run or finish (ErrNoPython, a timeout, a file that could not be
	// written); nil when it ran to its end, whatever its exit code.
	Err error
}

// OK reports whether the script ran to its end and exited 0.
func (r Result) OK() bool { return r.Err == nil && r.ExitCode == 0 }

// Failure is why a run did not pass in plain words, followed by the end of its output; "" when it
// passed.
func (r Result) Failure() string {
	switch {
	case r.Err != nil:
		return strings.TrimSpace(r.Err.Error() + "\n" + r.Tail)
	case r.ExitCode != 0:
		return strings.TrimSpace(fmt.Sprintf("%s\nexit status %d", r.Tail, r.ExitCode))
	}
	return ""
}

// Env is the environment of a script: the daemon's without Guild's own variables, so a script
// never reaches the daemon's data, plus extra.
func Env(extra ...string) []string {
	var env []string
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GUILD_") {
			env = append(env, e)
		}
	}
	env = append(env, "PYTHONDONTWRITEBYTECODE=1")
	return append(env, extra...)
}

// Run runs a script with python3 and waits for it. The script is written to a temporary file
// outside Dir, so it cannot dirty a checkout, and removed afterwards.
func Run(s Spec) Result {
	res := Result{ExitCode: -1}
	py, err := exec.LookPath("python3")
	if err != nil {
		res.Err = ErrNoPython
		return res
	}
	f, err := os.CreateTemp("", "guild-script-*.py")
	if err != nil {
		res.Err = fmt.Errorf("the script could not be written: %w", err)
		return res
	}
	defer os.Remove(f.Name())
	_, err = f.WriteString(s.Script)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		res.Err = fmt.Errorf("the script could not be written: %w", err)
		return res
	}
	ctx, cancel := context.WithTimeout(context.Background(), s.Timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, py, f.Name())
	cmd.Dir, cmd.Env = s.Dir, s.Env
	cmd.Stdin = bytes.NewReader(s.Stdin)
	tail := &tailWriter{max: TailBytes}
	out := &capWriter{max: s.MaxStdout}
	// Stdout and stderr are copied by two goroutines: tail is locked, out only sees stdout.
	cmd.Stdout, cmd.Stderr = io.MultiWriter(out, tail), tail
	// Stop the whole process group on timeout: a script's own children would otherwise keep the pipe
	// open, so a timed-out script waited out WaitDelay and left them running.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 5 * time.Second // a child that escaped the group must not hold the run forever
	err = cmd.Run()
	res.Stdout, res.StdoutOver, res.Tail = out.buf.Bytes(), out.over, tail.String()
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		res.Err = fmt.Errorf("the script was stopped after %s", s.Timeout)
	case err == nil:
		res.ExitCode = 0
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		res.ExitCode = exit.ExitCode()
	default:
		res.Err = err
	}
	return res
}

// capWriter keeps the first max bytes written to it and notes whether there were more.
type capWriter struct {
	max  int
	buf  bytes.Buffer
	over bool
}

func (c *capWriter) Write(p []byte) (int, error) {
	keep := p
	if room := c.max - c.buf.Len(); room < len(p) {
		c.over = true
		keep = p[:max(room, 0)]
	}
	c.buf.Write(keep)
	return len(p), nil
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
