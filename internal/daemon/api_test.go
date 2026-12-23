//go:build integration

package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/grokaccess"
	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/recap"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/skills"
	"github.com/nickreck/guild/internal/store"
)

// fakeAgent is a shell script that identifies as claude or grok, logs every
// launch's argv to $GUILD_HOME/argv.log, and then idles. A prompt that
// contains EXIT0 or EXIT3 makes it exit with that status.
const fakeAgent = `#!/bin/sh
case "$1" in
--version) echo "%[1]s 1.0"; exit 0;;
--help) echo "--model 'opus' %[1]s"; exit 0;;
auth) echo '{"loggedIn":true}'; exit 0;;
models) printf 'Default model: grok-4\n- grok-4 (default)\n- grok-3\n'; exit 0;;
esac
echo "$@" >> "$GUILD_HOME/argv.log"
case "$*" in
*EXIT0*) exit 0;;
*EXIT3*) exit 3;;
*LIMIT*) case "$*" in *haiku*) ;; *) echo "Claude usage limit reached. Your limit will reset at 5pm."; exit 1;; esac;;
esac
echo ready
sleep 60
`

type harness struct {
	t    *testing.T
	srv  *Server
	http *httptest.Server
	home string

	lastBody string // body of the last call, for failure messages
}

// newHarness starts the API on httptest with a temp GUILD_HOME and fake
// claude and grok binaries on PATH, and records their paths in the config.
// isolateAgents drops the process-wide cache of found agent binaries and their
// model lists. A test that sets its own PATH calls it right after, or it would
// see a binary an earlier test found on a wider PATH (the cache lives for a
// minute), which made results depend on test order.
func isolateAgents(t *testing.T) {
	t.Helper()
	agents.ForgetCached()
	t.Cleanup(agents.ForgetCached)
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GUILD_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("GUILD_EMBEDDER", "hash")
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"claude", "grok"} {
		script := strings.ReplaceAll(fakeAgent, "%[1]s", name)
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	isolateAgents(t)
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(paths.DB())
	if err != nil {
		t.Fatal(err)
	}
	mem, err := memory.Open(paths.MemoryDB())
	if err != nil {
		t.Fatal(err)
	}
	trackMemory(mem, st)
	bus := events.New()
	srv := &Server{store: st, bus: bus, mem: mem, quit: make(chan struct{}), loopDone: make(chan struct{}), stopped: make(chan struct{}), sess: sessions.New(st, bus, "guild"), secrets: skills.NewMemStore()}
	srv.sess.GrokAccess = grokaccess.New(st, time.Now)
	cfg, _ := st.LoadConfig()
	cfg.ClaudePath = filepath.Join(bin, "claude")
	cfg.GrokPath = filepath.Join(bin, "grok")
	cfg.SessionView = "terminal" // the fake agents speak to a terminal; chat tests opt in
	if err := st.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	srv.routes(mux)
	h := &harness{t: t, srv: srv, http: httptest.NewServer(mux), home: home}
	t.Cleanup(func() {
		h.http.Close()
		srv.triages.stop()
		srv.issueTasks.stop()
		srv.deploys.stop()
		srv.sess.Shutdown()
		_ = mem.Close()
		_ = st.Close()
	})
	return h
}

// call sends a JSON request and decodes the JSON reply into out (if non-nil).
func (h *harness) call(method, path string, body any, out any) int {
	h.t.Helper()
	var rd *bytes.Reader
	if body == nil {
		rd = bytes.NewReader(nil)
	} else {
		raw, _ := json.Marshal(body)
		rd = bytes.NewReader(raw)
	}
	req, _ := http.NewRequest(method, h.http.URL+path, rd)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	h.lastBody = string(raw)
	if out != nil {
		_ = json.Unmarshal(raw, out)
	}
	return resp.StatusCode
}

func (h *harness) want(code int, method, path string, body any, out any) {
	h.t.Helper()
	if got := h.call(method, path, body, out); got != code {
		h.t.Fatalf("%s %s: status %d, want %d: %s", method, path, got, code, h.lastBody)
	}
}

func (h *harness) newSession(prompt string) sessions.Row {
	h.t.Helper()
	var row sessions.Row
	h.want(200, "POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: prompt, Name: "t"}, &row)
	return row
}

func (h *harness) config() map[string]any {
	h.t.Helper()
	var cfg map[string]any
	h.want(200, "GET", "/v1/settings", nil, &cfg)
	return cfg
}

// gitRepo makes a repo with one commit and a gitignored .env file.
func gitRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	run("init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, ".gitignore"), []byte(".env\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a"), 0o644)
	os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1"), 0o644)
	run("add", ".")
	run("commit", "-q", "-m", "init")
	return dir
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func TestHealthAndOpenAPI(t *testing.T) {
	h := newHarness(t)
	var out map[string]any
	h.want(200, "GET", "/v1/health", nil, &out)
	if out["ok"] != true || out["api_version"].(float64) != 1 {
		t.Fatalf("%v", out)
	}
	var doc map[string]any
	h.want(200, "GET", "/v1/openapi.json", nil, &doc)
	if doc["openapi"] == nil {
		t.Fatalf("%v", doc)
	}
}

func TestSettingsRoundTrip(t *testing.T) {
	h := newHarness(t)
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "notify", Value: "false"}, nil)
	if h.config()["notify"] != false {
		t.Fatal("notify not saved")
	}
	h.want(400, "POST", "/v1/settings", SettingRequest{Key: "nope", Value: "1"}, nil)
	h.want(400, "POST", "/v1/settings", SettingRequest{Key: "notify", Value: "maybe"}, nil)
}

func TestSessionResize(t *testing.T) {
	h := newHarness(t)
	row := h.newSession("hello")
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/resize", ResizeRequest{Cols: 100, Rows: 30}, nil)
	h.want(400, "POST", "/v1/sessions/"+row.ID+"/resize", ResizeRequest{Cols: 0, Rows: 30}, nil)
	h.want(400, "POST", "/v1/sessions/"+row.ID+"/resize", ResizeRequest{Cols: 100, Rows: -1}, nil)
	h.want(404, "POST", "/v1/sessions/nope/resize", ResizeRequest{Cols: 100, Rows: 30}, nil)
}

func TestDefaultModel(t *testing.T) {
	h := newHarness(t)
	h.want(400, "POST", "/v1/models/default", DefaultModelRequest{}, nil)
	var cfg map[string]any
	h.want(200, "POST", "/v1/models/default", DefaultModelRequest{Model: "sonnet"}, &cfg)
	if cfg["model"] != "sonnet" {
		t.Fatalf("%v", cfg)
	}
	if got := h.config(); got["model"] != "sonnet" {
		t.Fatalf("not persisted: %v", got["model"])
	}
}

func TestActiveRepo(t *testing.T) {
	h := newHarness(t)
	dir := gitRepo(t)
	var added RepoAddReply
	h.want(200, "POST", "/v1/repos", RepoAddRequest{Path: dir}, &added)
	if added.Name != "proj" {
		t.Fatalf("%+v", added)
	}
	h.want(400, "POST", "/v1/repos/active", ActiveRepoRequest{Name: "ghost"}, nil)
	var out map[string]string
	h.want(200, "POST", "/v1/repos/active", ActiveRepoRequest{Name: "proj"}, &out)
	if out["active"] != "proj" {
		t.Fatalf("%v", out)
	}
	var list RepoList
	h.want(200, "GET", "/v1/repos", nil, &list)
	if list.Active != "proj" || len(list.Repos) != 1 {
		t.Fatalf("%+v", list)
	}
	var br struct {
		Branches []string `json:"branches"`
		Default  string   `json:"default"`
	}
	h.want(200, "GET", "/v1/repos/proj/branches", nil, &br)
	if br.Default != "main" {
		t.Fatalf("%+v", br)
	}
	h.want(404, "GET", "/v1/repos/ghost/branches", nil, nil)
	// Removing the active repo clears the active selection.
	h.want(200, "DELETE", "/v1/repos/proj", nil, nil)
	h.want(200, "GET", "/v1/repos", nil, &list)
	if list.Active != "" || len(list.Repos) != 0 {
		t.Fatalf("%+v", list)
	}
	h.want(200, "POST", "/v1/repos/active", ActiveRepoRequest{}, nil)
	h.want(400, "POST", "/v1/repos", RepoAddRequest{Path: t.TempDir()}, nil)
}

func TestTodoUpdate(t *testing.T) {
	h := newHarness(t)
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "write tests", Repo: "api"}, &td)
	if td.ID == "" {
		t.Fatal("no id")
	}
	done := true
	notes := "soon"
	var got store.Todo
	h.want(200, "POST", "/v1/todos/"+td.ID, TodoChange{Done: &done, Notes: &notes}, &got)
	if !got.Done || got.Notes != "soon" || got.Title != "write tests" || got.Repo != "api" {
		t.Fatalf("partial update changed other fields: %+v", got)
	}
	title := "renamed"
	h.want(200, "POST", "/v1/todos/"+td.ID, TodoChange{Title: &title}, &got)
	if got.Title != "renamed" || !got.Done {
		t.Fatalf("%+v", got)
	}
	h.want(404, "POST", "/v1/todos/ghost", TodoChange{Title: &title}, nil)
	var list struct {
		Todos []store.Todo `json:"todos"`
	}
	h.want(200, "GET", "/v1/todos?repo=api", nil, &list)
	if len(list.Todos) != 1 {
		t.Fatalf("%+v", list)
	}
	h.want(200, "DELETE", "/v1/todos/"+td.ID, nil, nil)
	h.want(200, "GET", "/v1/todos", nil, &list)
	if len(list.Todos) != 0 {
		t.Fatalf("%+v", list)
	}
}

func TestToolsSetRemoveCheck(t *testing.T) {
	h := newHarness(t)
	var list struct {
		Tools []struct {
			Name string `json:"name"`
			Path string `json:"path"`
			Auth bool   `json:"authenticated"`
		} `json:"tools"`
	}
	h.want(200, "GET", "/v1/tools", nil, &list)
	if len(list.Tools) != 2 || list.Tools[0].Path == "" || !list.Tools[0].Auth {
		t.Fatalf("%+v", list)
	}
	var chk struct {
		Path          string `json:"path"`
		Authenticated bool   `json:"authenticated"`
	}
	h.want(200, "POST", "/v1/tools/claude/check", nil, &chk)
	if chk.Path == "" || !chk.Authenticated {
		t.Fatalf("%+v", chk)
	}
	h.want(200, "POST", "/v1/tools/check", map[string]string{"tool": "grok"}, &chk)
	if !strings.HasSuffix(chk.Path, "grok") {
		t.Fatalf("%+v", chk)
	}
	h.want(400, "POST", "/v1/tools/bogus/check", nil, nil)

	var cfg map[string]any
	h.want(200, "POST", "/v1/tools/claude/set", ToolSetRequest{Field: "args", Value: "--verbose --x"}, &cfg)
	if args, _ := cfg["claude_args"].([]any); len(args) != 2 {
		t.Fatalf("%v", cfg["claude_args"])
	}
	h.want(200, "POST", "/v1/tools/grok/set", ToolSetRequest{Field: "fallback", Value: "grok-3"}, &cfg)
	if cfg["grok_fallback"] != "grok-3" {
		t.Fatalf("%v", cfg["grok_fallback"])
	}
	h.want(200, "POST", "/v1/tools/claude/set", ToolSetRequest{Field: "path", Value: "/x/claude"}, &cfg)
	if cfg["claude_path"] != "/x/claude" {
		t.Fatalf("%v", cfg["claude_path"])
	}
	h.want(400, "POST", "/v1/tools/claude/set", ToolSetRequest{Field: "color", Value: "x"}, nil)
	h.want(400, "POST", "/v1/tools/bogus/set", ToolSetRequest{Field: "path", Value: "x"}, nil)

	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "tools", Value: "claude,grok"}, nil)
	h.want(200, "POST", "/v1/tools/grok/remove", nil, &cfg)
	if got, _ := cfg["tools"].([]any); len(got) != 1 || got[0] != "claude" {
		t.Fatalf("tools %v", cfg["tools"])
	}
	for _, tl := range cfg["tools"].([]any) {
		if tl == "grok" {
			t.Fatalf("grok still enabled: %v", cfg["tools"])
		}
	}
	h.want(400, "POST", "/v1/tools/bogus/remove", nil, nil)
}

func TestSchemeUse(t *testing.T) {
	h := newHarness(t)
	var out struct {
		Schemes []struct {
			Name string `json:"name"`
		} `json:"schemes"`
		Active string `json:"active"`
	}
	h.want(200, "GET", "/v1/schemes", nil, &out)
	if len(out.Schemes) < 2 {
		t.Fatalf("%+v", out)
	}
	name := out.Schemes[1].Name
	h.want(200, "POST", "/v1/schemes/use", map[string]string{"name": name}, &out)
	if out.Active != name {
		t.Fatalf("%+v", out)
	}
	h.want(400, "POST", "/v1/schemes/use", map[string]string{"name": "ghost"}, nil)
	if h.config()["active_scheme"] != name {
		t.Fatal("not persisted")
	}
	// Built-in names cannot be overwritten, and names are required.
	h.want(400, "POST", "/v1/schemes", map[string]string{"name": "night", "background": "#000000", "foreground": "#ffffff", "accent": "#00ff00", "warning": "#ffff00", "danger": "#ff0000", "muted": "#888888"}, nil)
	h.want(400, "POST", "/v1/schemes", map[string]string{"name": "", "background": "#000000"}, nil)
	// Deleting the active custom scheme falls back to system.
	h.want(200, "POST", "/v1/schemes", map[string]string{"name": "mine", "background": "#000000", "foreground": "#ffffff", "accent": "#00ff00", "warning": "#ffff00", "danger": "#ff0000", "muted": "#888888"}, nil)
	h.want(200, "POST", "/v1/schemes/use", map[string]string{"name": "mine"}, nil)
	h.want(200, "DELETE", "/v1/schemes/mine", nil, nil)
	if h.config()["active_scheme"] != "system" {
		t.Fatalf("active scheme %v", h.config()["active_scheme"])
	}
}

func TestMeetingsImportListClear(t *testing.T) {
	h := newHarness(t)
	start := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	var out map[string]int
	h.want(200, "POST", "/v1/meetings/import", map[string]any{"meetings": []store.Meeting{
		{Title: "standup", Start: start, End: start.Add(15 * time.Minute)},
		{Title: "review", Start: start.Add(time.Hour), End: start.Add(2 * time.Hour), Repo: "api"},
	}}, &out)
	if out["imported"] != 2 {
		t.Fatalf("%v", out)
	}
	var list struct {
		Meetings []store.Meeting `json:"meetings"`
	}
	h.want(200, "GET", "/v1/meetings", nil, &list)
	if len(list.Meetings) != 2 || list.Meetings[0].ID == "" {
		t.Fatalf("%+v", list)
	}
	// The same meetings again, without ids, replace themselves.
	h.want(200, "POST", "/v1/meetings/import", map[string]any{"meetings": []store.Meeting{
		{Title: " Standup ", Start: start, End: start.Add(15 * time.Minute), Repo: "web"},
		{Title: "review", Start: start.Add(time.Hour), End: start.Add(2 * time.Hour), Repo: "api"},
		{Title: "review", Start: start.Add(time.Hour), End: start.Add(2 * time.Hour), Repo: "api"},
	}}, &out)
	h.want(200, "GET", "/v1/meetings", nil, &list)
	if len(list.Meetings) != 2 {
		t.Fatalf("re-import duplicated: %+v", list)
	}
	h.want(400, "POST", "/v1/meetings/import", "not an object", nil)
	h.want(200, "DELETE", "/v1/meetings", nil, nil)
	h.want(200, "GET", "/v1/meetings", nil, &list)
	if len(list.Meetings) != 0 {
		t.Fatalf("%+v", list)
	}
}

func TestSessionLifecycleAndHistory(t *testing.T) {
	h := newHarness(t)
	row := h.newSession("hello")
	if row.Status != sessions.StatusWorking {
		t.Fatalf("%+v", row.Status)
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/rename", map[string]string{"name": "fresh"}, nil)
	var got sessions.Row
	h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
	if got.Name != "fresh" {
		t.Fatalf("%+v", got.Name)
	}
	h.want(404, "GET", "/v1/sessions/ghost", nil, nil)

	h.want(200, "POST", "/v1/sessions/"+row.ID+"/kill", nil, nil)
	h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
	if got.Status != sessions.StatusStopped {
		t.Fatalf("kill: %s", got.Status)
	}
	var list sessions.Row
	_ = list
	var open SessionList
	h.want(200, "GET", "/v1/sessions", nil, &open)
	if len(open.Sessions) != 1 {
		t.Fatalf("killed session should stay listed: %+v", open)
	}

	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	h.want(200, "GET", "/v1/sessions", nil, &open)
	if len(open.Sessions) != 0 {
		t.Fatalf("closed session still listed")
	}
	var hist struct {
		Sessions []store.Session `json:"sessions"`
	}
	h.want(200, "GET", "/v1/history", nil, &hist)
	if len(hist.Sessions) != 1 || !hist.Sessions[0].Closed {
		t.Fatalf("%+v", hist)
	}

	h.want(200, "POST", "/v1/history/"+row.ID+"/reopen", nil, &got)
	if got.Closed || got.Status != sessions.StatusWorking {
		t.Fatalf("reopen: %+v", got.Session)
	}
	h.want(200, "GET", "/v1/sessions", nil, &open)
	if len(open.Sessions) != 1 {
		t.Fatalf("reopened session not listed")
	}
	h.want(400, "POST", "/v1/history/ghost/reopen", nil, nil)
}

func TestDeleteSessionAndHistory(t *testing.T) {
	h := newHarness(t)
	a := h.newSession("one")
	h.want(200, "DELETE", "/v1/sessions/"+a.ID, nil, nil)
	h.want(404, "GET", "/v1/sessions/"+a.ID, nil, nil)
	time.Sleep(100 * time.Millisecond) // a late exit watcher must not resurrect it
	h.want(404, "GET", "/v1/sessions/"+a.ID, nil, nil)

	b := h.newSession("two")
	h.want(200, "POST", "/v1/sessions/"+b.ID+"/close", nil, nil)
	h.want(200, "DELETE", "/v1/history/"+b.ID, nil, nil)
	var hist struct {
		Sessions []store.Session `json:"sessions"`
	}
	h.want(200, "GET", "/v1/history", nil, &hist)
	if len(hist.Sessions) != 0 {
		t.Fatalf("%+v", hist)
	}
	c := h.newSession("three")
	h.want(200, "POST", "/v1/sessions/"+c.ID+"/remove", nil, nil)
	h.want(404, "GET", "/v1/sessions/"+c.ID, nil, nil)
}

func TestExitStatuses(t *testing.T) {
	h := newHarness(t)
	ok := h.newSession("EXIT0")
	bad := h.newSession("EXIT3")
	status := func(id string) string {
		var r sessions.Row
		h.call("GET", "/v1/sessions/"+id, nil, &r)
		return r.Status
	}
	waitFor(t, "finished", func() bool { return status(ok.ID) == sessions.StatusFinished })
	waitFor(t, "stopped", func() bool { return status(bad.ID) == sessions.StatusStopped })
}

func (h *harness) argvLog() string {
	b, _ := os.ReadFile(filepath.Join(h.home, "argv.log"))
	return string(b)
}

func TestRetryUsesFallbackModel(t *testing.T) {
	h := newHarness(t)
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "claude_fallback", Value: "haiku"}, nil)
	row := h.newSession("EXIT3")
	waitFor(t, "stopped", func() bool {
		var r sessions.Row
		h.call("GET", "/v1/sessions/"+row.ID, nil, &r)
		return r.Status == sessions.StatusStopped
	})
	var again sessions.Row
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/retry", nil, &again)
	if again.Model != "haiku" || again.Status != sessions.StatusWorking {
		t.Fatalf("%+v", again.Session)
	}
	waitFor(t, "relaunch with fallback", func() bool { return strings.Contains(h.argvLog(), "--model haiku") })
}

func TestModelChangeSameToolAndHandoff(t *testing.T) {
	h := newHarness(t)
	row := h.newSession("work")
	var out sessions.Row
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/model", map[string]string{"model": "sonnet", "tool": "claude"}, &out)
	if out.Model != "sonnet" || out.Tool != "claude" || out.ProviderSession != row.ProviderSession {
		t.Fatalf("same tool keeps the conversation: %+v", out.Session)
	}
	// Switching tools asks for the handoff summary first.
	var conflict struct {
		Error   string `json:"error"`
		Summary string `json:"summary"`
	}
	h.want(409, "POST", "/v1/sessions/"+row.ID+"/model", map[string]string{"model": "grok-4", "tool": "grok"}, &conflict)
	if conflict.Error == "" {
		t.Fatal("expected a summary prompt")
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/model", map[string]any{"model": "grok-4", "tool": "grok", "confirm": true, "summary": "did X, next Y"}, &out)
	if out.Tool != "grok" || out.Model != "grok-4" || out.ProviderSession == row.ProviderSession {
		t.Fatalf("%+v", out.Session)
	}
	waitFor(t, "grok launched with the handoff", func() bool {
		log := h.argvLog()
		return strings.Contains(log, "did X, next Y") && strings.Contains(log, "--model grok-4")
	})
	// With summaries off, the switch needs no confirmation.
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "switch_summary", Value: "false"}, nil)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/model", map[string]string{"model": "opus", "tool": "claude"}, &out)
	if out.Tool != "claude" {
		t.Fatalf("%+v", out.Session)
	}
}

func TestNotificationsOnlyForUnviewedSessions(t *testing.T) {
	h := newHarness(t)
	a := h.newSession("a")
	b := h.newSession("b")
	ch, unsub := h.srv.bus.Subscribe()
	defer unsub()
	h.want(200, "POST", "/v1/viewing", map[string][]string{"ids": {a.ID}}, nil)
	h.want(200, "POST", "/v1/sessions/"+a.ID+"/state", map[string]string{"state": "waiting"}, nil)
	h.want(200, "POST", "/v1/sessions/"+b.ID+"/state", map[string]string{"state": "approval"}, nil)
	h.want(400, "POST", "/v1/sessions/"+b.ID+"/state", map[string]string{"state": "bogus"}, nil)
	var notified []string
	deadline := time.After(300 * time.Millisecond)
loop:
	for {
		select {
		case ev := <-ch:
			if ev.Type == "notify" {
				notified = append(notified, ev.Data.(map[string]string)["id"])
			}
		case <-deadline:
			break loop
		}
	}
	if len(notified) != 1 || notified[0] != b.ID {
		t.Fatalf("notified %v, want only %s", notified, b.ID)
	}
	// Notifications can be turned off entirely.
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "notify", Value: "false"}, nil)
	h.want(200, "POST", "/v1/sessions/"+b.ID+"/state", map[string]string{"state": "working"}, nil)
	h.want(200, "POST", "/v1/sessions/"+b.ID+"/state", map[string]string{"state": "waiting"}, nil)
	deadline = time.After(300 * time.Millisecond)
	for {
		select {
		case ev := <-ch:
			if ev.Type == "notify" {
				t.Fatal("notification sent with notify off")
			}
		case <-deadline:
			return
		}
	}
}

func TestRestoreOnDaemonStart(t *testing.T) {
	h := newHarness(t)
	row := h.newSession("keep me")
	// A second manager over the same store stands in for the next daemon start.
	h.srv.sess.Shutdown()
	next := sessions.New(h.srv.store, h.srv.bus, "guild")
	t.Cleanup(next.Shutdown)
	if err := next.Restore(); err != nil {
		t.Fatal(err)
	}
	got, err := next.Get(row.ID)
	if err != nil || got.Exited {
		t.Fatalf("restored session should be running: %+v %v", got, err)
	}
	if _, err := next.Attach(row.ID); err != nil {
		t.Fatalf("restored session has no process: %v", err)
	}
	// A closed session is not restored.
	if err := next.Close(row.ID); err != nil {
		t.Fatal(err)
	}
	third := sessions.New(h.srv.store, h.srv.bus, "guild")
	t.Cleanup(third.Shutdown)
	_ = third.Restore()
	if _, err := third.Attach(row.ID); err == nil {
		t.Fatal("closed session must not be restored")
	}
}

func TestWorktreeCopiesIgnoredFiles(t *testing.T) {
	h := newHarness(t)
	dir := gitRepo(t)
	h.want(200, "POST", "/v1/repos", RepoAddRequest{Path: dir}, nil)
	var row sessions.Row
	h.want(200, "POST", "/v1/sessions", sessions.CreateRequest{Repo: "proj", Tool: "claude", Model: "opus", Prompt: "go", Name: "wt"}, &row)
	if row.Worktree == "" || !strings.HasPrefix(row.Worktree, paths.Worktrees()) {
		t.Fatalf("worktree %q", row.Worktree)
	}
	env, err := os.ReadFile(filepath.Join(row.Worktree, ".env"))
	if err != nil || string(env) != "SECRET=1" {
		t.Fatalf("ignored file not copied into the worktree: %q %v", env, err)
	}

	var wts struct {
		Worktrees []worktreeRow `json:"worktrees"`
	}
	h.want(200, "GET", "/v1/worktrees", nil, &wts)
	if len(wts.Worktrees) != 1 || wts.Worktrees[0].Session == "" || !wts.Worktrees[0].Managed {
		t.Fatalf("%+v", wts)
	}
	// In use: refuse to remove.
	h.want(409, "POST", "/v1/worktrees/remove", map[string]any{"path": row.Worktree, "force": true}, nil)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	// Closing removes the session's worktree.
	if _, err := os.Stat(row.Worktree); err == nil {
		t.Fatal("worktree still on disk after the session closed")
	}
	h.want(404, "POST", "/v1/worktrees/remove", map[string]any{"path": row.Worktree, "force": true}, nil)
	// Reopening brings the worktree back from the branch.
	h.want(200, "POST", "/v1/history/"+row.ID+"/reopen", nil, nil)
	if _, err := os.Stat(filepath.Join(row.Worktree, ".git")); err != nil {
		t.Fatalf("reopen should recreate the worktree: %v", err)
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	h.want(404, "POST", "/v1/worktrees/remove", map[string]any{"path": "/nope"}, nil)
	h.want(200, "POST", "/v1/worktrees/prune", nil, nil)
}

func TestPreflightAndBudget(t *testing.T) {
	h := newHarness(t)
	dir := gitRepo(t)
	h.want(200, "POST", "/v1/repos", RepoAddRequest{Path: dir}, nil)
	var pre sessions.Preflight
	h.want(200, "POST", "/v1/sessions/preflight", sessions.CreateRequest{Repo: "proj", Branch: "main"}, &pre)
	if pre.OK {
		t.Fatalf("main is checked out in the repo, expected a conflict: %+v", pre)
	}
	h.want(200, "POST", "/v1/sessions/preflight", sessions.CreateRequest{Repo: "proj", NewBranch: true, Branch: "feat"}, &pre)
	if !pre.OK || pre.Branch != "feat" {
		t.Fatalf("%+v", pre)
	}
	h.want(400, "POST", "/v1/sessions/preflight", sessions.CreateRequest{Repo: "ghost"}, nil)
	var rep map[string]any
	h.want(200, "GET", "/v1/budget", nil, &rep)
	h.want(200, "POST", "/v1/budget/check", nil, &rep)
}

func TestBudgetBlocksCreateUntilConfirmed(t *testing.T) {
	h := newHarness(t)
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "monthly_budget.claude", Value: "1"}, nil)
	micros := int64(5_000_000)
	if err := h.srv.store.AddUsage(store.Usage{Tool: "claude", SessionID: "x", CostMicros: &micros, Classification: "estimated", At: time.Now(), DedupeKey: "k1"}); err != nil {
		t.Fatal(err)
	}
	var body ErrorBody
	h.want(409, "POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "x"}, &body)
	if body.BudgetWarning == "" {
		t.Fatalf("%+v", body)
	}
	h.want(200, "POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "x", ConfirmBudget: true}, nil)
}

func TestPromptsAndShellHistory(t *testing.T) {
	h := newHarness(t)
	var p store.Prompt
	h.want(200, "POST", "/v1/prompts", store.Prompt{Title: "t", Body: "b"}, &p)
	var list struct {
		Prompts []store.Prompt `json:"prompts"`
	}
	h.want(200, "GET", "/v1/prompts", nil, &list)
	if len(list.Prompts) != 1 {
		t.Fatalf("%+v", list)
	}
	h.want(200, "DELETE", "/v1/prompts/"+p.ID, nil, nil)
	h.want(200, "POST", "/v1/shell/history", map[string]string{"line": "ls"}, nil)
	h.want(400, "POST", "/v1/shell/history", map[string]string{"line": " "}, nil)
	var hist struct {
		Lines []string `json:"lines"`
	}
	h.want(200, "GET", "/v1/shell/history", nil, &hist)
	if len(hist.Lines) != 1 {
		t.Fatalf("%+v", hist)
	}
}

func TestModelsFromFakeAgents(t *testing.T) {
	h := newHarness(t)
	var out ModelList
	h.want(200, "GET", "/v1/models", nil, &out)
	if len(out.Models) == 0 {
		t.Fatalf("%+v", out)
	}
	h.want(200, "POST", "/v1/models/refresh", nil, &out)
}

func TestIssueValidation(t *testing.T) {
	h := newHarness(t)
	h.want(400, "POST", "/v1/issues", map[string]string{"body": "x"}, nil)
	h.want(400, "POST", "/v1/issues", map[string]any{"title": "t", "body": "b", "images": []string{"/nope.png"}}, nil)
}

func TestUnknownRouteAndMethod(t *testing.T) {
	h := newHarness(t)
	h.want(404, "GET", "/v1/nothing", nil, nil)
	h.want(405, "PUT", "/v1/sessions", nil, nil)
}

func TestDoctorAndUpdateRoutes(t *testing.T) {
	h := newHarness(t)
	var d map[string]string
	h.want(200, "GET", "/v1/doctor", nil, &d)
	if d["report"] == "" {
		t.Fatalf("%v", d)
	}
}

// fakeClock is a clock the test moves by hand. The daemon's tick loop reads it
// too, so it is guarded by a mutex.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func TestViewingReplacesTheSet(t *testing.T) {
	h := newHarness(t)
	clk := &fakeClock{t: time.Now()}
	h.srv.sess.SetClock(clk.Now)
	a := h.newSession("a")
	b := h.newSession("b")
	ch, unsub := h.srv.bus.Subscribe()
	defer unsub()
	status := func(id string) string {
		var got sessions.Row
		h.want(200, "GET", "/v1/sessions/"+id, nil, &got)
		return got.Status
	}
	// drain returns the ids of the notify events published so far.
	drain := func() []string {
		var got []string
		for {
			select {
			case ev := <-ch:
				if ev.Type == "notify" {
					got = append(got, ev.Data.(map[string]string)["id"])
				}
			default:
				return got
			}
		}
	}
	// step moves the clock on one second, re-posts the sessions on screen (a
	// viewing entry expires after 4s of clock time, as the app's repeats keep
	// it fresh), and ticks. The settle delay is measured on the fake clock, so
	// no real time passes.
	step := func(onScreen []string) {
		clk.Advance(time.Second)
		h.want(200, "POST", "/v1/viewing", map[string][]string{"ids": onScreen}, nil)
		h.srv.sess.Tick()
	}
	h.want(200, "POST", "/v1/viewing", map[string][]string{"ids": {a.ID, b.ID}}, nil)
	h.want(200, "POST", "/v1/viewing", map[string][]string{"ids": {b.ID}}, nil) // a is no longer on screen
	h.want(200, "POST", "/v1/sessions/"+a.ID+"/state", map[string]string{"state": "waiting"}, nil)
	h.want(200, "POST", "/v1/sessions/"+b.ID+"/state", map[string]string{"state": "waiting"}, nil)
	drain()
	for i := 0; i < 30 && (status(a.ID) != sessions.StatusWaiting || status(b.ID) != sessions.StatusWaiting); i++ {
		step([]string{b.ID})
	}
	if status(a.ID) != sessions.StatusWaiting || status(b.ID) != sessions.StatusWaiting {
		t.Fatalf("sessions never settled to waiting: a=%s b=%s", status(a.ID), status(b.ID))
	}
	if got := drain(); len(got) != 1 || got[0] != a.ID {
		t.Fatalf("notified %v, want only %s", got, a.ID)
	}
	h.want(200, "POST", "/v1/viewing", map[string][]string{"ids": {}}, nil) // nothing on screen
	h.want(200, "POST", "/v1/sessions/"+b.ID+"/state", map[string]string{"state": "working"}, nil)
	h.want(200, "POST", "/v1/sessions/"+b.ID+"/state", map[string]string{"state": "approval"}, nil)
	if got := drain(); len(got) != 1 || got[0] != b.ID {
		t.Fatalf("notified %v, want only %s", got, b.ID)
	}
}

// The state route takes in-flight counts alone, or with a state, and refuses
// an unknown kind or an empty body.
func TestSessionStateTakesInflight(t *testing.T) {
	h := newHarness(t)
	a := h.newSession("a")
	path := "/v1/sessions/" + a.ID + "/state"
	h.want(200, "POST", path, map[string]string{"inflight": "tool+"}, nil)
	h.want(200, "POST", path, map[string]string{"state": "working", "inflight": "subagent+"}, nil)
	h.want(400, "POST", path, map[string]string{"inflight": "bogus"}, nil)
	h.want(400, "POST", path, map[string]string{}, nil)
}

func TestToolInstallRoutes(t *testing.T) {
	h := newHarness(t)
	var list ToolList
	h.want(200, "GET", "/v1/tools", nil, &list)
	if len(list.Tools) != 2 || list.Enabled == nil {
		t.Fatalf("%+v", list)
	}
	h.want(400, "POST", "/v1/tools/bogus/install", nil, nil)
}

func TestUsageLimitSwitchesToFallbackModelOnce(t *testing.T) {
	h := newHarness(t)
	var cfg map[string]any
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "claude_fallback", Value: "haiku"}, &cfg)
	events, unsub := h.srv.bus.Subscribe()
	defer unsub()
	row := h.newSession("LIMIT please")
	var got sessions.Row
	waitFor(t, "session relaunched on the fallback model", func() bool {
		h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
		return got.Model == "haiku" && got.Status == sessions.StatusWorking
	})
	if got.FallbackModel != "opus" || !strings.Contains(got.Activity, "usage limit") {
		t.Fatalf("no visible note: %+v", got.Session)
	}
	sawToast := false
drain:
	for {
		select {
		case ev := <-events:
			if ev.Type == "toast" {
				sawToast = true
			}
		default:
			break drain
		}
	}
	if !sawToast {
		t.Fatal("no toast event")
	}
	// The relaunch ran the fallback model with the same conversation.
	// The row reports the new model before the relaunched agent has logged its
	// argv, so wait for the second launch instead of reading the log once.
	var b []byte
	waitFor(t, "both launches logged", func() bool {
		b, _ = os.ReadFile(filepath.Join(h.home, "argv.log"))
		return strings.Count(string(b), "\n") >= 2
	})
	if n := strings.Count(string(b), "\n"); n != 2 || !strings.Contains(string(b), "haiku") {
		t.Fatalf("launches: %s", b)
	}
}

func TestUsageLimitStopsWhenAutoFallbackIsOff(t *testing.T) {
	h := newHarness(t)
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "claude_fallback", Value: "haiku"}, nil)
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "auto_fallback", Value: "false"}, nil)
	row := h.newSession("LIMIT please")
	var got sessions.Row
	waitFor(t, "session stopped", func() bool {
		h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
		return got.Status == sessions.StatusStopped
	})
	if got.Model != "opus" {
		t.Fatalf("model changed: %s", got.Model)
	}
}

func TestQuitPublishesEventToSSE(t *testing.T) {
	h := newHarness(t)
	// The harness never runs the tick loop or the real listener.
	close(h.srv.loopDone)
	h.srv.http = &http.Server{}

	resp, err := http.Get(h.http.URL + "/v1/events")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(resp.Body)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	next := func() (string, bool) {
		select {
		case l, ok := <-lines:
			return l, ok
		case <-time.After(15 * time.Second):
			t.Fatal("timed out waiting for SSE data")
			return "", false
		}
	}
	if l, _ := next(); !strings.Contains(l, `"hello"`) {
		t.Fatalf("first event = %q, want hello", l)
	}

	h.want(200, "POST", "/v1/quit", nil, nil)

	gotQuit := false
	for l, ok := next(); ok; l, ok = next() {
		if strings.HasPrefix(l, "data:") && strings.Contains(l, `"type":"quit"`) {
			gotQuit = true
		}
	}
	if !gotQuit {
		t.Fatal("SSE stream ended without a quit event")
	}
	select {
	case <-h.srv.stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("daemon did not finish shutting down")
	}
	for name, tasks := range map[string]*bgTasks{"triages": &h.srv.triages, "issue tasks": &h.srv.issueTasks, "deploy watcher": &h.srv.deploys} {
		if tasks.run(func(context.Context) { t.Errorf("a %s task ran after shutdown", name) }) {
			t.Fatalf("the %s started a task after shutdown: shutdown did not stop it", name)
		}
	}
}

func quitHarness(t *testing.T) *harness {
	h := newHarness(t)
	close(h.srv.loopDone)
	h.srv.http = &http.Server{}
	return h
}

func (h *harness) stopped(within time.Duration) bool {
	select {
	case <-h.srv.stopped:
		return true
	case <-time.After(within):
		return false
	}
}

func TestQuitWhenIdleWaitsForBusySessions(t *testing.T) {
	h := quitHarness(t)
	row := h.newSession("work")
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/state", map[string]string{"state": "approval"}, nil)

	var reply QuitReply
	h.want(200, "POST", "/v1/quit", QuitRequest{When: "idle"}, &reply)
	if !reply.OK || !reply.Pending || reply.Busy != 1 {
		t.Fatalf("reply = %+v, want pending with 1 busy", reply)
	}
	var health HealthReply
	h.want(200, "GET", "/v1/health", nil, &health)
	if !health.QuitPending {
		t.Fatal("health.quit_pending = false while a quit is scheduled")
	}
	h.srv.checkIdleQuit()
	if h.stopped(300 * time.Millisecond) {
		t.Fatal("daemon stopped while a session awaited approval")
	}

	h.want(200, "POST", "/v1/sessions/"+row.ID+"/state", map[string]string{"state": "waiting"}, nil)
	h.srv.checkIdleQuit()
	if !h.stopped(5 * time.Second) {
		t.Fatal("daemon did not stop once the session was waiting")
	}
}

func TestQuitWhenIdleCancel(t *testing.T) {
	h := quitHarness(t)
	row := h.newSession("work")
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/state", map[string]string{"state": "approval"}, nil)

	pending := func() bool {
		var health HealthReply
		h.want(200, "GET", "/v1/health", nil, &health)
		return health.QuitPending
	}
	h.want(200, "POST", "/v1/quit", QuitRequest{When: "idle"}, nil)
	if !pending() {
		t.Fatal("quit not scheduled")
	}
	h.want(200, "POST", "/v1/quit", QuitRequest{When: "cancel"}, nil)
	if pending() {
		t.Fatal("cancel did not clear the scheduled quit")
	}

	h.want(200, "POST", "/v1/quit", QuitRequest{When: "idle"}, nil)
	h.newSession("another")
	if pending() {
		t.Fatal("creating a session did not cancel the scheduled quit")
	}
	h.want(400, "POST", "/v1/quit", QuitRequest{When: "bogus"}, nil)
	if h.stopped(200 * time.Millisecond) {
		t.Fatal("daemon stopped unexpectedly")
	}
}

func TestQuitWhenIdleNoSessions(t *testing.T) {
	h := quitHarness(t)
	var reply QuitReply
	h.want(200, "POST", "/v1/quit", QuitRequest{When: "idle"}, &reply)
	if !reply.OK || reply.Pending {
		t.Fatalf("reply = %+v, want ok and not pending", reply)
	}
	if !h.stopped(5 * time.Second) {
		t.Fatal("daemon did not stop with nothing busy")
	}
}

func TestTodoRunLinksSessionAndAutoCompletes(t *testing.T) {
	h := newHarness(t)
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "ship the thing", Notes: "carefully"}, &td)
	h.want(404, "POST", "/v1/todos/ghost/run", TodoRunRequest{}, nil)
	var row sessions.Row
	h.want(200, "POST", "/v1/todos/"+td.ID+"/run", TodoRunRequest{Tool: "claude", Model: "opus"}, &row)
	if row.ID == "" || row.Name != "ship the thing" || !strings.Contains(row.Prompt, "carefully") {
		t.Fatalf("%+v", row)
	}
	var list struct {
		Todos []TodoView `json:"todos"`
	}
	h.want(200, "GET", "/v1/todos", nil, &list)
	if len(list.Todos) != 1 || list.Todos[0].SessionID != row.ID || list.Todos[0].Link == nil || list.Todos[0].Link.Name != "ship the thing" {
		t.Fatalf("%+v", list.Todos)
	}
	if list.Todos[0].Done {
		t.Fatal("not finished before its PR merges")
	}
	// Linking a session to a repo-less to-do adopts the session's repo.
	var bare store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "adopt"}, &bare)
	h.want(200, "POST", "/v1/todos/"+bare.ID, TodoChange{SessionID: &row.ID}, &bare)
	if bare.Repo != row.Repo {
		t.Fatalf("repo %q, want %q", bare.Repo, row.Repo)
	}
	// Merging the session's pull request finishes the todo.
	if err := h.srv.sess.SetPR(row.ID, github.PR{Number: 7, URL: "https://example/pull/7", State: "MERGED"}); err != nil {
		t.Fatal(err)
	}
	h.want(200, "GET", "/v1/todos", nil, &list)
	if !list.Todos[0].Done || list.Todos[0].DoneAt.IsZero() || list.Todos[0].Link.PRNumber != 7 {
		t.Fatalf("%+v", list.Todos[0])
	}
}

func TestClosingSessionFinishesLinkedTodo(t *testing.T) {
	h := newHarness(t)
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "ship it"}, &td)
	var row sessions.Row
	h.want(200, "POST", "/v1/todos/"+td.ID+"/run", TodoRunRequest{Tool: "claude", Model: "opus"}, &row)
	var list struct {
		Todos []TodoView `json:"todos"`
	}
	done := func() bool {
		h.want(200, "GET", "/v1/todos", nil, &list)
		return list.Todos[0].Done
	}
	if done() {
		t.Fatal("a running session's to-do is open")
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	if !done() || list.Todos[0].DoneAt.IsZero() {
		t.Fatalf("closing the session should finish its to-do: %+v", list.Todos[0])
	}
	h.want(200, "POST", "/v1/history/"+row.ID+"/reopen", nil, nil)
	if done() {
		t.Fatal("reopening the session should reopen its to-do")
	}
}

// A session the daemon closes itself (its PR merged) must finish its to-do
// just like a manual close does.
func TestPRAutoCloseFinishesLinkedTodo(t *testing.T) {
	h := newHarness(t)
	var td store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "ship it"}, &td)
	var row sessions.Row
	h.want(200, "POST", "/v1/todos/"+td.ID+"/run", TodoRunRequest{Tool: "claude", Model: "opus"}, &row)
	sess, err := h.srv.store.GetSession(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.srv.closeIfDone(sess, recap.Activity{
		PRs:         []store.SessionPR{{State: "MERGED"}},
		NewlyClosed: []int{25},
	})
	var list struct {
		Todos []TodoView `json:"todos"`
	}
	h.want(200, "GET", "/v1/todos", nil, &list)
	if !list.Todos[0].Done {
		t.Fatalf("auto-closing the session should finish its to-do: %+v", list.Todos[0])
	}
	// Reopened (to-do open again), then its PR ends while the session is closed.
	h.want(200, "POST", "/v1/todos/"+td.ID, map[string]any{"done": false}, nil)
	sess.Closed = true
	h.srv.closeIfDone(sess, recap.Activity{PRs: []store.SessionPR{{State: "MERGED"}}, NewlyClosed: []int{26}})
	h.want(200, "GET", "/v1/todos", nil, &list)
	if !list.Todos[0].Done {
		t.Fatalf("an already-closed session's to-do should finish when its PR ends: %+v", list.Todos[0])
	}
}

// A session on its own branch with no recorded PR is polled, so a PR made with
// plain `gh pr create` is recorded while open and its merge closes the session.
func TestWorthPolling(t *testing.T) {
	h := newHarness(t)
	row := h.newSession("x")
	sess, err := h.srv.store.GetSession(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	sess.Branch, sess.BaseBranch = "", ""
	if h.srv.worthPolling(sess) {
		t.Fatal("a session with no branch has no PR to find")
	}
	sess.Branch, sess.BaseBranch = "agent/x", "master"
	if !h.srv.worthPolling(sess) {
		t.Fatal("a branch session with no recorded PR should be polled")
	}
	sess.Branch = "master"
	if h.srv.worthPolling(sess) {
		t.Fatal("a session on the base branch has no PR of its own")
	}
	sess.Branch = "agent/x"
	if err := h.srv.store.SavePR(sess.ID, store.SessionPR{Number: 1, State: "MERGED"}, nil); err != nil {
		t.Fatal(err)
	}
	if h.srv.worthPolling(sess) {
		t.Fatal("a session whose PR already ended needs no polling")
	}
}

func TestPinSession(t *testing.T) {
	h := newHarness(t)
	a := h.newSession("first")
	b := h.newSession("second")
	h.want(200, "POST", "/v1/sessions/"+a.ID+"/pin", PinRequest{Pinned: true}, nil)
	var open SessionList
	h.want(200, "GET", "/v1/sessions", nil, &open)
	if len(open.Sessions) != 2 || open.Sessions[0].ID != a.ID || !open.Sessions[0].Pinned {
		t.Fatalf("pinned session should list first: %+v", open.Sessions)
	}
	h.want(200, "POST", "/v1/sessions/"+a.ID+"/pin", PinRequest{Pinned: false}, nil)
	var after SessionList // fresh: omitted false fields would keep stale values in a reused slice
	h.want(200, "GET", "/v1/sessions", nil, &after)
	if after.Sessions[0].Pinned || after.Sessions[1].Pinned {
		t.Fatalf("%+v", after.Sessions)
	}
	_ = b
}

func TestTodoTagsAndFilter(t *testing.T) {
	h := newHarness(t)
	var a, b store.Todo
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "a", Tags: []string{"bug", "ui"}}, &a)
	h.want(200, "POST", "/v1/todos", store.Todo{Title: "b"}, &b)
	tags := []string{"Bug", "bug", "docs"}
	h.want(200, "POST", "/v1/todos/"+b.ID, TodoChange{Tags: &tags}, &b)
	if len(b.Tags) != 2 || b.Tags[0] != "Bug" {
		t.Fatalf("%+v", b.Tags)
	}
	var list struct {
		Todos []TodoView `json:"todos"`
	}
	h.want(200, "GET", "/v1/todos?tag=BUG", nil, &list)
	if len(list.Todos) != 2 {
		t.Fatalf("%+v", list.Todos)
	}
	h.want(200, "GET", "/v1/todos?tag=ui", nil, &list)
	if len(list.Todos) != 1 || list.Todos[0].ID != a.ID {
		t.Fatalf("%+v", list.Todos)
	}
	var tl TagList
	h.want(200, "GET", "/v1/todos/tags", nil, &tl)
	if len(tl.Tags) != 3 || tl.Tags[0].Count != 2 {
		t.Fatalf("%+v", tl)
	}
}

func TestIssueSyncCreatesAndTracksTodos(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	if err := h.srv.store.SaveConfig(config.Config{Repos: []config.Repo{{Name: "proj", Path: dir}}}); err != nil {
		t.Fatal(err)
	}
	issues := []github.Issue{
		{Number: 1, Title: "open one", Body: "details", URL: "https://x/issues/1", State: "OPEN", Labels: []string{"bug"}},
		{Number: 2, Title: "old closed", URL: "https://x/issues/2", State: "CLOSED"},
	}
	old := listIssues
	listIssues = func(string) ([]github.Issue, error) { return issues, nil }
	t.Cleanup(func() { listIssues = old })

	var res IssueSyncResult
	h.want(200, "POST", "/v1/todos/sync", nil, &res)
	if res.Created != 1 {
		t.Fatalf("%+v", res)
	}
	var list struct {
		Todos []TodoView `json:"todos"`
	}
	h.want(200, "GET", "/v1/todos", nil, &list)
	if len(list.Todos) != 1 || list.Todos[0].IssueNumber != 1 || list.Todos[0].Repo != "proj" ||
		list.Todos[0].Notes != "details" || len(list.Todos[0].Tags) != 1 {
		t.Fatalf("%+v", list.Todos)
	}
	// Syncing again changes nothing.
	h.want(200, "POST", "/v1/todos/sync", nil, &res)
	if res.Created != 0 || res.Updated != 0 {
		t.Fatalf("%+v", res)
	}
	// Closing the issue finishes the to-do; reopening reopens it.
	issues[0].State = "CLOSED"
	h.want(200, "POST", "/v1/todos/sync", nil, &res)
	h.want(200, "GET", "/v1/todos", nil, &list)
	if !list.Todos[0].Done {
		t.Fatalf("closed issue left its to-do open: %+v", list.Todos[0])
	}
	issues[0].State = "OPEN"
	h.want(200, "POST", "/v1/todos/sync", nil, &res)
	h.want(200, "GET", "/v1/todos", nil, &list)
	if list.Todos[0].Done {
		t.Fatalf("reopened issue left its to-do done: %+v", list.Todos[0])
	}
	// A deleted to-do stays deleted while its issue is open.
	h.want(200, "DELETE", "/v1/todos/"+list.Todos[0].ID, nil, nil)
	h.want(200, "POST", "/v1/todos/sync", nil, &res)
	h.want(200, "GET", "/v1/todos", nil, &list)
	if len(list.Todos) != 0 {
		t.Fatalf("deleted to-do came back: %+v", list.Todos)
	}
}

// A closed session loses its worktree, and its branch too once the PR merged;
// one with uncommitted work keeps both.
func TestCleanupMergedRemovesWorktreeAndBranch(t *testing.T) {
	h := newHarness(t)
	repo := gitRepo(t)
	mk := func(name, state string) store.Session {
		wt := filepath.Join(paths.Worktrees(), "proj", name)
		branch := "agent/" + name
		if err := gitx.AddWorktree(repo, wt, branch, "HEAD", true); err != nil {
			t.Fatal(err)
		}
		sess := store.Session{ID: name, RepoPath: repo, Worktree: wt, Branch: branch, BaseBranch: "master", Closed: true}
		if err := h.srv.store.SaveSession(sess); err != nil {
			t.Fatal(err)
		}
		if err := h.srv.store.SavePR(name, store.SessionPR{Number: 1, State: state}, nil); err != nil {
			t.Fatal(err)
		}
		return sess
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }

	done := mk("done", "MERGED")
	h.srv.cleanupClosed(done)
	if exists(done.Worktree) || gitx.BranchTip(repo, done.Branch) != "" {
		t.Fatal("merged session's worktree and branch should be gone")
	}

	open := mk("open", "OPEN")
	h.srv.cleanupClosed(open)
	if exists(open.Worktree) || gitx.BranchTip(repo, open.Branch) == "" {
		t.Fatal("closing removes the worktree but an unmerged branch must stay")
	}

	dirty := mk("dirty", "MERGED")
	if err := os.WriteFile(filepath.Join(dirty.Worktree, "new.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.srv.cleanupClosed(dirty)
	if !exists(dirty.Worktree) || gitx.BranchTip(repo, dirty.Branch) == "" {
		t.Fatal("uncommitted work must not be deleted")
	}
}

func TestRepoTitle(t *testing.T) {
	h := newHarness(t)
	dir := gitRepo(t)
	var added RepoAddReply
	h.want(200, "POST", "/v1/repos", RepoAddRequest{Path: dir, Title: "  My app  "}, &added)
	if added.Name != "proj" || added.Title != "My app" {
		t.Fatalf("%+v", added)
	}
	var list RepoList
	h.want(200, "GET", "/v1/repos", nil, &list)
	if len(list.Repos) != 1 || list.Repos[0].Name != "proj" || list.Repos[0].Title != "My app" {
		t.Fatalf("%+v", list)
	}
	// Rename keeps the identifier.
	var got config.Repo
	h.want(200, "PATCH", "/v1/repos/proj", RepoPatchRequest{Title: "Shop"}, &got)
	if got.Name != "proj" || got.Title != "Shop" {
		t.Fatalf("%+v", got)
	}
	h.want(200, "GET", "/v1/repos", nil, &list)
	if list.Repos[0].Title != "Shop" {
		t.Fatalf("%+v", list)
	}
	h.want(400, "PATCH", "/v1/repos/proj", RepoPatchRequest{Title: strings.Repeat("x", 61)}, nil)
	h.want(404, "PATCH", "/v1/repos/ghost", RepoPatchRequest{Title: "Nope"}, nil)
	h.want(400, "POST", "/v1/repos", RepoAddRequest{Path: dir, Title: strings.Repeat("x", 61)}, nil)
	// An empty title clears it (fresh values: omitted fields do not reset old ones).
	got = config.Repo{}
	list = RepoList{}
	h.want(200, "PATCH", "/v1/repos/proj", RepoPatchRequest{}, &got)
	h.want(200, "GET", "/v1/repos", nil, &list)
	if got.Title != "" || list.Repos[0].Title != "" {
		t.Fatalf("%+v %+v", got, list)
	}
}

func TestRepoDeployWorkflow(t *testing.T) {
	h := newHarness(t)
	dir := gitRepo(t)
	h.want(200, "POST", "/v1/repos", RepoAddRequest{Path: dir, Title: "My app"}, nil)
	var got config.Repo
	h.want(200, "PATCH", "/v1/repos/proj/deploy", RepoDeployRequest{Workflow: "  cloud-deploy.yml  "}, &got)
	if got.Name != "proj" || got.DeployWorkflow != "cloud-deploy.yml" || got.Title != "My app" {
		t.Fatalf("%+v", got)
	}
	// Renaming keeps the workflow, and setting the workflow kept the title.
	h.want(200, "PATCH", "/v1/repos/proj", RepoPatchRequest{Title: "Shop"}, nil)
	var list RepoList
	h.want(200, "GET", "/v1/repos", nil, &list)
	if len(list.Repos) != 1 || list.Repos[0].DeployWorkflow != "cloud-deploy.yml" || list.Repos[0].Title != "Shop" {
		t.Fatalf("%+v", list)
	}
	h.want(400, "PATCH", "/v1/repos/proj/deploy", RepoDeployRequest{Workflow: strings.Repeat("x", config.MaxDeployWorkflow+1)}, nil)
	h.want(404, "PATCH", "/v1/repos/ghost/deploy", RepoDeployRequest{Workflow: "deploy.yml"}, nil)
	// An empty workflow clears it.
	got, list = config.Repo{}, RepoList{}
	h.want(200, "PATCH", "/v1/repos/proj/deploy", RepoDeployRequest{}, &got)
	h.want(200, "GET", "/v1/repos", nil, &list)
	if got.DeployWorkflow != "" || list.Repos[0].DeployWorkflow != "" || list.Repos[0].Title != "Shop" {
		t.Fatalf("%+v %+v", got, list)
	}
}

// A repo found under repos_dir is saved to the list when its deploy workflow is set.
func TestRepoDeployWorkflowUnderReposDir(t *testing.T) {
	h := newHarness(t)
	cfg, _ := h.srv.store.LoadConfig()
	cfg.ReposDir = filepath.Dir(gitRepo(t))
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	h.want(200, "PATCH", "/v1/repos/proj/deploy", RepoDeployRequest{Workflow: "Deploy to production"}, nil)
	saved, _ := h.srv.store.LoadConfig()
	if len(saved.Repos) != 1 || saved.Repos[0].Name != "proj" || saved.Repos[0].DeployWorkflow != "Deploy to production" {
		t.Fatalf("%+v", saved.Repos)
	}
}
