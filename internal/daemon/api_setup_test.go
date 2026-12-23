//go:build integration

package daemon

import (
	"github.com/nickreck/guild/internal/memory"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/sessions"
)

func waitJob(t *testing.T, h *harness, id string) SetupJob {
	t.Helper()
	for i := 0; i < 300; i++ {
		var job SetupJob
		h.want(200, "GET", "/v1/setup/jobs/"+id, nil, &job)
		if job.State != "running" {
			return job
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("job still running")
	return SetupJob{}
}

func TestSetupWizardAPI(t *testing.T) {
	orig := installCommand
	installCommand = func(tool string) string { return "echo installing " + tool }
	defer func() { installCommand = orig }()
	origExe := wireExe
	wireExe = func() (string, error) { return "/usr/bin/true", nil }
	defer func() { wireExe = origExe }()
	h := newHarness(t)

	var st SetupStatus
	h.want(200, "GET", "/v1/setup", nil, &st)
	if st.Complete || len(st.Tools) != 2 || !st.Tools[0].Found || st.MemoryWired {
		t.Fatalf("fresh status wrong: %+v", st)
	}

	var job SetupJob
	h.want(200, "POST", "/v1/setup/jobs", SetupJobRequest{Kind: "install", Tool: "grok"}, &job)
	done := waitJob(t, h, job.ID)
	if done.State != "done" || !strings.Contains(done.Output, "installing grok") {
		t.Fatalf("install job: %+v", done)
	}

	h.want(200, "POST", "/v1/setup/jobs", SetupJobRequest{Kind: "login", Tool: "claude"}, &job)
	if done = waitJob(t, h, job.ID); done.State != "done" || !strings.Contains(done.Command, "auth login") {
		t.Fatalf("login job: %+v", done)
	}

	h.want(400, "POST", "/v1/setup/jobs", SetupJobRequest{Kind: "nope", Tool: "claude"}, nil)
	h.want(400, "POST", "/v1/setup/jobs", SetupJobRequest{Kind: "install", Tool: "emacs"}, nil)
	h.want(404, "GET", "/v1/setup/jobs/missing", nil, nil)

	var cfg config.Config
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, ReposDir: "/tmp/repos", Memory: true}, &cfg)
	if !cfg.SetupComplete || cfg.ReposDir != "/tmp/repos" || len(cfg.Tools) != 1 || !cfg.MemoryEnabled {
		t.Fatalf("finish saved %+v", cfg)
	}
	h.want(200, "GET", "/v1/setup", nil, &st)
	if !st.Complete || !st.MemoryWired {
		t.Fatalf("status after finish: %+v", st)
	}
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, Model: "sonnet"}, &cfg)
	if cfg.Model != "sonnet" {
		t.Fatalf("finish model: %q", cfg.Model)
	}
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, UsageMode: "tokens"}, &cfg)
	if cfg.UsageMode != "tokens" {
		t.Fatalf("finish usage mode: %q", cfg.UsageMode)
	}
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}}, &cfg)
	if cfg.UsageMode != "tokens" {
		t.Fatalf("empty usage mode should leave it alone: %q", cfg.UsageMode)
	}
	h.want(400, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, UsageMode: "bogus"}, nil)
	h.want(400, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"emacs"}}, nil)

	// Running the wizard again: Chrome and the folder can be set and cleared, and turning
	// memory off removes its wiring.
	on := true
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, ReposDir: "/tmp/repos", Memory: true, Chrome: &on}, &cfg)
	if !cfg.ChromeDefault || cfg.ReposDir != "/tmp/repos" {
		t.Fatalf("chrome on: %+v", cfg)
	}
	if !memory.ClaudeChrome() {
		t.Fatal("Claude Code's own settings should turn Chrome on for a plain `claude`")
	}
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, Memory: true}, &cfg)
	if !cfg.ChromeDefault {
		t.Fatal("a nil chrome should leave the setting alone")
	}
	off := false
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, Chrome: &off, ClearReposDir: true}, &cfg)
	if cfg.ChromeDefault || cfg.ReposDir != "" || cfg.MemoryEnabled {
		t.Fatalf("removal: %+v", cfg)
	}
	h.want(200, "GET", "/v1/setup", nil, &st)
	if memory.ClaudeChrome() {
		t.Fatal("turning Chrome off should remove the Claude Code setting")
	}
	if st.MemoryWired || st.Chrome.Enabled {
		t.Fatalf("status after removal: %+v", st)
	}
}

func TestChromeStatusFindsBrowserAndHost(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	orig := systemApps
	systemApps = filepath.Join(home, "System")
	defer func() { systemApps = orig }()

	if st := chromeStatus(false); st.Browser != "" || st.HostReady || st.StoreURL == "" {
		t.Fatalf("empty machine: %+v", st)
	}
	if err := os.MkdirAll(filepath.Join(systemApps, "Google Chrome.app"), 0o755); err != nil {
		t.Fatal(err)
	}
	if st := chromeStatus(true); st.Browser != "Google Chrome" || st.HostReady || !st.Enabled {
		t.Fatalf("chrome installed: %+v", st)
	}
	host := filepath.Join(home, "Library", "Application Support", "Google", "Chrome", "NativeMessagingHosts")
	if err := os.MkdirAll(host, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(host, "com.anthropic.claude_code_browser_extension.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st := chromeStatus(false); !st.HostReady {
		t.Fatalf("host file missed: %+v", st)
	}
}

func TestChromeDefaultStartsNewClaudeSessionsWithChrome(t *testing.T) {
	h := newHarness(t)
	on := true
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, Chrome: &on}, nil)
	row := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "hi", Name: "c", Mode: "chat"})
	if !row.Chrome {
		t.Fatalf("a new Claude session should start with Chrome on: %+v", row.Session)
	}
	off := false
	h.want(200, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"claude"}, Chrome: &off}, nil)
	row = h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "hi", Name: "d", Mode: "chat"})
	if row.Chrome {
		t.Fatalf("Chrome should be off again: %+v", row.Session)
	}
}
