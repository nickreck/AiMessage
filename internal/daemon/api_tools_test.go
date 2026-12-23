//go:build integration

package daemon

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/client"
)

func TestToolsListAndInstall(t *testing.T) {
	// Never run the real installer from a test.
	orig := toolInstall["claude"]
	toolInstall["claude"] = installSpec{hint: orig.hint, command: "echo installing", login: orig.login}
	defer func() { toolInstall["claude"] = orig }()
	origGrok := toolInstall["grok"]
	if origGrok.command != "brew install --cask grok-build" {
		t.Errorf("grok installs through the grok-build cask, got %q", origGrok.command)
	}
	toolInstall["grok"] = installSpec{hint: origGrok.hint, command: "echo grok", login: origGrok.login}
	defer func() { toolInstall["grok"] = origGrok }()

	home, err := os.MkdirTemp("/tmp", "ac-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) }) // registered first, so it runs after the daemon has stopped
	t.Setenv("GUILD_HOME", home)
	t.Setenv("HOME", t.TempDir())
	bin := filepath.Join(home, "bin")
	if err = os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := []byte("#!/bin/sh\ncase \"$1\" in\n--version) echo claude 9.9;;\nauth) echo '{\"loggedIn\":true}';;\n*) echo ok;;\nesac\n")
	if err = os.WriteFile(filepath.Join(bin, "claude"), script, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	isolateAgents(t)
	t.Setenv("GUILD_EMBEDDER", "hash")
	t.Setenv("GUILD_CLAUDE_BIN", "")
	t.Setenv("GUILD_GROK_BIN", "")
	errc := make(chan error, 1)
	go func() { errc <- Run() }()
	// Stop the daemon and wait for it, so it is gone before its home is removed and the environment
	// is restored, whether or not the test got far enough to use it.
	t.Cleanup(func() {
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
		select {
		case err := <-errc:
			t.Fatal("daemon exited: ", err)
		default:
			t.Fatal("daemon did not become healthy")
		}
	}

	var list ToolList
	if err := client.Do(http.MethodGet, "/v1/tools", nil, &list); err != nil {
		t.Fatal(err)
	}
	// claude and grok only: Cursor Agent has no row.
	if len(list.Tools) != 2 || list.Enabled == nil {
		t.Fatalf("%+v", list)
	}
	c := list.Tools[0]
	if c.Name != "claude" || !c.Found || !c.Auth || c.Version != "claude 9.9" || c.InstallHint == "" {
		t.Fatalf("claude row: %+v", c)
	}
	g := list.Tools[1]
	if g.Name != "grok" || g.InstallHint == "" || (!g.Found && g.Err == "") {
		t.Fatalf("grok row: %+v", g)
	}
	if err := client.Do(http.MethodPost, "/v1/tools/grok/install", map[string]any{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := client.Do(http.MethodPost, "/v1/tools/nope/install", map[string]any{}, nil); err == nil {
		t.Fatal("unknown tool should be refused")
	}
	var rep ToolInstallReply
	if err := client.Do(http.MethodPost, "/v1/tools/claude/install", map[string]any{}, &rep); err != nil {
		t.Fatal(err)
	}
	if rep.ID == "" || rep.Kind != "install" || rep.Command != "echo installing" {
		t.Fatalf("%+v", rep)
	}
}
