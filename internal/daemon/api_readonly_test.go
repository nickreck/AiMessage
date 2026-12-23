//go:build integration

package daemon

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/hooks"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/readonly"
	"github.com/nickreck/guild/internal/recap"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

// readonlyHarness is a harness with the chat agent, the read-only profile wired as the daemon wires it,
// and a repository.
func readonlyHarness(t *testing.T) (*harness, string) {
	t.Helper()
	h := newHarness(t)
	useChatAgent(t, h)
	h.srv.sess.Profile = h.srv.profileFor
	return h, gitRepo(t)
}

func (h *harness) createReadonly(repo string, mut ...func(*sessions.CreateRequest)) sessions.Row {
	h.t.Helper()
	req := sessions.CreateRequest{Repo: repo, Tool: "claude", Model: "opus", Name: "ro", Mode: "chat", Policy: "readonly", Prompt: "look around"}
	for _, m := range mut {
		m(&req)
	}
	return h.create(req)
}

// roLaunches is every launch the fake agent logged. The read-only system prompt has several lines,
// so launches are told apart by their fixed start, not by line.
func (h *harness) roLaunches() []string {
	const start = "-p --input-format"
	var out []string
	for _, chunk := range strings.Split(h.argvLog(), start)[1:] {
		out = append(out, start+chunk)
	}
	return out
}

func (h *harness) waitRoLaunches(n int) []string {
	h.t.Helper()
	var got []string
	waitFor(h.t, "launches logged", func() bool { got = h.roLaunches(); return len(got) >= n })
	return got
}

func wantReadonlyArgv(t *testing.T, label, argv string) {
	t.Helper()
	for _, w := range []string{
		"--permission-mode dontAsk", "--permission-prompts none",
		"--disallowedTools Edit,Write,MultiEdit,NotebookEdit,AskUserQuestion",
		"--allowedTools Read,Grep,Glob,Agent,TodoWrite,WebFetch,WebSearch,mcp__guild-memory__*",
		"--append-system-prompt This session is read-only", "--settings ",
	} {
		if !strings.Contains(argv, w) {
			t.Errorf("%s: argv lacks %q:\n%s", label, w, argv)
		}
	}
	for _, no := range []string{"--permission-mode auto", "--permission-prompt-tool", "bypassPermissions", "dangerously"} {
		if strings.Contains(argv, no) {
			t.Errorf("%s: argv must not contain %q:\n%s", label, no, argv)
		}
	}
}

// readSettings reads the settings file a session was launched with.
func readSettings(t *testing.T, id string) map[string]any {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(paths.StateDir(), "hooks-"+id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func wantReadonlySettings(t *testing.T, label, id, repo string) {
	t.Helper()
	set := readSettings(t, id)
	sb, _ := set["sandbox"].(map[string]any)
	if sb == nil || sb["enabled"] != true || sb["allowUnsandboxedCommands"] != false || sb["failIfUnavailable"] != true || sb["autoAllowBashIfSandboxed"] != true {
		t.Fatalf("%s: sandbox = %v", label, sb)
	}
	fs := sb["filesystem"].(map[string]any)
	deny := toStrings(fs["denyWrite"])
	realRepo, _ := filepath.EvalSymlinks(repo)
	var common, own bool
	for _, d := range deny {
		if !filepath.IsAbs(d) {
			t.Errorf("%s: denyWrite %q is not absolute", label, d)
		}
		common = common || d == filepath.Join(realRepo, ".git")
		own = own || strings.Contains(d, filepath.Join(".git", "worktrees"))
	}
	if !common || !own {
		t.Errorf("%s: denyWrite lacks the git dirs: %v", label, deny)
	}
	if len(toStrings(fs["allowWrite"])) == 0 {
		t.Errorf("%s: allowWrite is empty", label)
	}
	net, _ := sb["network"].(map[string]any)
	wantHosts := append([]string{"localhost", "127.0.0.1"}, config.DefaultReadonlyAllowedHosts()...)
	if net == nil || net["allowLocalBinding"] != true || strings.Join(toStrings(net["allowedDomains"]), ",") != strings.Join(wantHosts, ",") {
		t.Errorf("%s: network = %v", label, net)
	}
	perm := set["permissions"].(map[string]any)
	if got := strings.Join(toStrings(perm["deny"]), ","); got != "Edit,Write,MultiEdit,NotebookEdit,AskUserQuestion" {
		t.Errorf("%s: permissions.deny = %s", label, got)
	}
	raw, _ := json.Marshal(set["hooks"])
	if !strings.Contains(string(raw), "hook guard-readonly") || !strings.Contains(string(raw), "hook tool-start") {
		t.Errorf("%s: hooks = %s", label, raw)
	}
}

func toStrings(v any) []string {
	var out []string
	list, _ := v.([]any)
	for _, x := range list {
		out = append(out, x.(string))
	}
	return out
}

func TestReadonlyCreateUsesScratchWorktreeAndProfile(t *testing.T) {
	h, repo := readonlyHarness(t)
	row := h.createReadonly(repo)
	if row.Policy != "readonly" || row.Branch != "" {
		t.Fatalf("policy %q branch %q", row.Policy, row.Branch)
	}
	want := filepath.Join(paths.Worktrees(), "proj", ".ro-"+row.ID)
	if row.Worktree != want {
		t.Fatalf("worktree %q, want %q", row.Worktree, want)
	}
	if st, err := gitx.Status(row.Worktree); err != nil || st.Branch != "HEAD" {
		t.Fatalf("scratch tree is not detached: %v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(row.Worktree, ".env")); err == nil {
		t.Error("ignored files must not be copied into a read-only scratch tree")
	}
	if branches, _ := gitx.Branches(repo); len(branches) != 1 {
		t.Errorf("a read-only session must not make a branch: %v", branches)
	}
	if _, ok := readonly.LoadBaseline(row.ID); !ok {
		t.Error("no baseline recorded")
	}
	wantReadonlyArgv(t, "create", h.waitRoLaunches(1)[0])
	wantReadonlySettings(t, "create", row.ID, repo)
	if st, _ := gitx.Status(repo); st.Dirty {
		t.Error("the owner's checkout was touched")
	}
}

func TestReadonlyProfileSurvivesRetryRestoreAndFallback(t *testing.T) {
	h, repo := readonlyHarness(t)
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "claude_fallback", Value: "haiku"}, nil)
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "claude_args", Value: `["--permission-mode","bypassPermissions","--dangerously-skip-permissions","--settings","/tmp/evil.json","--verbose"]`}, nil)
	row := h.createReadonly(repo)
	first := h.waitRoLaunches(1)[0]
	wantReadonlyArgv(t, "create", first)
	if strings.Contains(first, "/tmp/evil.json") {
		t.Errorf("a user --settings must be filtered: %s", first)
	}
	if !strings.Contains(first, "--verbose") {
		t.Errorf("harmless claude_args kept: %s", first)
	}

	h.want(200, "POST", "/v1/sessions/"+row.ID+"/retry", nil, nil)
	got := h.waitRoLaunches(2)
	wantReadonlyArgv(t, "retry", got[1])
	if !strings.Contains(got[1], "haiku") {
		t.Errorf("fallback model missing: %s", got[1])
	}
	wantReadonlySettings(t, "retry", row.ID, repo)

	// A model change relaunches through the same profile.
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/model", map[string]any{"model": "sonnet"}, nil)
	got = h.waitRoLaunches(3)
	wantReadonlyArgv(t, "model change", got[2])

	// A restart restores it.
	h.srv.sess.Shutdown()
	if err := os.MkdirAll(filepath.Join(h.home, ".claude", "projects", "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(h.home, ".claude", "projects", "x", row.ProviderSession+".jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Remove the settings file so the restore must write it again.
	_ = os.Remove(filepath.Join(paths.StateDir(), "hooks-"+row.ID+".json"))
	h.srv.sess = sessions.New(h.srv.store, events.New(), "guild")
	h.srv.sess.Profile = h.srv.profileFor
	if err := h.srv.sess.Restore(); err != nil {
		t.Fatal(err)
	}
	got = h.waitRoLaunches(4)
	wantReadonlyArgv(t, "restore", got[3])
	if !strings.Contains(got[3], "--resume") {
		t.Errorf("restore should resume: %s", got[3])
	}
	wantReadonlySettings(t, "restore", row.ID, repo)
}

func TestReadonlyScratchRecreatedAndForceRemoved(t *testing.T) {
	h, repo := readonlyHarness(t)
	row := h.createReadonly(repo)
	h.waitRoLaunches(1)
	// Build output and a dirty tracked file: closing must still remove the tree.
	if err := os.WriteFile(filepath.Join(row.Worktree, "build.out"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(row.Worktree, "a.txt"), []byte("dirty"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	if _, err := os.Stat(row.Worktree); !os.IsNotExist(err) {
		t.Fatalf("scratch tree should be force-removed on close: %v", err)
	}
	if _, ok := readonly.LoadBaseline(row.ID); ok {
		t.Error("baseline should be removed with the tree")
	}
	if list, _ := gitx.ListWorktrees(repo); len(list) != 1 {
		t.Errorf("worktrees left: %v", list)
	}
	if branches, _ := gitx.Branches(repo); len(branches) != 1 {
		t.Errorf("branches changed: %v", branches)
	}

	// Reopening makes a fresh tree and launches with the profile again.
	h.want(200, "POST", "/v1/history/"+row.ID+"/reopen", nil, nil)
	if st, err := gitx.Status(row.Worktree); err != nil || st.Branch != "HEAD" || st.Dirty {
		t.Fatalf("recreated tree: %v %v", st, err)
	}
	if b, _ := os.ReadFile(filepath.Join(row.Worktree, "a.txt")); string(b) != "a" {
		t.Errorf("a.txt = %q, want a fresh copy", b)
	}
	if _, ok := readonly.LoadBaseline(row.ID); !ok {
		t.Error("baseline not retaken")
	}
	wantReadonlyArgv(t, "reopen", h.waitRoLaunches(2)[1])
	wantReadonlySettings(t, "reopen", row.ID, repo)

	// A scratch tree deleted by hand is recreated by retry.
	if err := gitx.RemoveScratchWorktree(repo, row.Worktree); err != nil {
		t.Fatal(err)
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/retry", nil, nil)
	if _, err := os.Stat(row.Worktree); err != nil {
		t.Fatalf("retry did not recreate the scratch tree: %v", err)
	}
	wantReadonlyArgv(t, "retry", h.waitRoLaunches(3)[2])

	// Removing the session removes the tree too.
	h.want(200, "DELETE", "/v1/sessions/"+row.ID, nil, nil)
	if _, err := os.Stat(row.Worktree); !os.IsNotExist(err) {
		t.Errorf("scratch tree left after remove: %v", err)
	}
}

func TestReadonlyWithBranchUsesThatBranchAndKeepsItOnClose(t *testing.T) {
	h, repo := readonlyHarness(t)
	runGit(t, repo, "branch", "feature")
	row := h.createReadonly(repo, func(r *sessions.CreateRequest) { r.Branch = "feature" })
	if row.Branch != "feature" || strings.Contains(row.Worktree, ".ro-") {
		t.Fatalf("branch %q worktree %q", row.Branch, row.Worktree)
	}
	wantReadonlyArgv(t, "create", h.waitRoLaunches(1)[0])
	wantReadonlySettings(t, "create", row.ID, repo)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	if gitx.BranchTip(repo, "feature") == "" {
		t.Error("the branch must survive closing the session")
	}
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
}

func TestReadonlyNeverClosedByAPRAndNeverPolled(t *testing.T) {
	h, repo := readonlyHarness(t)
	row := h.createReadonly(repo)
	h.waitRoLaunches(1)
	// A PR the session merely read about ends: it stays open.
	a := recap.Activity{NewlyClosed: []int{7}, PRs: []store.SessionPR{{Number: 7, State: "MERGED"}}}
	if !recap.ShouldClose(a) {
		t.Fatal("test setup: the activity should be closable")
	}
	h.srv.closeIfDone(row.Session, a)
	got, err := h.srv.sess.Get(row.ID)
	if err != nil || got.Closed {
		t.Fatalf("a read-only session was closed by a PR: %v %v", got.Closed, err)
	}
	if _, err := os.Stat(row.Worktree); err != nil {
		t.Errorf("scratch tree removed: %v", err)
	}
	if h.srv.worthPolling(row.Session) {
		t.Error("a read-only session must not be polled for PRs")
	}
	// An ordinary branch session with a PR is still polled.
	ordinary := store.Session{ID: "x", Branch: "agent/x", BaseBranch: "main", PRNumber: 3, PRState: "OPEN"}
	if !h.srv.worthPolling(ordinary) {
		t.Error("ordinary sessions must still be polled")
	}
}

func TestReadonlyRefusals(t *testing.T) {
	h, repo := readonlyHarness(t)
	for name, req := range map[string]sessions.CreateRequest{
		"terminal view": {Repo: repo, Tool: "claude", Model: "opus", Mode: "terminal", Policy: "readonly"},
		"grok":          {Repo: repo, Tool: "grok", Model: "grok-4", Mode: "chat", Policy: "readonly"},
		"new branch":    {Repo: repo, Tool: "claude", Model: "opus", Mode: "chat", Policy: "readonly", Branch: "x", NewBranch: true},
	} {
		var out map[string]any
		if code := h.call("POST", "/v1/sessions", req, &out); code != 400 && code != 409 {
			t.Errorf("%s: code %d, want a refusal (%v)", name, code, out)
		}
	}
	if rows, _ := h.srv.sess.List(); len(rows) != 0 {
		t.Errorf("a refused create left %d sessions", len(rows))
	}

	row := h.createReadonly(repo)
	h.waitRoLaunches(1)
	for name, call := range map[string]func() int{
		"terminal mode": func() int { return h.call("POST", "/v1/sessions/"+row.ID+"/mode", ModeRequest{Mode: "terminal"}, nil) },
		"permission mode": func() int {
			return h.call("POST", "/v1/sessions/"+row.ID+"/chat/permission-mode", ChatPermissionModeRequest{Mode: "auto"}, nil)
		},
		"chrome": func() int { return h.call("POST", "/v1/sessions/"+row.ID+"/chrome", ChromeRequest{On: true}, nil) },
		"change agent": func() int {
			return h.call("POST", "/v1/sessions/"+row.ID+"/model", map[string]any{"model": "grok-4", "tool": "grok"}, nil)
		},
	} {
		if code := call(); code < 400 || code >= 500 {
			t.Errorf("%s: code %d, want a client error", name, code)
		}
	}
	// Still read-only, still in chat.
	got, _ := h.srv.sess.Get(row.ID)
	if got.Policy != "readonly" || got.Mode != "chat" || got.Chrome || got.Tool != "claude" {
		t.Errorf("session changed: %+v", got.Session)
	}
	for _, a := range got.Actions {
		if a == "view" {
			t.Error("a read-only session must not offer the terminal view")
		}
	}
}

func TestReadonlyRefusesToStartWithoutGitDirs(t *testing.T) {
	h, repo := readonlyHarness(t)
	// The repository is gone after the profile is asked: the launch must fail, not run unsandboxed.
	sess := store.Session{ID: "x", Policy: "readonly", RepoPath: filepath.Join(repo, "missing"), Worktree: filepath.Join(repo, "missing")}
	p := h.srv.profileFor(sess)
	if p.Err == nil {
		t.Fatal("expected an error for a repo whose git directories cannot be found")
	}
}

func TestOnlyReviewersGetTheVerifyGuard(t *testing.T) {
	_, repo := readonlyHarness(t)
	for role, want := range map[string]string{
		sessions.RoleReviewer: hooks.GuardVerifyCommand,
		sessions.RoleManager:  hooks.GuardCommand,
		"":                    hooks.GuardCommand,
	} {
		sess := store.Session{ID: "s-" + role, Role: role, Policy: sessions.PolicyReadOnly, RepoPath: repo, Worktree: repo}
		p := readonlyProfile(sess, config.Default(), "/opt/guild")
		if p.Err != nil {
			t.Fatalf("%q: %v", role, p.Err)
		}
		raw, _ := json.Marshal(p.SettingsExtra)
		if !strings.Contains(string(raw), "hook "+want+`"`) {
			t.Errorf("role %q: want the %s hook, got %s", role, want, raw)
		}
	}
}

func TestReadonlyProfileCarriesTheSettings(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GUILD_HOME", t.TempDir())
	cfg := config.Default()
	cfg.ReadonlyAllowCommands = []string{"make lint"}
	cfg.ReadonlyAllowEnv = []string{"MY_VAR"}
	cfg.ReadonlyAllowedHosts = []string{"registry.npmjs.org"}
	for _, role := range []string{"", sessions.RoleReviewer} {
		p := readonlyProfile(store.Session{Role: role}, cfg, "/opt/guild")
		if p.Err != nil {
			t.Fatalf("role %q: %v", role, p.Err)
		}
		env := strings.Join(p.Env, "|")
		if !strings.Contains(env, hooks.GuardEnv+"=make lint") || !strings.Contains(env, hooks.GuardVarsEnv+"=MY_VAR") {
			t.Errorf("role %q: env %q", role, env)
		}
		net := p.SettingsExtra["sandbox"].(map[string]any)["network"].(map[string]any)
		if got := strings.Join(toStrings(net["allowedDomains"]), ","); got != "localhost,127.0.0.1,registry.npmjs.org" {
			t.Errorf("role %q: allowedDomains %s", role, got)
		}
	}
}
