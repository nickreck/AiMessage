package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/work"
)

func TestWorkRubricCommandChecksItsArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"bogus"}, {"show", "nope"}, {"show", "grading", "extra"}, {"set"}, {"reset", "nope"}, {"reset", "grading", "extra"}} {
		if err := workRubricCmd(args); !errors.Is(err, errUsage) {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestWorkRubricSetRejectsAFileThatIsNotARubricBeforeCallingTheDaemon(t *testing.T) {
	dir := t.TempDir()
	write := func(name, text string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	if err := rubricSet(write("typo.json", `{"grading_rubrik":{}}`)); err == nil || !strings.Contains(err.Error(), "grading_rubric") {
		t.Fatalf("a misspelled key: %v", err)
	}
	if err := rubricSet(write("empty.json", `{}`)); err == nil || !strings.Contains(err.Error(), "none of") {
		t.Fatalf("an empty object: %v", err)
	}
	if err := rubricSet(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("a missing file")
	}
}

// The MCP server lists the tools the daemon generated for its session, and the shipped ones when
// the daemon cannot be reached.
func TestWorkToolsComeFromTheDaemonWithAFallback(t *testing.T) {
	served := []work.ToolSpec{{Name: "answer_worker", Description: "from the daemon", InputSchema: map[string]any{"type": "object"}}}
	calls := 0
	ok := func(method, path string, in, out any) error {
		calls++
		if method != "POST" || path != "/v1/work/tools" {
			t.Fatalf("%s %s", method, path)
		}
		raw, _ := json.Marshal(map[string]any{"tools": served})
		return json.Unmarshal(raw, out)
	}
	got, _ := workTools("manager", "S1", "tok", ok, 3, time.Millisecond)().([]work.ToolSpec)
	if len(got) != 1 || got[0].Description != "from the daemon" || calls != 1 {
		t.Fatalf("%+v after %d calls", got, calls)
	}
	down := func(string, string, any, any) error { calls++; return errors.New("connection refused") }
	calls = 0
	got, _ = workTools("manager", "S1", "tok", down, 3, time.Millisecond)().([]work.ToolSpec)
	if len(got) != len(work.ToolsFor("manager")) || calls != 3 {
		t.Fatalf("fallback: %d tools after %d calls", len(got), calls)
	}
}
