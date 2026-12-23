//go:build integration

package daemon

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/client"
	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

func TestDaemonSession(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GUILD_HOME", home)
	t.Setenv("HOME", t.TempDir())
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := []byte("#!/bin/sh\ncase \"$1\" in\n--version) echo claude 1.0;;\n--help) echo \"--model 'opus'\";;\nauth) echo '{\"loggedIn\":true}';;\n*) echo ready; sleep 30;;\nesac\n")
	if err := os.WriteFile(filepath.Join(bin, "claude"), script, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	isolateAgents(t)
	t.Setenv("GUILD_EMBEDDER", "hash")
	errc := make(chan error, 1)
	go func() { errc <- Run() }()
	exited := false
	t.Cleanup(func() { // a test that failed before the quit below must not leave the daemon running
		if exited {
			return
		}
		_ = client.Do(http.MethodPost, "/v1/quit", map[string]any{}, nil)
		select {
		case <-errc:
		case <-time.After(20 * time.Second):
			t.Error("the daemon did not stop")
		}
	})
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && !client.Healthy() {
		time.Sleep(50 * time.Millisecond)
	}
	if !client.Healthy() {
		t.Fatal("daemon did not become healthy")
	}
	var row sessions.Row
	err := client.Do(http.MethodPost, "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "say hi", Name: "hi"}, &row)
	if err != nil {
		t.Fatal(err)
	}
	if row.ID == "" || row.Status == "" {
		t.Fatalf("%+v", row)
	}
	var month struct {
		Tools []struct {
			Spend string `json:"spend"`
		} `json:"tools"`
		Note string `json:"note"`
	}
	if err := client.Do(http.MethodGet, "/v1/budget", nil, &month); err != nil {
		t.Fatal(err)
	}
	if month.Note == "" {
		t.Fatal("budget report should explain unavailable spend")
	}
	if err := client.Do(http.MethodPost, "/v1/quit", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	// Shutdown may wait up to 2s for app streams and 3s for agents to exit
	// (SIGHUP, then SIGKILL after 2s), so a loaded runner needs far more than 3s.
	select {
	case <-time.After(20 * time.Second):
		t.Fatal("daemon did not exit")
	case <-errc:
		exited = true
	}
}

func TestEnsureMemoryWiredInstallsOnce(t *testing.T) {
	t.Setenv("GUILD_HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(paths.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	// A real, stable binary: Wire refuses missing and temp paths.
	ensureMemoryWired(st, "/usr/bin/true")
	if !memory.Wired("/usr/bin/true") {
		t.Fatal("memory not wired after daemon start")
	}
	cfg, _ := st.LoadConfig()
	cfg.MemoryEnabled = false
	_ = st.SaveConfig(cfg)
	ensureMemoryWired(st, "/usr/bin/false")
	if memory.Wired("/usr/bin/false") {
		t.Fatal("wired although memory is turned off")
	}
}
