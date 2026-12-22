package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/analytics"
)

func TestParseShot(t *testing.T) {
	o, err := parseShot([]string{"-t", "grok", "fix", "the", "-m", "grok-4", "bug"})
	if err != nil {
		t.Fatal(err)
	}
	if o.tool != "grok" || o.model != "grok-4" || o.prompt != "fix the bug" {
		t.Fatalf("got %+v", o)
	}
	if _, err := parseShot([]string{"hello", "-m"}); err == nil {
		t.Fatal("a flag without a value must fail")
	}
	o, _ = parseShot([]string{"-t", "claude", "--", "-m", "is", "text"})
	if o.prompt != "-m is text" || o.model != "" {
		t.Fatalf("-- should end flags, got %+v", o)
	}
}

func TestBundleContaining(t *testing.T) {
	cases := map[string]string{
		"/Applications/Guild.app/Contents/MacOS/guild-cli": "/Applications/Guild.app",
		"/x/Guild.app/Contents/MacOS/Guild":                "/x/Guild.app",
		"/opt/homebrew/bin/guild":                          "",
	}
	for in, want := range cases {
		if got := bundleContaining(in); got != want {
			t.Errorf("%s: got %q want %q", in, got, want)
		}
	}
}

func TestEveryCommandDispatches(t *testing.T) {
	for _, name := range []string{"repo", "todos", "switch", "ship", "attach", "history", "work"} {
		if !isCommand(name) {
			t.Errorf("%s is not routed", name)
		}
	}
	if isCommand("fix") {
		t.Error("a prompt word must fall through to one shot")
	}
}

func TestHelpTextListsTheWorkCommands(t *testing.T) {
	for _, verb := range []string{"work new", "work ls", "work show", "work plan", "work answer", "work message", "work chat", "work autonomy", "work approve", "work pause", "work cap", "work cancel", "work restart", "work graph", "work pieces", "work piece retry", "work piece skip", "work pr retry", "work route simulate", "work route show", "work rubric show", "work rubric set", "work rubric reset"} {
		if !strings.Contains(helpText, "guild "+verb) {
			t.Errorf("--help lacks %q", verb)
		}
	}
}

func TestParseShotContinueAndNew(t *testing.T) {
	o, err := parseShot([]string{"-c", "keep", "going"})
	if err != nil || !o.cont || o.fresh || o.prompt != "keep going" {
		t.Fatalf("%+v %v", o, err)
	}
	o, err = parseShot([]string{"-n", "-r", "api", "start"})
	if err != nil || !o.fresh || o.cont || o.repo != "api" {
		t.Fatalf("%+v %v", o, err)
	}
	if _, err := parseShot([]string{"-c", "-n", "x"}); err == nil {
		t.Fatal("-c with -n must fail")
	}
}

func TestAnalyticsFlagsValidate(t *testing.T) {
	for _, args := range [][]string{{"--view", "bogus"}, {"--csv", "--json"}, {"--bogus"}, {"--previous", "x"}, {"--from"}} {
		if err := analyticsCmd("analytics", args); err == nil {
			t.Errorf("%v should be a usage error", args)
		}
	}
	if !validAnalyticsView("trends") || validAnalyticsView("nope") {
		t.Fatal("view validation")
	}
}

func TestPrintAnalyticsViews(t *testing.T) {
	rep := analytics.Report{
		From: time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC), To: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC),
		HoursCSV: "repo,2026-12-09\napi,1:00:00\n",
		Repos:    []analytics.RepoStat{{Repo: "api", TypedSec: 60}},
		Time:     []analytics.DayStat{{Day: "2026-12-09", TypedSec: 60}},
		Sessions: []analytics.SessionStat{{SessionID: "abcdef123456", Repo: "api", Tool: "claude"}},
	}
	var b strings.Builder
	printAnalytics(&b, rep, "time", false)
	if !strings.Contains(b.String(), "api") || strings.Contains(b.String(), "SESSIONS") || strings.Contains(b.String(), "abcdef12") {
		t.Fatalf("time view:\n%s", b.String())
	}
	b.Reset()
	printAnalytics(&b, rep, "sessions", false)
	if !strings.Contains(b.String(), "abcdef12") || strings.Contains(b.String(), "2026-12-09") {
		t.Fatalf("sessions view:\n%s", b.String())
	}
	b.Reset()
	printAnalytics(&b, rep, "all", false)
	for _, want := range []string{"HOURS", "ACTIVITY", "SESSIONS", "TRENDS"} {
		if !strings.Contains(b.String(), want) {
			t.Errorf("all view misses %s", want)
		}
	}
}

func TestRepoVerbsAndNearest(t *testing.T) {
	if !isRepoVerb("add") || isRepoVerb("api") {
		t.Fatal("verbs")
	}
	if nearestName("AP", []string{"web", "api"}) != "api" || nearestName("zzz", []string{"api"}) != "" {
		t.Fatal("nearest")
	}
}

func TestDetachKeyFromKeymap(t *testing.T) {
	cases := []struct {
		keymap map[string][]string
		want   byte
		label  string
	}{
		{nil, 0x1c, `Ctrl-\`},
		{map[string][]string{"back": {"ctrl+\\"}}, 0x1c, `Ctrl-\`},
		{map[string][]string{"back": {"cmd+b", "ctrl+]"}}, 0x1d, "Ctrl-]"},
		{map[string][]string{"back": {"ctrl+g"}}, 0x07, "Ctrl-G"},
		{map[string][]string{"back": {"Ctrl+Q"}}, 0x11, "Ctrl-Q"},
		{map[string][]string{"back": {"escape", "ctrl+enter"}}, 0x1c, `Ctrl-\`},
	}
	for _, c := range cases {
		if got, label := detachKeyFor(c.keymap); got != c.want || label != c.label {
			t.Errorf("%v: got %#x %q, want %#x %q", c.keymap, got, label, c.want, c.label)
		}
	}
}

func TestWireGlobalSkipsPreview(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	wired, err := wireGlobal("/Applications/Guild Preview.app/Contents/MacOS/guild-cli")
	if err != nil || wired {
		t.Fatalf("preview: wired=%v err=%v", wired, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".grok")); !os.IsNotExist(err) {
		t.Fatalf("preview wrote hooks: %v", err)
	}
	// A normal build is handed to Wire. Whether the binary exists depends on the
	// machine, so only check that it was not skipped.
	if wired, _ = wireGlobal("/Applications/Guild.app/Contents/MacOS/guild-cli"); !wired {
		t.Fatal("a non-preview build was skipped")
	}
}

// firstTextBlock returns the body of the first ```text fence in a markdown file.
func firstTextBlock(t *testing.T, path string) string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const open = "```text\n"
	start := strings.Index(string(raw), open)
	if start < 0 {
		t.Fatalf("%s has no ```text block", path)
	}
	body := string(raw)[start+len(open):]
	end := strings.Index(body, "\n```")
	if end < 0 {
		t.Fatalf("%s: the ```text block is not closed", path)
	}
	return body[:end]
}

func TestHelpMatchesCommandLineDoc(t *testing.T) {
	doc := firstTextBlock(t, "../../docs/command-line.md")
	if strings.TrimRight(doc, " \n") != strings.TrimRight(helpText, " \n") {
		t.Fatalf("the first text block of docs/command-line.md differs from helpText in internal/cli/cli.go; "+
			"paste the output of `go run ./cmd/guild --help` into the block\n--- docs/command-line.md ---\n%s\n--- helpText ---\n%s", doc, helpText)
	}
}

func TestFirstTextBlockReadsOnlyTheFirstFence(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.md")
	if err := os.WriteFile(path, []byte("# x\n\n```text\none\ntwo\n```\n\n```text\nother\n```\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := firstTextBlock(t, path); got != "one\ntwo" {
		t.Fatalf("got %q", got)
	}
}
