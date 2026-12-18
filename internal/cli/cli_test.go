package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/aimessage/internal/analytics"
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
		"/Applications/AiMessage.app/Contents/MacOS/aimessage-cli": "/Applications/AiMessage.app",
		"/x/AiMessage.app/Contents/MacOS/AiMessage":                "/x/AiMessage.app",
		"/opt/homebrew/bin/aimessage":                              "",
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
		if !strings.Contains(helpText, "aimessage "+verb) {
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
	wired, err := wireGlobal("/Applications/AiMessage Preview.app/Contents/MacOS/aimessage-cli")
	if err != nil || wired {
		t.Fatalf("preview: wired=%v err=%v", wired, err)
	}
	if _, err := os.Stat(filepath.Join(home, ".grok")); !os.IsNotExist(err) {
		t.Fatalf("preview wrote hooks: %v", err)
	}
	// A normal build is handed to Wire. Whether the binary exists depends on the
	// machine, so only check that it was not skipped.
	if wired, _ = wireGlobal("/Applications/AiMessage.app/Contents/MacOS/aimessage-cli"); !wired {
		t.Fatal("a non-preview build was skipped")
	}
}
