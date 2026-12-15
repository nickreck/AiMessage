package daemon

import (
	"strings"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/memory"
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
	h.want(200, "GET", "/v1/setup", nil, &st)
	if !st.Complete || !st.MemoryWired {
		t.Fatalf("status after finish: %+v", st)
	}
	_ = memory.Unwire()
	h.want(400, "POST", "/v1/setup/finish", SetupFinish{Tools: []string{"emacs"}}, nil)
}
