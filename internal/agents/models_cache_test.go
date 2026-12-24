package agents

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// countingCLI writes a fake CLI that lists one model and counts its runs, and returns its path
// and a function that reads the count.
func countingCLI(t *testing.T, name string) (string, func() int) {
	t.Helper()
	dir := t.TempDir()
	runs := filepath.Join(dir, "runs")
	bin := filepath.Join(dir, name)
	script := "#!/bin/sh\necho run >> '" + runs + "'\necho \"  --model <model>  Model for the session ('opus')\"\necho '* some-model'\necho 'some-model - Some Model'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, func() int {
		raw, err := os.ReadFile(runs)
		if err != nil {
			return 0
		}
		return strings.Count(string(raw), "run\n")
	}
}

// Every cached model list is kept between asks, and ForgetModels and ForgetCached make the next
// ask of each list the CLI again.
func TestForgetModelsReloadsEveryModelList(t *testing.T) {
	ForgetCached()
	t.Cleanup(ForgetCached)
	lists := map[string]func(bin string){
		"claudeModelsCached": func(bin string) { claudeModelsCached(bin) },
		"ClaudeModelsCached": func(bin string) {
			if _, err := ClaudeModelsCached(bin); err != nil {
				t.Fatal(err)
			}
		},
		"grokModelsCached":   func(bin string) { grokModelsCached(bin) },
		"cursorModelsCached": func(bin string) { cursorModelsCached(bin) },
	}
	for name, list := range lists {
		t.Run(name, func(t *testing.T) {
			bin, runs := countingCLI(t, "cli")
			list(bin)
			list(bin)
			if n := runs(); n != 1 {
				t.Fatalf("the CLI ran %d times for two asks, want 1 (kept)", n)
			}
			ForgetModels()
			list(bin)
			if n := runs(); n != 2 {
				t.Fatalf("the CLI ran %d times after ForgetModels, want 2", n)
			}
			ForgetCached()
			list(bin)
			if n := runs(); n != 3 {
				t.Fatalf("the CLI ran %d times after ForgetCached, want 3", n)
			}
		})
	}
}
