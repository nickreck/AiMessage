//go:build integration

package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/ship"
)

// shortHarness is newHarness with a short GUILD_HOME under /tmp so the
// socket path stays below the sun_path limit, plus a stub gh on PATH.
func shortHarness(t *testing.T) (*harness, string) {
	t.Helper()
	// The daemon runs `git commit` itself; a clean CI runner has no global identity.
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@x")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@x")
	home, err := os.MkdirTemp("/tmp", "ac")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(home) })
	t.Setenv("TMPDIR", home) // newHarness uses t.TempDir; keep it short too
	h := newHarness(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "gh.log")
	script := "#!/bin/sh\necho \"$@\" >> '" + log + "'\n" +
		"case \"$1 $2\" in\n" +
		"\"pr create\") echo https://github.com/o/r/pull/7;;\n" +
		"\"pr view\") echo '{\"number\":7,\"url\":\"https://github.com/o/r/pull/7\",\"state\":\"OPEN\",\"title\":\"T\",\"baseRefName\":\"main\",\"headRefName\":\"x\"}';;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	return h, log
}

func TestShipAndPRRoutes(t *testing.T) {
	h, log := shortHarness(t)
	repo := gitRepo(t)
	bare := filepath.Join(filepath.Dir(repo), "origin.git")
	for _, args := range [][]string{{"init", "-q", "--bare", "-b", "main", bare}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("%s", out)
		}
	}
	for _, args := range [][]string{{"remote", "add", "origin", bare}, {"push", "-q", "-u", "origin", "main"}} {
		c := exec.Command("git", args...)
		c.Dir = repo
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", args, out)
		}
	}
	h.want(200, "POST", "/v1/repos", RepoAddRequest{Path: repo}, nil)
	var row sessions.Row
	h.want(200, "POST", "/v1/sessions", sessions.CreateRequest{Repo: "proj", Tool: "claude", Model: "opus", Prompt: "go", Name: "s"}, &row)
	h.want(404, "POST", "/v1/sessions/nope/ship", ship.Request{}, nil)
	h.want(404, "POST", "/v1/sessions/nope/ship/text", nil, nil)

	os.WriteFile(filepath.Join(row.Worktree, "new.txt"), []byte("n\n"), 0o644)
	var txt ship.Text
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/ship/text", nil, &txt)
	if txt.Title == "" {
		t.Fatalf("%+v", txt)
	}
	h.want(400, "POST", "/v1/sessions/"+row.ID+"/ship", ship.Request{Commit: true, Message: " "}, nil)

	// merge with no PR attached must not call gh with number 0.
	h.want(400, "POST", "/v1/sessions/"+row.ID+"/merge", map[string]any{}, nil)

	var res ship.Result
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/ship", ship.Request{Commit: true, Message: "add new", Push: true, OpenPR: true, Title: "T", Base: "main"}, &res)
	if !res.Committed || !res.Pushed || res.PR.Number != 7 {
		t.Fatalf("%+v", res)
	}
	get := func() sessions.Row {
		var r sessions.Row
		h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &r)
		return r
	}
	if r := get(); r.PRNumber != 7 || r.PRURL == "" {
		t.Fatalf("pr not stored: %+v", r.Session)
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/pr", map[string]any{"detach": true}, nil)
	if r := get(); r.PRNumber != 0 {
		t.Fatalf("pr not detached: %+v", r.Session)
	}
	var pr map[string]any
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/pr", map[string]any{"number": 7}, &pr)
	if r := get(); r.PRNumber != 7 || pr["number"].(float64) != 7 {
		t.Fatalf("attach: %+v", r.Session)
	}
	h.want(400, "POST", "/v1/sessions/"+row.ID+"/merge", map[string]any{"method": "bogus"}, nil)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/merge", map[string]any{"method": "squash"}, nil)
	logged, _ := os.ReadFile(log)
	if !strings.Contains(string(logged), "pr merge 7 --squash") {
		t.Fatalf("gh calls: %s", logged)
	}
	if r := get(); !r.Closed || r.PRState != "MERGED" {
		t.Fatalf("merging the session's only PR must close the session: %+v", r.Session)
	}
}

func TestShipUsesSessionBaseBranch(t *testing.T) {
	h, log := shortHarness(t)
	repo := gitRepo(t)
	bare := filepath.Join(filepath.Dir(repo), "origin.git")
	for _, c := range []struct {
		dir  string
		args []string
	}{
		{filepath.Dir(repo), []string{"init", "-q", "--bare", "-b", "main", bare}},
		{repo, []string{"remote", "add", "origin", bare}},
		{repo, []string{"branch", "develop"}},
	} {
		cmd := exec.Command("git", c.args...)
		cmd.Dir = c.dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", c.args, out)
		}
	}
	h.want(200, "POST", "/v1/repos", RepoAddRequest{Path: repo}, nil)
	var row sessions.Row
	h.want(200, "POST", "/v1/sessions", sessions.CreateRequest{Repo: "proj", Tool: "claude", Model: "opus", Prompt: "go", Name: "s", Base: "develop"}, &row)
	os.WriteFile(filepath.Join(row.Worktree, "new.txt"), []byte("n\n"), 0o644)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/ship", ship.Request{Commit: true, Message: "m", Push: true, OpenPR: true, Title: "T"}, nil)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/ship", ship.Request{OpenPR: true, Title: "T", Base: "release"}, nil)
	logged, _ := os.ReadFile(log)
	if !strings.Contains(string(logged), "pr create --base develop ") || !strings.Contains(string(logged), "pr create --base release ") {
		t.Fatalf("gh calls: %s", logged)
	}
}
