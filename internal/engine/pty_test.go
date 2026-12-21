package engine

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// shellArgv runs script in the platform's plain shell.
func shellArgv(script string) []string {
	if runtime.GOOS == "windows" {
		return []string{"cmd.exe", "/d", "/c", script}
	}
	return []string{"/bin/sh", "-c", script}
}

func waitDone(t *testing.T, p *Proc) {
	t.Helper()
	select {
	case <-p.Done():
	case <-time.After(20 * time.Second):
		t.Fatal("the child did not exit")
	}
}

func TestStartRunsOnTerminalAndReportsExitCode(t *testing.T) {
	script := "echo hello-from-pty; exit 3"
	if runtime.GOOS == "windows" {
		script = "echo hello-from-pty& exit /b 3"
	}
	p, err := Start(shellArgv(script), t.TempDir(), nil, 80, 24)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Kill() })
	waitDone(t, p)
	if ex, code := p.Exited(); !ex || code != 3 {
		t.Fatalf("Exited() = %v, %d; want true, 3", ex, code)
	}
	if out := string(p.Snapshot()); !strings.Contains(out, "hello-from-pty") {
		t.Fatalf("output %q does not contain the echo", out)
	}
}

func TestResizeAndKillEndALongRunningChild(t *testing.T) {
	script := "sleep 60"
	if runtime.GOOS == "windows" {
		script = "ping -n 60 127.0.0.1 >nul"
	}
	p, err := Start(shellArgv(script), t.TempDir(), nil, 80, 24)
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	t.Cleanup(func() { _ = p.Kill() })
	if err := p.Resize(100, 30); err != nil {
		t.Fatalf("Resize: %v", err)
	}
	if c, r := p.Size(); c != 100 || r != 30 {
		t.Fatalf("Size() = %d x %d, want 100 x 30", c, r)
	}
	p.Redraw()
	if err := p.Kill(); err != nil {
		t.Fatalf("Kill: %v", err)
	}
	waitDone(t, p)
}
