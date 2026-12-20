package naming

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClean(t *testing.T) {
	cases := map[string]string{
		"Add password login":                "Add password login",
		"  \"Add password login.\"  \n":     "Add password login",
		"\n\nName: Fix flaky CI\nmore text": "Fix flaky CI",
		"**Refactor the session store**":    "Refactor the session store",
		"# Dark mode toggle":                "Dark mode toggle",
		"“Rename sessions”":                 "Rename sessions",
		"":                                  "",
		"   \n  ":                           "",
		"Time: 3pm meeting":                 "Time: 3pm meeting",
		strings.Repeat("word ", 30):         strings.TrimSpace(strings.Repeat("word ", 12)),
	}
	for in, want := range cases {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBriefClipsLongPrompts(t *testing.T) {
	b := Brief(strings.Repeat("x", 5000))
	if n := strings.Count(b, "x"); n != promptRunes {
		t.Fatalf("brief carries %d prompt runes, want %d", n, promptRunes)
	}
}

func TestNameRunsTheCheapModel(t *testing.T) {
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "args")
	bin := filepath.Join(dir, "claude")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > '" + argsFile + "'\necho '\"Add password login.\"'\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := Name(bin, "Let people sign in with a password", 15*time.Second); got != "Add password login" {
		t.Fatalf("Name = %q", got)
	}
	raw, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "--model\n"+CheapModel+"\n") {
		t.Fatalf("claude was not asked for %s: %s", CheapModel, raw)
	}
}

func TestNameIsEmptyWithoutClaudeOrOnFailure(t *testing.T) {
	if got := Name("", "anything", time.Second); got != "" {
		t.Fatalf("no binary: %q", got)
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "claude")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho oops >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := Name(bin, "anything", 15*time.Second); got != "" {
		t.Fatalf("failing claude: %q", got)
	}
	if got := Name(bin, "   ", 15*time.Second); got != "" {
		t.Fatalf("empty prompt: %q", got)
	}
}
