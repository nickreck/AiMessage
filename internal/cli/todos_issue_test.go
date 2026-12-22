package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"

	"github.com/nickreck/guild/internal/ipc"
	"github.com/nickreck/guild/internal/paths"
)

// todoIssueDaemon serves GET /v1/todos (one to-do, 3a1f…) and POST /v1/todos/{id}/issue on a
// fresh GUILD_HOME, answering the issue call with status and reply. It returns the ids posted to.
func todoIssueDaemon(t *testing.T, status int, reply string) func() []string {
	t.Helper()
	home, err := os.MkdirTemp("", "g") // short: a socket path has a length limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("GUILD_HOME", home)
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	ln, err := ipc.Listen(paths.Socket())
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var posted []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/todos", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"todos": []map[string]any{{"id": "3a1f0000-aaaa", "title": "Fix the login"}}})
	})
	mux.HandleFunc("POST /v1/todos/{id}/issue", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		posted = append(posted, r.PathValue("id"))
		mu.Unlock()
		w.WriteHeader(status)
		_, _ = io.WriteString(w, reply)
	})
	srv := &http.Server{Handler: mux}
	go srv.Serve(ln)
	t.Cleanup(func() { srv.Close() })
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), posted...)
	}
}

// stdoutOf runs f and returns what it printed.
func stdoutOf(t *testing.T, f func() error) (string, error) {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = w
	t.Cleanup(func() { os.Stdout = old })
	runErr := f()
	w.Close()
	os.Stdout = old
	out, _ := io.ReadAll(r)
	r.Close()
	return string(out), runErr
}

func TestTodosIssueCreatesTheIssueAndPrintsItsURL(t *testing.T) {
	posted := todoIssueDaemon(t, http.StatusOK, `{"id":"3a1f0000-aaaa","title":"Fix the login","issue_number":41,"issue_url":"https://github.com/o/r/issues/41","issue_state":"OPEN","done":false,"created_at":"2026-12-20T00:00:00Z"}`)
	out, err := stdoutOf(t, func() error { return todosCmd([]string{"--all", "issue", "3a1f"}) })
	if err != nil {
		t.Fatal(err)
	}
	if got := posted(); len(got) != 1 || got[0] != "3a1f0000-aaaa" {
		t.Fatalf("posted to %q", got)
	}
	if strings.TrimSpace(out) != "created GitHub issue #41: https://github.com/o/r/issues/41" {
		t.Fatalf("printed %q", out)
	}
}

func TestTodosIssueReportsTheDaemonsRefusal(t *testing.T) {
	todoIssueDaemon(t, http.StatusConflict, `{"error":"this to-do already has GitHub issue #41"}`)
	_, err := stdoutOf(t, func() error { return todosCmd([]string{"--all", "issue", "3a1f"}) })
	if err == nil || !strings.Contains(err.Error(), "already has GitHub issue #41") {
		t.Fatalf("got %v", err)
	}
}

func TestTodosIssueNeedsAnID(t *testing.T) {
	posted := todoIssueDaemon(t, http.StatusOK, `{}`)
	if err := todosCmd([]string{"--all", "issue"}); err == nil {
		t.Fatal("issue without an ID must be a usage error")
	}
	if got := posted(); len(got) != 0 {
		t.Fatalf("posted to %q", got)
	}
}
