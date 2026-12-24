package readonly

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/hooks"
	"github.com/nickreck/guild/internal/paths"
)

// isolate points guild's home and the user's home at throwaway folders.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GUILD_HOME", filepath.Join(home, ".guild"))
	t.Setenv("HOME", home)
	t.Setenv("GOCACHE", "")
	t.Setenv("GOMODCACHE", "")
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	return home
}

func gitRun(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
}

func repoWithScratch(t *testing.T) (repo, scratch string) {
	t.Helper()
	return namedRepoWithScratch(t, "proj", "abc")
}

// namedRepoWithScratch makes a repository called name with one commit, and a scratch worktree of
// it for session id.
func namedRepoWithScratch(t *testing.T, name, id string) (repo, scratch string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo = filepath.Join(t.TempDir(), name)
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "commit", "-q", "-m", "init")
	scratch = ScratchPath(name, id)
	if err := CreateScratch(repo, scratch, "main"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = RemoveScratch(repo, scratch) })
	return repo, scratch
}

func TestScratchPathAndGuard(t *testing.T) {
	isolate(t)
	p := ScratchPath("My Repo", "id1")
	if !IsScratch(p) || !strings.HasSuffix(p, ".ro-id1") {
		t.Fatalf("scratch path %q", p)
	}
	for _, not := range []string{"", t.TempDir(), filepath.Join(paths.Worktrees(), "proj", "agent-x"), filepath.Join(t.TempDir(), ".ro-x"), "/"} {
		if IsScratch(not) {
			t.Errorf("%q must not count as a scratch tree", not)
		}
	}
	if err := Reset(t.TempDir(), Baseline{Head: "abc"}); err == nil {
		t.Error("Reset must refuse a folder that is not a scratch tree")
	}
	if err := RemoveScratch("/x", filepath.Join(t.TempDir(), ".ro-x")); err == nil {
		t.Error("RemoveScratch must refuse a folder outside the worktrees folder")
	}
}

func TestSettingsHaveSandboxGuardAndAbsoluteGitDirs(t *testing.T) {
	home := isolate(t)
	repo, scratch := repoWithScratch(t)
	set, err := Settings(Options{Exe: "/opt/guild", Workdir: scratch, WritePaths: []string{"~/Library/Caches/go-build", "$GOCACHE", "/var/cache/x"}})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(set)
	var got struct {
		Permissions struct{ Deny []string } `json:"permissions"`
		Sandbox     struct {
			Enabled, AllowUnsandboxedCommands, FailIfUnavailable, AutoAllowBashIfSandboxed bool
			Filesystem                                                                     struct{ AllowWrite, DenyWrite []string }
		} `json:"sandbox"`
		Hooks map[string][]struct {
			Matcher string
			Hooks   []struct{ Type, Command string }
		} `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Sandbox.Enabled || got.Sandbox.AllowUnsandboxedCommands || !got.Sandbox.FailIfUnavailable || !got.Sandbox.AutoAllowBashIfSandboxed {
		t.Errorf("sandbox flags: %s", raw)
	}
	if !reflect.DeepEqual(got.Permissions.Deny, WriteTools) {
		t.Errorf("deny %v", got.Permissions.Deny)
	}
	wantAllow := []string{filepath.Join(home, "Library/Caches/go-build"), "/var/cache/x"}
	if !reflect.DeepEqual(got.Sandbox.Filesystem.AllowWrite, wantAllow) {
		t.Errorf("allowWrite %v, want %v", got.Sandbox.Filesystem.AllowWrite, wantAllow)
	}
	realRepo, _ := filepath.EvalSymlinks(repo)
	deny := got.Sandbox.Filesystem.DenyWrite
	var hasCommon, hasOwn bool
	for _, d := range deny {
		if !filepath.IsAbs(d) {
			t.Errorf("denyWrite %q is not absolute", d)
		}
		if d == filepath.Join(realRepo, ".git") {
			hasCommon = true
		}
		if strings.Contains(d, filepath.Join(".git", "worktrees")) {
			hasOwn = true
		}
	}
	if !hasCommon || !hasOwn {
		t.Errorf("denyWrite must list the common git dir and the worktree's own: %v", deny)
	}
	pre := got.Hooks["PreToolUse"]
	if len(pre) != 1 || pre[0].Matcher != "*" || !strings.Contains(pre[0].Hooks[0].Command, "hook "+hooks.GuardCommand) || !strings.Contains(pre[0].Hooks[0].Command, "/opt/guild") {
		t.Errorf("guard hook: %s", raw)
	}
}

func TestProfileFailsClosedWithoutGitDirs(t *testing.T) {
	isolate(t)
	missing := filepath.Join(t.TempDir(), "gone")
	p := Profile(Options{Exe: "x", Workdir: missing, RequireGit: true})
	if p.Err == nil {
		t.Fatal("a repo session whose git dirs cannot be found must not launch")
	}
	// A folder that is not a repository (a chat with no repo) needs no git dirs.
	dir := t.TempDir()
	if p := Profile(Options{Exe: "x", Workdir: dir}); p.Err != nil {
		t.Fatalf("plain folder: %v", p.Err)
	}
}

func TestProfileFields(t *testing.T) {
	isolate(t)
	p := Profile(Options{Exe: "x", Workdir: t.TempDir(), AllowCommands: []string{"make lint", "./ci"}})
	if p.PermissionMode != "dontAsk" || p.PermissionPrompts != "none" {
		t.Errorf("mode %q prompts %q", p.PermissionMode, p.PermissionPrompts)
	}
	if !reflect.DeepEqual(p.DisallowedTools, WriteTools) {
		t.Errorf("disallowed %v", p.DisallowedTools)
	}
	for _, want := range []string{"Read", "Grep", "Glob", "Agent", "WebFetch", "WebSearch", "mcp__guild-memory__*"} {
		found := false
		for _, a := range p.AllowedTools {
			found = found || a == want
		}
		if !found {
			t.Errorf("allowed tools lack %s: %v", want, p.AllowedTools)
		}
	}
	if !strings.Contains(p.AppendSystemPrompt, "read-only") {
		t.Errorf("prompt %q", p.AppendSystemPrompt)
	}
	env := strings.Join(p.Env, "|")
	if !strings.Contains(env, "GIT_OPTIONAL_LOCKS=0") || !strings.Contains(env, hooks.GuardEnv+"=make lint\n./ci") {
		t.Errorf("env %q", env)
	}
}

func TestViolationAndReset(t *testing.T) {
	isolate(t)
	_, scratch := repoWithScratch(t)
	base, err := TakeBaseline(scratch)
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveBaseline("sid", base); err != nil {
		t.Fatal(err)
	}
	loaded, ok := LoadBaseline("sid")
	if !ok || !reflect.DeepEqual(loaded, base) {
		t.Fatalf("baseline round trip: %v %v", loaded, ok)
	}
	if v, err := Violation(scratch, base); err != nil || v != "" {
		t.Fatalf("clean tree: %q %v", v, err)
	}
	// Build output is fine.
	if err := os.WriteFile(filepath.Join(scratch, "out.bin"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, _ := Violation(scratch, base); v != "" {
		t.Fatalf("untracked file flagged: %q", v)
	}
	// A tracked edit is not.
	if err := os.WriteFile(filepath.Join(scratch, "a.txt"), []byte("edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if v, _ := Violation(scratch, base); !strings.Contains(v, "a.txt") {
		t.Fatalf("edit not flagged: %q", v)
	}
	// Nor is a commit.
	gitRun(t, scratch, "commit", "-qam", "sneaky")
	if v, _ := Violation(scratch, base); !strings.Contains(v, "HEAD moved") {
		t.Fatalf("commit not flagged: %q", v)
	}
	if err := Reset(scratch, base); err != nil {
		t.Fatal(err)
	}
	if v, _ := Violation(scratch, base); v != "" {
		t.Fatalf("still a violation after reset: %q", v)
	}
	if b, _ := os.ReadFile(filepath.Join(scratch, "a.txt")); string(b) != "a\n" {
		t.Errorf("a.txt = %q", b)
	}
	// Removing a baseline that is not there is fine.
	RemoveBaseline("sid")
	RemoveBaseline("sid")
	if _, ok := LoadBaseline("sid"); ok {
		t.Error("baseline still there")
	}
	// A repo's own checkout is untouched by all of this.
	if _, err := gitx.Head(scratch); err != nil {
		t.Fatal(err)
	}
}

func TestBaselineWithPreexistingChange(t *testing.T) {
	isolate(t)
	_, scratch := repoWithScratch(t)
	if err := os.WriteFile(filepath.Join(scratch, "a.txt"), []byte("already\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	base, err := TakeBaseline(scratch)
	if err != nil {
		t.Fatal(err)
	}
	if len(base.Changes) != 1 {
		t.Fatalf("baseline changes %v", base.Changes)
	}
	if v, _ := Violation(scratch, base); v != "" {
		t.Fatalf("a change that was there at launch is not a violation: %q", v)
	}
}

func TestVerifyProfileOpensLocalhostAndUsesTheVerifyGuard(t *testing.T) {
	isolate(t)
	_, scratch := repoWithScratch(t)
	p := Profile(Options{Exe: "/opt/guild", Workdir: scratch, RequireGit: true, Verify: true})
	if p.Err != nil {
		t.Fatal(p.Err)
	}
	if p.PermissionMode != "dontAsk" || p.PermissionPrompts != "none" || !reflect.DeepEqual(p.DisallowedTools, WriteTools) {
		t.Errorf("a reviewer keeps the read-only tool surface: %+v", p)
	}
	if p.AppendSystemPrompt != VerifyPrompt || !strings.Contains(p.AppendSystemPrompt, "preview environments") {
		t.Errorf("prompt %q", p.AppendSystemPrompt)
	}
	raw, _ := json.Marshal(p.SettingsExtra)
	var got struct {
		Sandbox struct {
			Enabled    bool
			Filesystem struct{ DenyWrite []string }
			Network    struct {
				AllowLocalBinding   bool
				AllowedDomains      []string
				AllowUnixSockets    []string
				AllowAllUnixSockets bool
			}
		} `json:"sandbox"`
		Hooks map[string][]struct{ Hooks []struct{ Command string } } `json:"hooks"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !got.Sandbox.Enabled || len(got.Sandbox.Filesystem.DenyWrite) == 0 {
		t.Errorf("the sandbox and git's unwritable directories stay: %s", raw)
	}
	n := got.Sandbox.Network
	if !n.AllowLocalBinding || !reflect.DeepEqual(n.AllowedDomains, []string{"localhost", "127.0.0.1"}) || n.AllowAllUnixSockets || len(n.AllowUnixSockets) > 0 {
		t.Errorf("network %+v", n)
	}
	pre := got.Hooks["PreToolUse"]
	if len(pre) != 1 || !strings.HasSuffix(pre[0].Hooks[0].Command, "hook "+hooks.GuardVerifyCommand) {
		t.Errorf("guard hook: %s", raw)
	}

	// A read-only session that is not a reviewer keeps the strict guard and prompt.
	plain := Profile(Options{Exe: "/opt/guild", Workdir: scratch, RequireGit: true})
	raw, _ = json.Marshal(plain.SettingsExtra)
	if strings.Contains(string(raw), hooks.GuardVerifyCommand) || plain.AppendSystemPrompt != Prompt {
		t.Errorf("read-only settings widened: %s", raw)
	}
}

func TestNetworkForBothRolesHasLocalhostAndHostsOnce(t *testing.T) {
	isolate(t)
	_, scratch := repoWithScratch(t)
	hosts := []string{"proxy.golang.org", "localhost", "github.com", "proxy.golang.org", "127.0.0.1"}
	for _, verify := range []bool{false, true} {
		p := Profile(Options{Exe: "/opt/guild", Workdir: scratch, RequireGit: true, Verify: verify, AllowedHosts: hosts})
		if p.Err != nil {
			t.Fatal(p.Err)
		}
		raw, _ := json.Marshal(p.SettingsExtra)
		var got struct {
			Sandbox struct {
				AllowUnsandboxedCommands bool
				FailIfUnavailable        bool
				Network                  struct {
					AllowLocalBinding   bool
					AllowedDomains      []string
					AllowUnixSockets    []string
					AllowAllUnixSockets bool
				}
			} `json:"sandbox"`
		}
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		n := got.Sandbox.Network
		want := []string{"localhost", "127.0.0.1", "proxy.golang.org", "github.com"}
		if !n.AllowLocalBinding || !reflect.DeepEqual(n.AllowedDomains, want) || n.AllowAllUnixSockets || len(n.AllowUnixSockets) > 0 {
			t.Errorf("verify=%v: network %+v", verify, n)
		}
		if got.Sandbox.AllowUnsandboxedCommands || !got.Sandbox.FailIfUnavailable {
			t.Errorf("verify=%v: sandbox loosened: %s", verify, raw)
		}
	}
}

func TestFromConfigCarriesTheLists(t *testing.T) {
	cfg := config.Default()
	cfg.ReadonlyAllowCommands = []string{"make lint"}
	cfg.ReadonlyAllowEnv = []string{"MY_VAR", "OTHER_VAR"}
	o := FromConfig(cfg, "/opt/guild", "/w")
	if !reflect.DeepEqual(o.AllowEnv, cfg.ReadonlyAllowEnv) || !reflect.DeepEqual(o.AllowedHosts, config.DefaultReadonlyAllowedHosts()) ||
		!reflect.DeepEqual(o.AllowCommands, cfg.ReadonlyAllowCommands) {
		t.Fatalf("options %+v", o)
	}
}

func TestProfileEnvCarriesAllowEnvOnlyWhenSet(t *testing.T) {
	isolate(t)
	p := Profile(Options{Exe: "x", Workdir: t.TempDir(), AllowEnv: []string{"MY_VAR", "OTHER_VAR"}})
	if !slices.Contains(p.Env, hooks.GuardVarsEnv+"=MY_VAR\nOTHER_VAR") {
		t.Errorf("env %q", p.Env)
	}
	p = Profile(Options{Exe: "x", Workdir: t.TempDir()})
	for _, e := range p.Env {
		if strings.HasPrefix(e, hooks.GuardVarsEnv+"=") {
			t.Errorf("empty list still set %q", e)
		}
	}
}
