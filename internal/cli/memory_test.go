//go:build integration

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/memory"
	"github.com/nickreck/guild/internal/paths"
)

func TestMemoryProjects(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GUILD_HOME", home)
	t.Setenv("GUILD_EMBEDDER", "hash")
	file := filepath.Join(t.TempDir(), "projects.toml")
	t.Setenv("GUILD_PROJECTS_FILE", file)
	_ = os.WriteFile(file, []byte("[[project]]\nkey = \"platform\"\nname = \"Platform\"\nrepos = [\"github.com/acme/api\"]\n"), 0o600)

	svc, err := memory.Open(paths.MemoryDB())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Call("record_fact", map[string]any{"statement": "api uses postgres", "project_key": "github.com/acme/api", "scope": "project"}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Call("record_fact", map[string]any{"statement": "web uses react", "project_key": "github.com/other/web", "scope": "project"}, false); err != nil {
		t.Fatal(err)
	}
	_ = svc.Close()

	var out bytes.Buffer
	if err := memoryProjects(&out, nil); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{file, "found", "This directory:", "Known projects (2)", "platform", "(projects.toml: Platform)", "github.com/other/web"} {
		if !strings.Contains(text, want) {
			t.Errorf("output missing %q:\n%s", want, text)
		}
	}

	out.Reset()
	if err := memoryProjects(&out, []string{"--json"}); err != nil {
		t.Fatal(err)
	}
	var rep projectsReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	if rep.File != file || !rep.FileOK || rep.Cwd == "" || len(rep.Projects) != 2 {
		t.Fatalf("%+v", rep)
	}
	if err := memoryCmd(nil); err == nil {
		t.Fatal("memory with no subcommand must print usage")
	}
}
