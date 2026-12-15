package daemon

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/client"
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
	defer os.RemoveAll(home)
	t.Setenv("AIMESSAGE_HOME", home)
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
	t.Setenv("AIMESSAGE_EMBEDDER", "hash")
	t.Setenv("AIMESSAGE_CLAUDE_BIN", "")
	t.Setenv("AIMESSAGE_GROK_BIN", "")
	errc := make(chan error, 1)
	go func() { errc <- Run() }()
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
	defer func() { _ = client.Do(http.MethodPost, "/v1/quit", map[string]any{}, nil) }()

	var list ToolList
	if err := client.Do(http.MethodGet, "/v1/tools", nil, &list); err != nil {
		t.Fatal(err)
	}
	// claude and grok, then a cursor row when Cursor Agent is installed.
	if len(list.Tools) < 2 || len(list.Tools) > 3 || list.Enabled == nil {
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
