package hooks

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/nickreck/aimessage/internal/capture/tokens"
	"github.com/nickreck/aimessage/internal/ipc"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/usage"
)

type ingestDaemon struct {
	mu     sync.Mutex
	bodies []map[string]any
	status int
	cost   usage.SessionCost
}

func startIngestDaemon(t *testing.T) *ingestDaemon {
	t.Helper()
	home, err := os.MkdirTemp("", "h")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("AIMESSAGE_HOME", home)
	t.Setenv("AIMESSAGE_CAPTURE", "")
	t.Setenv("AIMESSAGE_SESSION", "")
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	d := &ingestDaemon{status: http.StatusOK}
	ln, err := ipc.Listen(paths.Socket())
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/usage/ingest", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		d.mu.Lock()
		d.bodies = append(d.bodies, b)
		code := d.status
		d.mu.Unlock()
		w.WriteHeader(code)
		_, _ = io.WriteString(w, "{}")
	})
	mux.HandleFunc("GET /v1/cost", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(d.cost)
	})
	mux.HandleFunc("POST /v1/sessions/{id}/state", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "{}") })
	mux.HandleFunc("POST /v1/hooks/{event}", func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "{}") })
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return d
}

func (d *ingestDaemon) sent() []map[string]any {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]map[string]any(nil), d.bodies...)
}

func TestCursorHookPostsOneEnrichedTurnAndPrintsNothing(t *testing.T) {
	d := startIngestDaemon(t)
	out := captureStdout(t, func() {
		body := `{"generation_id":"gen-1","conversation_id":"conv","model":"claude-sonnet-5-5","input_tokens":100,"output_tokens":50}`
		if err := Run([]string{"cursor-response"}, strings.NewReader(body)); err != nil {
			t.Fatal(err)
		}
	})
	if out != "" {
		t.Errorf("a hook must print nothing to the agent, printed %q", out)
	}
	sent := d.sent()
	if len(sent) != 1 || sent[0]["session_id"] != "conv" {
		t.Fatalf("%v", sent)
	}
	e := sent[0]["enrichment"].(map[string]any)
	if e["method"] != tokens.MethodCursor || e["scope"] != tokens.ScopeTurn || e["generation_id"] != "gen-1" {
		t.Errorf("%v", e)
	}
}

func TestHookWithNoUsageEmitsNothing(t *testing.T) {
	d := startIngestDaemon(t)
	_ = Run([]string{"cursor-stop"}, strings.NewReader(`{"generation_id":"g","model":"x"}`))
	if len(d.sent()) != 0 {
		t.Errorf("no real usage must send nothing: %v", d.sent())
	}
	if _, err := os.Stat(paths.HookLog()); err == nil {
		t.Error("having no usage is not an error and must not be logged")
	}
}

func TestHookErrorsGoToTheHookLogNotTheAgent(t *testing.T) {
	startIngestDaemon(t)
	t.Setenv("HOME", t.TempDir())
	out := captureStdout(t, func() {
		body := `{"session_id":"S","transcript_path":"/etc/passwd"}`
		_ = Run([]string{"session-end"}, strings.NewReader(body))
	})
	if out != "" {
		t.Errorf("printed %q", out)
	}
	raw, err := os.ReadFile(paths.HookLog())
	if err != nil || !strings.Contains(string(raw), `"event":"session-end"`) {
		t.Errorf("hook log %q %v", raw, err)
	}
}

func TestClaudeStopAndSessionEndTriggerEnrichment(t *testing.T) {
	d := startIngestDaemon(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	tr := filepath.Join(home, ".claude", "projects", "p", "S.jsonl")
	if err := os.MkdirAll(filepath.Dir(tr), 0o700); err != nil {
		t.Fatal(err)
	}
	line := `{"timestamp":"2026-12-01T10:00:00Z","message":{"id":"m1","model":"claude-opus-5-5","usage":{"input_tokens":10,"output_tokens":5}}}` + "\n"
	if err := os.WriteFile(tr, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AIMESSAGE_SESSION", "sess1")
	for _, ev := range []string{"session-end", "stop"} {
		_ = Run([]string{ev}, strings.NewReader(fmt.Sprintf(`{"session_id":"S","transcript_path":%q}`, tr)))
	}
	sent := d.sent()
	if len(sent) != 2 {
		t.Fatalf("%d ingests", len(sent))
	}
	e := sent[0]["enrichment"].(map[string]any)
	if e["method"] != tokens.MethodClaude || e["scope"] != tokens.ScopeSession || e["input_tokens"].(float64) != 10 {
		t.Errorf("%v", e)
	}
}

func TestDaemonRefusalIsLoggedButStillPrintsNothing(t *testing.T) {
	d := startIngestDaemon(t)
	d.status = http.StatusBadRequest
	out := captureStdout(t, func() {
		_ = Run([]string{"cursor-stop"}, strings.NewReader(`{"generation_id":"g","model":"x","input_tokens":5}`))
	})
	if out != "" {
		t.Errorf("printed %q", out)
	}
	if raw, _ := os.ReadFile(paths.HookLog()); len(raw) == 0 {
		t.Error("a refusal from the daemon belongs in the hook log")
	}
}

func TestStatuslineCostText(t *testing.T) {
	c := func(v int64) *int64 { return &v }
	for _, tc := range []struct {
		name string
		sc   usage.SessionCost
		want string
	}{
		{"no usage", usage.SessionCost{}, ""},
		{"unpriced is never $0.00", usage.SessionCost{Events: 2, Cost: "unavailable"}, "cost unavailable"},
		{"priced", usage.SessionCost{Events: 2, CostMicros: c(1_230_000), Cost: "$1.23"}, "$1.23"},
		{"lower bound", usage.SessionCost{Events: 2, CostMicros: c(1_230_000), Cost: "$1.23", LowerBound: true}, "$1.23+"},
	} {
		if got := StatuslineCost(tc.sc); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestStatuslineAddsSessionCostToLimits(t *testing.T) {
	d := startIngestDaemon(t)
	v := int64(2_500_000)
	d.cost = usage.SessionCost{Events: 1, CostMicros: &v, Cost: "$2.50"}
	body := `{"rate_limits":{"five_hour":{"used_percentage":42,"resets_at":4102444800},"seven_day":{"used_percentage":10,"resets_at":4102444800}}}`
	var b bytes.Buffer
	t.Setenv("AIMESSAGE_SESSION", "s1")
	Statusline(strings.NewReader(body), &b)
	if got := strings.TrimSpace(b.String()); got != "5h 58% left · week 90% left · $2.50" {
		t.Errorf("%q", got)
	}
	b.Reset()
	t.Setenv("AIMESSAGE_SESSION", "")
	Statusline(strings.NewReader(body), &b)
	if got := strings.TrimSpace(b.String()); got != "5h 58% left · week 90% left" {
		t.Errorf("outside a session the cost is left out: %q", got)
	}
}

func TestSettingsRegisterSessionEnd(t *testing.T) {
	h := ClaudeSettings("aimessage")["hooks"].(map[string]any)
	if _, ok := h["SessionEnd"]; !ok {
		t.Error("SessionEnd hook missing")
	}
	var b bytes.Buffer
	_ = json.NewEncoder(&b).Encode(h)
}

func captureStdout(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	done := make(chan string)
	go func() {
		var b bytes.Buffer
		_, _ = io.Copy(&b, r)
		done <- b.String()
	}()
	func() {
		defer func() { os.Stdout = old }()
		fn()
	}()
	_ = w.Close()
	return <-done
}

func TestSessionSettingsCarryStatuslineUnlessTheUserHasOne(t *testing.T) {
	write := func(home, body string) {
		if err := os.MkdirAll(filepath.Join(home, ".claude"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".claude", "settings.json"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name, settings string
		want           bool
	}{
		{"no settings file", "", true},
		{"no status line", `{"model":"opus"}`, true},
		{"aimessage's own", `{"statusLine":{"type":"command","command":"\"/Applications/AiMessage.app/Contents/MacOS/aimessage-cli\" statusline"}}`, true},
		{"the user's own", `{"statusLine":{"type":"command","command":"my-line"}}`, false},
		{"a non-object status line", `{"statusLine":"x"}`, false},
		{"unreadable settings", `{`, true},
	} {
		home := t.TempDir()
		t.Setenv("HOME", home)
		if tc.settings != "" {
			write(home, tc.settings)
		}
		sl, has := ClaudeSettings("/x/aimessage")["statusLine"].(map[string]any)
		if has != tc.want {
			t.Errorf("%s: statusLine present = %v, want %v", tc.name, has, tc.want)
		}
		if has && sl["command"] != `"/x/aimessage" statusline` {
			t.Errorf("%s: command %v", tc.name, sl["command"])
		}
	}
}
