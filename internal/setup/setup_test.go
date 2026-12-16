package setup

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/store"
)

func run(t *testing.T, input string, opt Options) (string, []string) {
	t.Helper()
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir()) // no claude or grok anywhere
	agents.ForgetCached()         // a cached lookup from an earlier test would still find them
	t.Cleanup(agents.ForgetCached)
	t.Setenv("AIMESSAGE_CLAUDE_BIN", "")
	t.Setenv("AIMESSAGE_GROK_BIN", "")
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(paths.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	var ran []string
	var out bytes.Buffer
	opt.In = strings.NewReader(input)
	opt.Out = &out
	opt.Tools = []string{"claude"}
	opt.Install = func(c string) error { ran = append(ran, c); return nil }
	if err := Run(st, opt); err != nil {
		t.Fatal(err)
	}
	return out.String(), ran
}

func TestSetupOffersToInstallMissingAgent(t *testing.T) {
	out, ran := run(t, "\n\n", Options{})
	if !strings.Contains(out, "claude is not installed. Install it now") {
		t.Fatalf("no offer: %s", out)
	}
	if len(ran) != 1 || !strings.Contains(ran[0], "claude.ai/install.sh") {
		t.Fatalf("installer not run on the default answer: %v", ran)
	}
}

func TestSetupInstallDeclined(t *testing.T) {
	_, ran := run(t, "n\n\n", Options{})
	if len(ran) != 0 {
		t.Fatalf("installed after no: %v", ran)
	}
}

func TestSetupYesInstallsWithoutAsking(t *testing.T) {
	_, ran := run(t, "", Options{Yes: true})
	if len(ran) != 1 {
		t.Fatalf("-y did not install: %v", ran)
	}
}

func TestPickModel(t *testing.T) {
	list := []agents.Model{{ID: "opus", Tool: agents.Claude}, {ID: "grok-4", Tool: agents.Grok}}
	for in, want := range map[string]string{"": "", "2": "grok-4", "1": "opus", "9": "", "sonnet": "sonnet"} {
		if got := pickModel(in, list); got != want {
			t.Errorf("pickModel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSetupPortsCursorAgentToGrokBuild(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", t.TempDir())
	t.Setenv("AIMESSAGE_GROK_BIN", "")
	cursor := filepath.Join(dir, "cursor-agent")
	if err := os.WriteFile(cursor, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AIMESSAGE_CURSOR_BIN", cursor)
	grok := filepath.Join(dir, "grok")
	agents.ForgetCached()
	t.Cleanup(agents.ForgetCached)
	var upgraded string
	var installed []string
	var out bytes.Buffer
	opt := Options{Out: &out, Yes: true,
		Install: func(c string) error { installed = append(installed, c); return nil },
		Upgrade: func(bin string) error {
			upgraded = bin
			return os.WriteFile(grok, []byte("#!/bin/sh\necho grok 9.9\n"), 0o755)
		}}
	info, err := EnsureGrokBuild(bufio.NewReader(strings.NewReader("")), opt, grok)
	if err != nil || info.Path != grok || upgraded != cursor || len(installed) != 0 {
		t.Fatalf("info=%+v err=%v upgraded=%q installed=%v\n%s", info, err, upgraded, installed, out.String())
	}
}

func TestSetupInstallsGrokBuildWhenNoCursorAgent(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "brew"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	t.Setenv("HOME", t.TempDir())
	t.Setenv("AIMESSAGE_GROK_BIN", "")
	t.Setenv("AIMESSAGE_CURSOR_BIN", "")
	agents.ForgetCached()
	t.Cleanup(agents.ForgetCached)
	var installed []string
	var out bytes.Buffer
	opt := Options{Out: &out, Yes: true, Install: func(c string) error { installed = append(installed, c); return nil },
		Upgrade: func(string) error { t.Error("no Cursor Agent to upgrade"); return nil }}
	_, _ = EnsureGrokBuild(bufio.NewReader(strings.NewReader("")), opt, "")
	if len(installed) != 1 || !strings.Contains(installed[0], "brew install --cask grok-build") || !strings.Contains(out.String(), "Grok Build is not installed") {
		t.Fatalf("installed=%v\n%s", installed, out.String())
	}
}
