package pyrun

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/agents"
)

// needPython skips a test that runs real Python when this machine has none.
func needPython(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is not installed on this machine, so the scripts cannot run here")
	}
}

func TestRunPassesStdinCwdAndEnv(t *testing.T) {
	needPython(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "here.txt"), []byte("found"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GUILD_HOME", "/must/not/leak")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	script := `import os, sys
data = sys.stdin.read()
print(open("here.txt").read() + ":" + data + ":" + os.environ.get("EXTRA", "") + ":" + os.environ.get("GUILD_HOME", "none"))
print("to stderr", file=sys.stderr)
`
	res := Run(Spec{Script: script, Dir: dir, Env: Env("EXTRA=x"), Stdin: []byte("in"), Timeout: 15 * time.Second, MaxStdout: 1 << 10})
	if !res.OK() || res.ExitCode != 0 || res.Failure() != "" {
		t.Fatalf("%+v", res)
	}
	if got := strings.TrimSpace(string(res.Stdout)); got != "found:in:x:none" || res.StdoutOver {
		t.Fatalf("stdout %q over=%v", got, res.StdoutOver)
	}
	if !strings.Contains(res.Tail, "found:in") || !strings.Contains(res.Tail, "to stderr") {
		t.Fatalf("the tail has stdout and stderr: %q", res.Tail)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Fatalf("the script file was left behind: %v", left)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("the script was written into the working folder: %v", entries)
	}
}

func TestRunNonZeroExit(t *testing.T) {
	needPython(t)
	res := Run(Spec{Script: "import sys\nprint('bad thing')\nsys.exit(3)\n", Dir: t.TempDir(), Env: Env(), Timeout: 15 * time.Second})
	if res.OK() || res.ExitCode != 3 || res.Err != nil {
		t.Fatalf("%+v", res)
	}
	if f := res.Failure(); !strings.Contains(f, "bad thing") || !strings.HasSuffix(f, "exit status 3") {
		t.Fatalf("the failure has the output and the exit: %q", f)
	}
}

func TestRunTimeoutStopsTheScriptsChildren(t *testing.T) {
	needPython(t)
	script := "import subprocess, time\nprint('started', flush=True)\nsubprocess.Popen(['sleep', '30'])\ntime.sleep(30)\n"
	start := time.Now()
	res := Run(Spec{Script: script, Dir: t.TempDir(), Env: Env(), Timeout: 500 * time.Millisecond})
	// The script's own child (sleep) must die with it: while it lived it held the output pipe and
	// the run waited out the 5 second WaitDelay.
	if res.OK() || res.ExitCode != -1 || res.Err == nil || time.Since(start) > 4*time.Second {
		t.Fatalf("%+v after %s", res, time.Since(start))
	}
	if f := res.Failure(); !strings.Contains(f, "stopped after 500ms") || !strings.Contains(f, "started") {
		t.Fatalf("%q", f)
	}
}

func TestRunMissingPython(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	agents.ForgetCached() // agent binaries found on the old PATH must not outlive it
	t.Cleanup(agents.ForgetCached)
	res := Run(Spec{Script: "print(1)\n", Dir: t.TempDir(), Env: Env(), Timeout: time.Second})
	if res.OK() || !errors.Is(res.Err, ErrNoPython) || res.ExitCode != -1 || !strings.Contains(res.Failure(), "python3 was not found") {
		t.Fatalf("%+v", res)
	}
}

func TestRunOversizedStdoutIsCut(t *testing.T) {
	needPython(t)
	res := Run(Spec{Script: "import sys\nsys.stdout.write('x' * 5000 + 'END')\n", Dir: t.TempDir(), Env: Env(), Timeout: 15 * time.Second, MaxStdout: 100})
	if !res.OK() || !res.StdoutOver || len(res.Stdout) != 100 {
		t.Fatalf("ok=%v over=%v len=%d", res.OK(), res.StdoutOver, len(res.Stdout))
	}
	if len(res.Tail) > TailBytes || !strings.HasSuffix(res.Tail, "END") {
		t.Fatalf("the tail keeps the end: %d bytes", len(res.Tail))
	}
	exact := Run(Spec{Script: "import sys\nsys.stdout.write('y' * 100)\n", Dir: t.TempDir(), Env: Env(), Timeout: 15 * time.Second, MaxStdout: 100})
	if exact.StdoutOver || len(exact.Stdout) != 100 {
		t.Fatalf("exactly the limit is not over: over=%v len=%d", exact.StdoutOver, len(exact.Stdout))
	}
}

func TestTailWriterKeepsTheEnd(t *testing.T) {
	w := &tailWriter{max: 10}
	for i := 0; i < 5; i++ {
		_, _ = w.Write([]byte("0123456789"))
	}
	_, _ = w.Write([]byte("END"))
	if got := w.String(); len(got) > 10 || !strings.HasSuffix(got, "END") {
		t.Fatalf("%q", got)
	}
}
