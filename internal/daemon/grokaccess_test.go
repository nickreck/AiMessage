//go:build integration

package daemon

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// refusingGrok is a Grok Build that refuses the account on every one-shot prompt.
const refusingGrok = `#!/bin/sh
case "$1" in
--version) echo "grok 1.0"; exit 0;;
models) printf 'Default model: grok-4\n- grok-4 (default)\n'; exit 0;;
-p) echo "$2" >> "$GUILD_HOME/grok-print.log"
    echo "Invalid params: Permission Denied: Grok Build isn't available for this account yet." >&2; exit 1;;
esac
`

// cursorStub is a Cursor Agent, a program of its own. A one-shot prompt is answered by what it
// asks for; any other launch logs its argv to $GUILD_HOME/cursor.log and idles.
const cursorStub = `#!/bin/sh
case "$1" in
--version) echo "cursor 1.0"; exit 0;;
models) printf 'Available models\n\nauto - Auto (default)\ncomposer-2.5 - Composer 2.5\n'; exit 0;;
-p) echo "$2" >> "$GUILD_HOME/cursor-print.log"
    case "$2" in
    *JSON*) echo '{"background":"#101010","foreground":"#f0f0f0","accent":"#3366ff","warning":"#ffaa00","danger":"#ff3333","muted":"#888888"}';;
    *"pull request"*) printf 'Title from cursor\n\nBody from cursor\n';;
    *) echo 'SUMMARY from cursor';;
    esac
    exit 0;;
esac
echo "$@" >> "$GUILD_HOME/cursor.log"
echo ready
sleep 60
`

// withCursor installs a distinct Cursor Agent in the harness and, with refusingGrok, makes
// Grok Build refuse every one-shot prompt.
func withCursor(t *testing.T, h *harness, refuse bool) {
	t.Helper()
	bin := filepath.Join(h.home, "bin")
	cursor := filepath.Join(bin, agents.CursorBin)
	if err := os.WriteFile(cursor, []byte(cursorStub), 0o755); err != nil {
		t.Fatal(err)
	}
	if refuse {
		if err := os.WriteFile(filepath.Join(bin, "grok"), []byte(refusingGrok), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GUILD_CURSOR_BIN", cursor)
	isolateAgents(t)
}

func readHome(t *testing.T, h *harness, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.home, name))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func (h *harness) refuseGrok() {
	h.t.Helper()
	if err := h.srv.sess.GrokAccess.RecordRefusal(); err != nil {
		h.t.Fatal(err)
	}
}

func modelIDs(list ModelList, tool string) []string {
	var ids []string
	for _, m := range list.Models {
		if m.Tool == tool {
			ids = append(ids, m.ID)
		}
	}
	return ids
}

func TestModelsListCursorsWhileGrokBuildRefuses(t *testing.T) {
	h := newHarness(t)
	withCursor(t, h, false)
	var list ModelList
	h.want(200, "GET", "/v1/models", nil, &list)
	if got := strings.Join(modelIDs(list, agents.Grok), ","); got != "grok-4,grok-3" {
		t.Fatalf("grok models before a refusal: %s", got)
	}
	h.refuseGrok()
	h.want(200, "GET", "/v1/models", nil, &list)
	if got := strings.Join(modelIDs(list, agents.Grok), ","); got != "auto,composer-2.5" {
		t.Fatalf("grok models while refused: %s", got)
	}
}

func TestModelsKeepGrokBuildsWhenCursorIsTheSameProgram(t *testing.T) {
	h := newHarness(t)
	same := filepath.Join(t.TempDir(), agents.CursorBin)
	if err := os.Symlink(filepath.Join(h.home, "bin", "grok"), same); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GUILD_CURSOR_BIN", same)
	isolateAgents(t)
	h.refuseGrok()
	var list ModelList
	h.want(200, "GET", "/v1/models", nil, &list)
	if got := strings.Join(modelIDs(list, agents.Grok), ","); got != "grok-4,grok-3" {
		t.Fatalf("grok models: %s", got)
	}
}

func TestRoutingSendsCursorModelsToGrokWhileRefused(t *testing.T) {
	h := newHarness(t)
	withCursor(t, h, false)
	cfg := configOf(h.srv.store)
	if got := h.srv.routingAvailability(cfg).Tool("composer-2.5"); got != agents.Claude {
		t.Fatalf("before a refusal composer-2.5 went to %q", got)
	}
	h.refuseGrok()
	if got := h.srv.routingAvailability(cfg).Tool("composer-2.5"); got != agents.Grok {
		t.Fatalf("while refused composer-2.5 went to %q", got)
	}
}

func TestGrokSessionWhileRefusedStartsOnCursor(t *testing.T) {
	h := newHarness(t)
	withCursor(t, h, false)
	h.refuseGrok()
	var row sessions.Row
	h.want(200, "POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: agents.Grok, Prompt: "hello cursor", Name: "t"}, &row)
	waitFor(t, "the prompt on Cursor Agent", func() bool { return strings.Contains(readHome(t, h, "cursor.log"), "hello cursor") })
	if strings.Contains(readHome(t, h, "argv.log"), "hello cursor") {
		t.Fatalf("Grok Build was started too: %s", readHome(t, h, "argv.log"))
	}
	rec, err := h.srv.store.GetSession(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rec.AgentCLI != agents.CursorBin {
		t.Fatalf("agent_cli = %q", rec.AgentCLI)
	}
}

func TestSummarizeFallsBackToCursorWhenGrokBuildRefuses(t *testing.T) {
	h := newHarness(t)
	withCursor(t, h, true)
	if err := os.Remove(filepath.Join(h.home, "bin", "claude")); err != nil {
		t.Fatal(err)
	}
	cfg := configOf(h.srv.store)
	cfg.ClaudePath = ""
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	isolateAgents(t)
	out, err := h.srv.summarize("sum this up")
	if err != nil || strings.TrimSpace(out) != "SUMMARY from cursor" {
		t.Fatalf("summarize = %q, %v", out, err)
	}
	if !strings.Contains(readHome(t, h, "grok-print.log"), "sum this up") {
		t.Fatal("Grok Build was not tried first")
	}
	if !h.srv.sess.GrokAccess.Refused() {
		t.Fatal("the refusal was not recorded")
	}
}

func TestShipTextFallsBackToCursorWhenGrokBuildRefuses(t *testing.T) {
	h := newHarness(t)
	withCursor(t, h, true)
	dir := gitRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	rec := store.Session{ID: "s-ship", Name: "ship", Tool: agents.Grok, RepoPath: dir, StartedAt: time.Now(), StateAt: time.Now()}
	if err := h.srv.store.SaveSession(rec); err != nil {
		t.Fatal(err)
	}
	var text struct{ Title, Body string }
	h.want(200, "POST", "/v1/sessions/s-ship/ship/text", nil, &text)
	if text.Title != "Title from cursor" || text.Body != "Body from cursor" {
		t.Fatalf("ship text %+v", text)
	}
	if !strings.Contains(readHome(t, h, "grok-print.log"), "pull request") {
		t.Fatal("Grok Build was not tried first")
	}
}

func TestThemeFromCursorWhileGrokBuildRefuses(t *testing.T) {
	h := newHarness(t)
	withCursor(t, h, true)
	h.refuseGrok()
	var sc config.Scheme
	h.want(200, "POST", "/v1/schemes/describe", map[string]string{"prompt": "dusk", "tool": agents.Grok}, &sc)
	if sc.Accent != "#3366ff" {
		t.Fatalf("scheme %+v", sc)
	}
	if got := readHome(t, h, "grok-print.log"); got != "" {
		t.Fatalf("Grok Build ran while refused: %q", got)
	}
	if !strings.Contains(readHome(t, h, "cursor-print.log"), "dusk") {
		t.Fatal("Cursor Agent was not asked")
	}
}
