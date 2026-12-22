package cloudsync

import (
	"encoding/json"
	"strings"
	"testing"
)

func testScrubber() scrubber {
	return newScrubber(
		root{"/Users/a/src/app", "[repo]"},
		root{"/Users/a/.guild/worktrees", "[worktrees]"},
		root{"/Users/a/.guild", "[guild]"},
		root{"/Users/a", "~"},
	)
}

func TestScrubReplacesEachRoot(t *testing.T) {
	sc := testScrubber()
	for in, want := range map[string]string{
		"edit /Users/a/src/app/main.go":                    "edit [repo]/main.go",
		"in /Users/a/src/app":                              "in [repo]",
		"cd /Users/a/.guild/worktrees/guild/agent-x && ls": "cd [worktrees]/guild/agent-x && ls",
		"log at /Users/a/.guild/logs/daemon.log":           "log at [guild]/logs/daemon.log",
		"see /Users/a/Desktop/x.png, then /Users/a":        "see ~/Desktop/x.png, then ~",
		`"/Users/a/src/app"`:                               `"[repo]"`,
		"twice /Users/a/x and /Users/a/y":                  "twice ~/x and ~/y",
		"nothing local here":                               "nothing local here",
	} {
		if got := sc.scrub(in); got != want {
			t.Errorf("scrub(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScrubLeavesLongerNamesAlone(t *testing.T) {
	sc := testScrubber()
	for in, want := range map[string]string{
		"/Users/ab/notes.txt":             "/Users/ab/notes.txt",
		"/Users/a.b/x":                    "/Users/a.b/x",
		"/Users/a-2/x":                    "/Users/a-2/x",
		"/Users/a/src/application/x":      "~/src/application/x",
		"/Users/a/.guildx":                "~/.guildx",
		"/Users/a/.guild/worktreesold/x":  "[guild]/worktreesold/x",
		"/Users/a/src/app2 and /Users/ab": "~/src/app2 and /Users/ab",
	} {
		if got := sc.scrub(in); got != want {
			t.Errorf("scrub(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestScrubberSkipsUnsetAndRootFolders(t *testing.T) {
	sc := newScrubber(root{"", "[repo]"}, root{"/", "<root>"}, root{"relative/dir", "<rel>"}, root{"/Users/a/", "~"})
	if len(sc.roots) != 1 || sc.roots[0].path != "/Users/a" {
		t.Fatalf("roots %+v, want only /Users/a", sc.roots)
	}
	if got := sc.scrub("/etc/hosts and relative/dir"); got != "/etc/hosts and relative/dir" {
		t.Errorf("scrub = %q", got)
	}
}

func TestCleanScrubsAndRedactsEveryString(t *testing.T) {
	sc := testScrubber()
	body := map[string]any{
		"title":   "fix /Users/a/src/app/x.go",
		"nested":  []any{map[string]any{"body": "token=ghp_abcdefghijklmnop1234 in /Users/a/.guild/state"}},
		"count":   json.Number("12345678901234567890"),
		"ratio":   1.5,
		"done":    true,
		"nothing": nil,
	}
	raw, hash, err := sc.clean(body)
	if err != nil {
		t.Fatal(err)
	}
	s := string(raw)
	for _, bad := range []string{"/Users/a", "ghp_abcdefghijklmnop1234"} {
		if strings.Contains(s, bad) {
			t.Errorf("clean left %q in %s", bad, s)
		}
	}
	for _, want := range []string{`"title":"fix [repo]/x.go"`, `[guild]/state`, `[REDACTED]`, `"count":12345678901234567890`, `"ratio":1.5`, `"done":true`, `"nothing":null`} {
		if !strings.Contains(s, want) {
			t.Errorf("clean lost %s: %s", want, s)
		}
	}
	_, again, _ := sc.clean(body)
	if hash == "" || hash != again {
		t.Errorf("hash %q then %q, want a stable hash", hash, again)
	}
	_, other, _ := sc.clean(map[string]any{"title": "something else"})
	if other == hash {
		t.Error("two bodies share a hash")
	}
}

func TestScrubPathsCutsOtherPathsToBaseNames(t *testing.T) {
	sc := testScrubber()
	for in, want := range map[string]string{
		"Read /Volumes/work/secret/plan.md":            "Read plan.md",
		"cat /tmp/x/creds":                             "cat creds",
		"ls ~/x/y":                                     "ls y",
		`type C:\Users\x\f.txt`:                        "type f.txt",
		"type C:/Users/x/f.txt":                        "type f.txt",
		"edit /Users/a/src/app/main.go":                "edit [repo]/main.go",
		"open /Users/a/Desktop/x.png":                  "open ~/Desktop/x.png",
		"cd /Users/a/.guild/worktrees/g/x && make":     "cd [worktrees]/g/x && make",
		"[tool Read: /Volumes/work/plan.md]":           "[tool Read: plan.md]",
		`grep -r "TODO" "/etc/hosts" --file=/tmp/p/q`:  `grep -r "TODO" "hosts" --file=q`,
		"cp /tmp/a /tmp/b":                             "cp a b",
		"fetch https://github.com/acme/app/pulls/1":    "fetch https://github.com/acme/app/pulls/1",
		"see file:///tmp/x and git@github.com:a/b.git": "see file:///tmp/x and git@github.com:a/b.git",
		"go test ./internal/... and a/b, then / and ~": "go test ./internal/... and a/b, then / and ~",
		"cd ~/ then C:\\":                              "cd ~/ then C:\\",
	} {
		if got := sc.scrubPaths(in); got != want {
			t.Errorf("scrubPaths(%q) = %q, want %q", in, got, want)
		}
	}
}
