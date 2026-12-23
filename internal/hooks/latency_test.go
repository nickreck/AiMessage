//go:build integration

package hooks

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/client"
	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/paths"
)

// Budgets from the plan: a whole `guild hook prompt` process must answer
// in under 500 ms, and a hook round trip to a running daemon in under 50 ms.
const (
	processBudget = 500 * time.Millisecond
	pingBudget    = 50 * time.Millisecond
)

// buildGuild compiles the CLI once per test binary run.
func buildGuild(t testing.TB) string {
	t.Helper()
	if testing.Short() {
		t.Skip("latency test builds and runs the CLI")
	}
	// It builds the CLI, starts a real daemon twice and times hook calls: 15 to 20 seconds. CI runs
	// it; locally it is opt-in, so a routine go test of the repo stays quick.
	if os.Getenv("CI") == "" && os.Getenv("GUILD_LATENCY_TEST") == "" {
		t.Skip("latency budgets run on CI; set GUILD_LATENCY_TEST=1 to run them here")
	}
	out := filepath.Join(t.TempDir(), "guild")
	cmd := exec.Command("go", "build", "-o", out, "github.com/nickreck/guild/cmd/guild")
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot build the CLI: %v\n%s", err, b)
	}
	return out
}

// startRealDaemon runs `guild daemon` against a fresh GUILD_HOME and
// returns once it answers health checks.
func startRealDaemon(t *testing.T, bin string) []string {
	t.Helper()
	home, err := os.MkdirTemp("", "al")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	seedMemory(t, home)
	// HOME too: the daemon wires memory into $HOME on start.
	env := append(os.Environ(), "HOME="+home, "GUILD_HOME="+home, "GUILD_EMBEDDER=hash", "GUILD_CAPTURE=", "GUILD_SESSION=")
	t.Setenv("GUILD_HOME", home)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, bin, "daemon")
	cmd.Env = env
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cancel(); _ = cmd.Wait() })
	deadline := time.Now().Add(15 * time.Second)
	for !client.Healthy() {
		if time.Now().After(deadline) {
			t.Fatal("daemon did not become healthy")
		}
		time.Sleep(50 * time.Millisecond)
	}
	return env
}

var runCounter atomic.Int64

// repoRoot is the checkout the tests run in: a real git repo, so project
// resolution does the same work it does for a user.
func repoRoot(t testing.TB) string {
	t.Helper()
	out, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		t.Skip("not inside a git checkout")
	}
	return strings.TrimSpace(string(out))
}

// seedMemory fills a fresh GUILD_HOME with records for the repo.
func seedMemory(t testing.TB, home string) {
	t.Helper()
	t.Setenv("GUILD_HOME", home)
	t.Setenv("GUILD_EMBEDDER", "hash")
	svc, err := memory.Open(paths.MemoryDB())
	if err != nil {
		t.Fatal(err)
	}
	defer svc.Close()
	cwd := repoRoot(t)
	for i := 0; i < 400; i++ {
		_, err := svc.Call("record_decision", map[string]any{
			"title": fmt.Sprintf("Decision %d about the billing service", i), "summary": fmt.Sprintf("We chose approach %d for deploying and rolling back releases", i),
			"project_key": cwd, "scope": "project",
		}, false)
		if err != nil {
			t.Fatal(err)
		}
	}
}

func hookProcess(t testing.TB, bin string, env []string) time.Duration {
	t.Helper()
	n := runCounter.Add(1)
	// A fresh session and prompt each time: the hook de-duplicates repeats
	// within 300 ms and the context cache would answer a repeated prompt.
	body, _ := json.Marshal(map[string]any{"session_id": fmt.Sprintf("latency-%d", n), "cwd": repoRoot(t), "prompt": fmt.Sprintf("how do we deploy the billing service, variant %d?", n)})
	cmd := exec.Command(bin, "hook", "prompt")
	cmd.Env = env
	cmd.Stdin = bytes.NewReader(body)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	start := time.Now()
	if err := cmd.Run(); err != nil {
		t.Fatalf("hook prompt: %v %s", err, stderr.String())
	}
	return time.Since(start)
}

func median(d []time.Duration) time.Duration {
	s := append([]time.Duration(nil), d...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	return s[len(s)/2]
}

func TestHookLatencyBudgets(t *testing.T) {
	bin := buildGuild(t)

	t.Run("process with daemon", func(t *testing.T) {
		env := startRealDaemon(t, bin)
		hookProcess(t, bin, env) // warm the daemon's caches, not the budget
		var runs []time.Duration
		for i := 0; i < 8; i++ {
			runs = append(runs, hookProcess(t, bin, env))
		}
		m := median(runs)
		t.Logf("hook prompt process, daemon up: median %v, runs %v", m, runs)
		if m > processBudget {
			t.Fatalf("median %v exceeds %v", m, processBudget)
		}
	})

	t.Run("ping", func(t *testing.T) {
		startRealDaemon(t, bin)
		cwd := repoRoot(t)
		ping := func() time.Duration {
			n := runCounter.Add(1)
			req := map[string]any{"event": "prompt", "session_id": "ping", "stdin": fmt.Sprintf(`{"prompt":"how do we deploy the billing service, variant %d?"}`, n), "cwd": cwd}
			start := time.Now()
			if err := client.DoWithin(3*time.Second, http.MethodPost, "/v1/hooks/prompt", req, nil); err != nil {
				t.Fatal(err)
			}
			return time.Since(start)
		}
		ping()
		var runs []time.Duration
		for i := 0; i < 30; i++ {
			runs = append(runs, ping())
		}
		m := median(runs)
		t.Logf("daemon hook ping: median %v, worst %v", m, func() time.Duration {
			s := append([]time.Duration(nil), runs...)
			sort.Slice(s, func(i, j int) bool { return s[i] > s[j] })
			return s[0]
		}())
		if m > pingBudget {
			t.Fatalf("median %v exceeds %v", m, pingBudget)
		}
	})

	t.Run("process without daemon", func(t *testing.T) {
		home := t.TempDir()
		seedMemory(t, home)
		env := append(os.Environ(), "GUILD_HOME="+home, "GUILD_EMBEDDER=hash", "GUILD_CAPTURE=", "GUILD_SESSION=")
		hookProcess(t, bin, env) // first run may migrate
		var runs []time.Duration
		for i := 0; i < 6; i++ {
			runs = append(runs, hookProcess(t, bin, env))
		}
		m := median(runs)
		t.Logf("hook prompt process, no daemon (opens the database): median %v, runs %v", m, runs)
		if m > processBudget {
			t.Fatalf("median %v exceeds %v", m, processBudget)
		}
	})
}

// With the semantic embedder available a short-lived process also loads the
// model; that must still fit the budget.
func TestHookLatencyDirectWithONNX(t *testing.T) {
	if os.Getenv("GUILD_ONNXRUNTIME") == "" || os.Getenv("GUILD_ONNX_MODEL_DIR") == "" {
		t.Skip("GUILD_ONNXRUNTIME and GUILD_ONNX_MODEL_DIR not set")
	}
	bin := buildGuild(t)
	home := t.TempDir()
	seedMemory(t, home)
	env := append(os.Environ(), "GUILD_HOME="+home, "GUILD_EMBEDDER=", "GUILD_CAPTURE=", "GUILD_SESSION=")
	hookProcess(t, bin, env)
	var runs []time.Duration
	for i := 0; i < 5; i++ {
		runs = append(runs, hookProcess(t, bin, env))
	}
	m := median(runs)
	t.Logf("hook prompt process, no daemon, ONNX loaded in-process: median %v, runs %v", m, runs)
	if m > processBudget {
		t.Fatalf("median %v exceeds %v", m, processBudget)
	}
}

func BenchmarkHookProcess(b *testing.B) {
	bin := buildGuild(b)
	home := b.TempDir()
	seedMemory(b, home)
	env := append(os.Environ(), "GUILD_HOME="+home, "GUILD_EMBEDDER=hash", "GUILD_CAPTURE=", "GUILD_SESSION=")
	hookProcess(b, bin, env)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		hookProcess(b, bin, env)
	}
}
