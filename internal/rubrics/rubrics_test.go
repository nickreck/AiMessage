package rubrics

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/aimessage/internal/factory"
)

func TestWriteReadRemove(t *testing.T) {
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	d := Doc{Markdown: "# Tone\nBe kind.", Checks: []factory.RubricCheck{{Name: "b-two", Script: "print(2)"}, {Name: "a_one", Script: "print(1)"}}}
	if err := Write("tone", d); err != nil {
		t.Fatal(err)
	}
	got, err := Read("tone")
	if err != nil {
		t.Fatal(err)
	}
	if got.Markdown != d.Markdown || len(got.Checks) != 2 || got.Checks[0].Name != "a_one" || got.Checks[1].Script != "print(2)" {
		t.Fatalf("round trip: %+v", got)
	}
	// A rewrite replaces everything, including checks that are gone.
	if err := Write("tone", Doc{Markdown: "x"}); err != nil {
		t.Fatal(err)
	}
	got, _ = Read("tone")
	if len(got.Checks) != 0 || got.Markdown != "x" {
		t.Fatalf("rewrite kept old files: %+v", got)
	}
	if _, err := os.Stat(RubricDir("tone") + ".new"); err == nil {
		t.Fatal("temp folder left behind")
	}
	if err := Remove("tone"); err != nil {
		t.Fatal(err)
	}
	if _, err := Read("tone"); err == nil {
		t.Fatal("removed rubric still reads")
	}
}

func TestValidateLimits(t *testing.T) {
	t.Setenv("AIMESSAGE_HOME", t.TempDir())
	bad := map[string]Doc{
		"big text":   {Markdown: strings.Repeat("a", MaxMarkdownBytes+1)},
		"bad name":   {Checks: []factory.RubricCheck{{Name: "../x", Script: "1"}}},
		"empty":      {Checks: []factory.RubricCheck{{Name: "x", Script: "  "}}},
		"dup":        {Checks: []factory.RubricCheck{{Name: "x", Script: "1"}, {Name: "x", Script: "2"}}},
		"big script": {Checks: []factory.RubricCheck{{Name: "x", Script: strings.Repeat("a", MaxScriptBytes+1)}}},
		"many checks": {Checks: func() []factory.RubricCheck {
			var l []factory.RubricCheck
			for i := range MaxChecks + 1 {
				l = append(l, factory.RubricCheck{Name: "c" + string(rune('a'+i)), Script: "1"})
			}
			return l
		}()},
	}
	for name, d := range bad {
		if err := Write("r", d); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := os.Stat(RubricDir("r")); err == nil {
		t.Error("a refused write created files")
	}
	if err := Write("../evil", Doc{}); err == nil {
		t.Error("path traversal id accepted")
	}
	if _, err := Read(filepath.Join("a", "b")); err == nil {
		t.Error("slash id accepted")
	}
}
