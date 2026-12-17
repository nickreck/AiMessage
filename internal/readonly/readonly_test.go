package readonly

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/gitx"
	"github.com/nickreck/aimessage/internal/hooks"
	"github.com/nickreck/aimessage/internal/paths"
)

// isolate points aimessage's home and the user's home at throwaway folders.
func isolate(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("AIMESSAGE_HOME", filepath.Join(home, ".aimessage"))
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
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo = filepath.Join(t.TempDir(), "proj")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitRun(t, repo, "add", ".")
	gitRun(t, repo, "commit", "-q", "-m", "init")
	scratch = ScratchPath("proj", "abc")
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
	set, err := Settings(Options{Exe: "/opt/aimessage", Workdir: scratch, WritePaths: []string{"~/Library/Caches/go-build", "$GOCACHE", "/var/cache/x"}})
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
	if len(pre) != 1 || pre[0].Matcher != "*" || !strings.Contains(pre[0].Hooks[0].Command, "hook "+hooks.GuardCommand) || !strings.Contains(pre[0].Hooks[0].Command, "/opt/aimessage") {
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
	for _, want := range []string{"Read", "Grep", "Glob", "Agent", "WebFetch", "WebSearch", "mcp__aimessage-memory__*"} {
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
