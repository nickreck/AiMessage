package hooks

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/ipc"
	"github.com/nickreck/aimessage/internal/paths"
)

type fakeDaemon struct {
	mu    sync.Mutex
	calls []string
	block bool
}

func (f *fakeDaemon) seen() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// startDaemon serves the hook and state routes on a fresh AIMESSAGE_HOME.
func startDaemon(t *testing.T, block bool) *fakeDaemon {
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
	f := &fakeDaemon{block: block}
	ln, err := ipc.Listen(paths.Socket())
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/sessions/{id}/state", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		id := r.PathValue("id")
		f.mu.Lock()
		if s, _ := b["state"].(string); s != "" {
			f.calls = append(f.calls, "state:"+id+":"+s)
		}
		if k, _ := b["inflight"].(string); k != "" {
			f.calls = append(f.calls, "inflight:"+id+":"+k)
		}
		f.mu.Unlock()
		_, _ = io.WriteString(w, "{}")
	})
	mux.HandleFunc("POST /v1/hooks/{event}", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.calls = append(f.calls, "hook:"+r.PathValue("event"))
		f.mu.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"text": "ctx", "block": f.block && r.PathValue("event") == "stop"})
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return f
}

func run(t *testing.T, event, stdin string) string {
	t.Helper()
	old := os.Stdout
	r, w, _ := os.Pipe()
	os.Stdout = w
	err := Run([]string{event}, strings.NewReader(stdin))
	w.Close()
	os.Stdout = old
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(r)
	return string(out)
}

func TestPromptMarksWorkingAndFetchesContext(t *testing.T) {
	f := startDaemon(t, false)
	t.Setenv("AIMESSAGE_SESSION", "s1")
	out := run(t, "prompt", `{"prompt":"fix the bug please","session_id":"c1"}`)
	if !strings.Contains(out, "ctx") {
		t.Fatalf("no context printed: %q", out)
	}
	got := strings.Join(f.seen(), ",")
	if got != "state:s1:working,hook:prompt" {
		t.Fatalf("calls: %s", got)
	}
}

func TestStopWaitsUnlessBlocked(t *testing.T) {
	f := startDaemon(t, false)
	t.Setenv("AIMESSAGE_SESSION", "s1")
	run(t, "stop", `{}`)
	if got := strings.Join(f.seen(), ","); got != "hook:stop,state:s1:waiting,inflight:s1:turn-end" {
		t.Fatalf("calls: %s", got)
	}
}

func TestBlockedStopStaysWorking(t *testing.T) {
	f := startDaemon(t, true)
	t.Setenv("AIMESSAGE_SESSION", "s2")
	out := run(t, "stop", `{}`)
	if !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("expected block: %q", out)
	}
	if got := strings.Join(f.seen(), ","); got != "hook:stop" {
		t.Fatalf("blocked stop must not mark waiting: %s", got)
	}
}

func TestMemoryEventsRunWithoutSessionStateEventsDoNot(t *testing.T) {
	f := startDaemon(t, false)
	run(t, "context", `{"session_id":"c1","cwd":"/tmp/x"}`)
	run(t, "working", `{"session_id":"c1"}`)
	if got := strings.Join(f.seen(), ","); got != "hook:context" {
		t.Fatalf("calls: %s", got)
	}
}

func TestCaptureEnvSkipsEverything(t *testing.T) {
	f := startDaemon(t, false)
	t.Setenv("AIMESSAGE_CAPTURE", "1")
	t.Setenv("AIMESSAGE_SESSION", "s1")
	run(t, "stop", `{}`)
	if len(f.seen()) != 0 {
		t.Fatalf("calls: %v", f.seen())
	}
}

func TestDedupeIsShortWindow(t *testing.T) {
	startDaemon(t, false)
	if recently("k", "prompt") {
		t.Fatal("first call deduped")
	}
	if !recently("k", "prompt") {
		t.Fatal("immediate duplicate not deduped")
	}
	time.Sleep(dedupeWindow + 50*time.Millisecond)
	if recently("k", "prompt") {
		t.Fatal("later prompt swallowed")
	}
}

func TestFallsBackToDatabaseWithoutDaemon(t *testing.T) {
	home := t.TempDir()
	t.Setenv("AIMESSAGE_HOME", home)
	t.Setenv("AIMESSAGE_CAPTURE", "")
	t.Setenv("AIMESSAGE_SESSION", "")
	out := run(t, "stop", `{"session_id":"plain"}`)
	if !strings.Contains(out, `"decision":"block"`) {
		t.Fatalf("direct stop reminder missing: %q", out)
	}
}

func TestStatuslineText(t *testing.T) {
	got := StatuslineText([]byte(`{"rate_limits":{"five_hour":{"used_percentage":42},"seven_day":{"used_percentage":100.4}}}`))
	if got != "5h 58% left · week 0% left" {
		t.Fatalf("got %q", got)
	}
	if StatuslineText([]byte(`{}`)) != "" {
		t.Fatal("no limits should print nothing")
	}
}

func TestRecallOutputAnnouncesRecallToClaude(t *testing.T) {
	text := "<memory>\n- [Decision #7] keep vim keys\n</memory>"
	var got struct {
		SystemMessage string `json:"systemMessage"`
		Hook          struct {
			Name    string `json:"hookEventName"`
			Context string `json:"additionalContext"`
		} `json:"hookSpecificOutput"`
	}
	out := recallOutput(text, []byte(`{"hook_event_name":"UserPromptSubmit","prompt":"hi there"}`))
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not JSON: %q", out)
	}
	if got.SystemMessage != "memory: 1 item recalled (#7)" || got.Hook.Name != "UserPromptSubmit" || got.Hook.Context != text {
		t.Fatalf("%+v", got)
	}
	// Other agents, and payloads without an event name, keep the plain text.
	for _, body := range []string{`{"prompt":"hi there"}`, `{"hook_event_name":"Stop"}`, ``} {
		if out := recallOutput(text, []byte(body)); out != text {
			t.Fatalf("%q changed the text: %q", body, out)
		}
	}
}
