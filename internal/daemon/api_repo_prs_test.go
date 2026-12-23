//go:build integration

package daemon

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/github"
)

// stubGHInPath puts a gh script first on the harness's PATH.
func stubGHInPath(t *testing.T, h *harness, script string) {
	t.Helper()
	bin := filepath.Join(h.home, "bin", "gh")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestRepoPRListBuilder(t *testing.T) {
	prs := []github.OpenPR{{PR: github.PR{Number: 4}, CI: "failing"}}
	if got := repoPRList(prs, nil); got.Error != "" || len(got.PRs) != 1 {
		t.Errorf("success = %+v", got)
	}
	if got := repoPRList(nil, nil); got.PRs == nil || len(got.PRs) != 0 || got.Error != "" {
		t.Errorf("an empty list must be [] with no error: %+v", got)
	}
	got := repoPRList(prs, errors.New("gh pr: not logged in"))
	if got.PRs == nil || len(got.PRs) != 0 || got.Error != "gh pr: not logged in" {
		t.Errorf("failure = %+v, want an empty list and the reason", got)
	}
	long := repoPRList(nil, errors.New(strings.Repeat("é", 500)))
	if n := len([]rune(long.Error)); n != maxPRListError+1 || !strings.HasSuffix(long.Error, "…") {
		t.Errorf("a long reason must be cut to %d characters and an ellipsis, got %d", maxPRListError, n)
	}
}

func TestRepoPRsEndpoint(t *testing.T) {
	h := newHarness(t)
	var added RepoAddReply
	h.want(200, "POST", "/v1/repos", RepoAddRequest{Path: gitRepo(t)}, &added)
	path := "/v1/repos/" + added.Name + "/prs"

	stubGHInPath(t, h, `echo '[{"number":9,"url":"u","state":"OPEN","title":"Fix it","baseRefName":"main","headRefName":"fix","reviewDecision":"CHANGES_REQUESTED","isDraft":true,"statusCheckRollup":[{"__typename":"CheckRun","name":"test","workflowName":"CI","status":"COMPLETED","conclusion":"FAILURE","startedAt":"2026-01-01T10:00:00Z"}]}]'`)
	var raw map[string]any
	h.want(200, "GET", path, nil, &raw)
	if _, has := raw["error"]; has {
		t.Errorf("no error expected on success: %v", raw)
	}
	var ok RepoPRList
	h.want(200, "GET", path, nil, &ok)
	if len(ok.PRs) != 1 {
		t.Fatalf("%+v", ok)
	}
	if p := ok.PRs[0]; p.Number != 9 || p.Head != "fix" || p.CI != "failing" || p.Review != "CHANGES_REQUESTED" || !p.Draft {
		t.Errorf("pr = %+v", p)
	}

	stubGHInPath(t, h, "echo '[]'")
	var empty RepoPRList
	h.want(200, "GET", path, nil, &empty)
	if empty.PRs == nil || len(empty.PRs) != 0 || empty.Error != "" {
		t.Errorf("no open PRs = %+v", empty)
	}

	stubGHInPath(t, h, "echo 'gh: not logged in' >&2; exit 1")
	var failed RepoPRList
	h.want(200, "GET", path, nil, &failed)
	if len(failed.PRs) != 0 || !strings.Contains(failed.Error, "not logged in") {
		t.Errorf("a gh failure = %+v, want empty prs and the reason", failed)
	}

	h.want(404, "GET", "/v1/repos/nope/prs", nil, nil)
}
