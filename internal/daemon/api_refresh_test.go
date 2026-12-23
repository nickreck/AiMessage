//go:build integration

package daemon

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/gitx"
	"github.com/nickreck/guild/internal/readonly"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@x", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@x")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
	return strings.TrimSpace(string(out))
}

func TestRefreshWorkspaceChecksTheWorkerTipOutAndRebaselinesTheTripwire(t *testing.T) {
	w := newWorkHarness(t)
	w.srv.tw = newTripwire()
	id, mgr, wid := w.runningWork()
	wrow, _ := w.srv.sess.Get(wid)
	mrow, _ := w.srv.sess.Get(mgr)
	scratch := mrow.Worktree

	// The worker commits something.
	if err := os.WriteFile(filepath.Join(wrow.Worktree, "feature.txt"), []byte("done"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, wrow.Worktree, "add", ".")
	gitIn(t, wrow.Worktree, "commit", "-q", "-m", "feature")
	tip := gitIn(t, wrow.Worktree, "rev-parse", "HEAD")

	// The manager's scratch tree holds a stray untracked file: a refresh forces it clean.
	_ = os.WriteFile(filepath.Join(scratch, "stray.txt"), []byte("x"), 0o644)
	res := w.mustTool(mgr, "refresh_workspace", nil, "")
	if res["status"] != "refreshed" || res["sha"] != tip || res["path"] != scratch {
		t.Fatalf("%+v", res)
	}
	if head, _ := gitx.Head(scratch); head != tip {
		t.Fatalf("scratch HEAD %s, want %s", head, tip)
	}
	if _, err := os.Stat(filepath.Join(scratch, "feature.txt")); err != nil {
		t.Fatal("the worker's file is in the manager's tree")
	}
	if _, err := os.Stat(filepath.Join(scratch, "stray.txt")); err == nil {
		t.Fatal("forced clean first")
	}
	if br := gitIn(t, scratch, "rev-parse", "--abbrev-ref", "HEAD"); br != "HEAD" {
		t.Fatalf("detached, got %s", br)
	}
	// The tripwire's baseline was taken again: the checkout is not a violation.
	base, ok := readonly.LoadBaseline(mgr)
	if !ok || base.Head != tip {
		t.Fatalf("%+v", base)
	}
	if v, err := readonly.Violation(scratch, base); err != nil || v != "" {
		t.Fatalf("a refresh must not be reported: %q %v", v, err)
	}
	var reported []string
	w.srv.tw.record = func(id, kind, detail string) { reported = append(reported, detail) }
	w.srv.tw.check(mrow.Session, scratch)
	if len(reported) != 0 {
		t.Fatalf("%v", reported)
	}
	var progress bool
	for _, e := range w.entriesOf(id) {
		if e.Kind == work.KindProgress && e.Data["refreshed"] == true && e.Data["sha"] == tip {
			progress = true
		}
	}
	if !progress {
		t.Fatal("the sha is in the ledger")
	}

	// A ref: any commit of the repository. A bad one, and an option-like one, are refused.
	first := gitIn(t, wrow.Worktree, "rev-parse", "HEAD~1")
	if res = w.mustTool(mgr, "refresh_workspace", map[string]any{"ref": first}, ""); res["sha"] != first {
		t.Fatalf("%+v", res)
	}
	for _, bad := range []string{"nosuchref", "--output=/tmp/x"} {
		if code, _ := w.tool(mgr, "refresh_workspace", map[string]any{"ref": bad}, ""); code != 400 {
			t.Fatalf("%q: %d", bad, code)
		}
	}

	// A pending violation (a tracked file changed and not yet reset) blocks a refresh.
	if err := os.WriteFile(filepath.Join(scratch, "a.txt"), []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _ := w.tool(mgr, "refresh_workspace", nil, ""); code != 400 {
		t.Fatalf("refused while the manager has a pending violation: %d", code)
	}
	// The worker cannot call it.
	if code, _ := w.tool(wid, "refresh_workspace", nil, ""); code == 200 {
		t.Fatal("manager tool")
	}
}

func TestOwnerMessagesToTheWorkerAreMirroredToTheManager(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr, wid := w.runningWork()
	count := func() int {
		n := 0
		for _, e := range w.entriesOf(id) {
			if e.Kind == work.KindDirective && e.Data["mirrored"] == true {
				n++
			}
		}
		return n
	}
	w.want(200, "POST", "/v1/sessions/"+wid+"/chat/send", ChatSendRequest{Text: "use the v2 endpoint please"}, nil)
	if count() != 1 {
		t.Fatalf("%d", count())
	}
	var e store.WorkEntry
	for _, x := range w.entriesOf(id) {
		if x.Data["mirrored"] == true {
			e = x
		}
	}
	if e.FromRole != work.RoleOwner || e.ToRole != work.RoleManager || e.Body != "The owner told the worker: use the v2 endpoint please" {
		t.Fatalf("%+v", e)
	}
	w.pump("the manager is told", func() bool { return w.delivered("The owner told the worker: use the v2 endpoint please") >= 1 })
	// Typing to the manager is not mirrored, and the daemon's own messages to the worker are not
	// the owner's: the count stays one however long the orchestrator runs.
	w.want(200, "POST", "/v1/sessions/"+mgr+"/chat/send", ChatSendRequest{Text: "hello manager"}, nil)
	for i := 0; i < 3; i++ {
		w.pump("tick", func() bool { return true })
	}
	if count() != 1 {
		t.Fatalf("%d", count())
	}
}

func TestBuildersCannotChangeModelButRetryStillWorks(t *testing.T) {
	w := newWorkHarness(t)
	_, mgr, wid := w.runningWork()
	w.want(409, "POST", "/v1/sessions/"+wid+"/model", map[string]any{"model": "haiku"}, nil)
	for _, sid := range []string{mgr, wid} {
		w.want(200, "POST", "/v1/sessions/"+sid+"/retry", nil, nil)
	}
	// An ordinary session still switches.
	row := w.create(sessions.CreateRequest{Repo: w.repo, Tool: "claude", Model: "opus", Name: "plain", Mode: "chat", Prompt: "hi"})
	w.want(200, "POST", "/v1/sessions/"+row.ID+"/model", map[string]any{"model": "haiku"}, nil)
}
