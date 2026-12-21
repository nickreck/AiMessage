package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// fakePython puts a python3 on PATH that runs its script with sh, so the tests do not depend on
// the Python of the machine and the check scripts are shell.
func fakePython(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "python3"), []byte("#!/bin/sh\nexec sh \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestRunRubricChecks(t *testing.T) {
	h := newHarness(t)
	fakePython(t, filepath.Join(h.home, "bin"))
	repo := gitRepo(t)
	gitIn(t, repo, "checkout", "-q", "-b", "feat")
	if err := os.WriteFile(filepath.Join(repo, "feature.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, repo, "add", ".")
	gitIn(t, repo, "commit", "-q", "-m", "feature")
	gitIn(t, repo, "checkout", "-q", "main")

	wk := store.Work{ID: "w1", Repo: repo, Base: "main"}
	checks := []factory.RubricCheck{
		{Name: "r/has-feature", Script: "test -f feature.txt\n"},
		{Name: "r/is-clean", Script: "echo \"on $GUILD_BRANCH\"; echo bad >&2; exit 3\n"},
		{Name: "r/no-guild-env", Script: "test -z \"$GUILD_HOME\"\n"},
	}
	h.srv.checkTimeout = 5 * time.Second
	res := h.srv.runRubricChecks(wk, work.ChecksTarget{Ref: "feat"}, checks)
	if len(res) != 3 || !res[0].Passed || res[0].Rubric != "r" || res[1].Passed || !res[2].Passed {
		t.Fatalf("%+v", res)
	}
	if !strings.Contains(res[1].Output, "on feat") || !strings.Contains(res[1].Output, "bad") || !strings.Contains(res[1].Output, "exit status 3") {
		t.Fatalf("a failure carries the end of the output and the exit: %q", res[1].Output)
	}
	// The branch under check is what the scripts see: main has no feature.txt.
	if res := h.srv.runRubricChecks(wk, work.ChecksTarget{Ref: "main"}, checks[:1]); res[0].Passed {
		t.Fatalf("main has no feature.txt: %+v", res)
	}
	// Nothing is left behind: no checkout, no registered worktree, the repo is untouched.
	if out := gitIn(t, repo, "worktree", "list"); strings.Count(out, "\n") != 0 {
		t.Fatalf("a check checkout was left registered:\n%s", out)
	}
	if left, _ := filepath.Glob(filepath.Join(h.home, "worktrees", "checks-*")); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
	if out := gitIn(t, repo, "status", "--porcelain"); strings.Contains(out, "feature") {
		t.Fatalf("the repo changed: %s", out)
	}
	// A ref that does not exist fails every check, with the reason.
	if res := h.srv.runRubricChecks(wk, work.ChecksTarget{Ref: "nope"}, checks); res[0].Passed || !strings.Contains(res[0].Output, "could not run") {
		t.Fatalf("%+v", res)
	}
}

func TestRubricCheckTimeoutAndMissingPython(t *testing.T) {
	h := newHarness(t)
	fakePython(t, filepath.Join(h.home, "bin"))
	script := filepath.Join(t.TempDir(), "slow.sh")
	if err := os.WriteFile(script, []byte("echo started\nsleep 30\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	ok, out := runCheck(t.TempDir(), script, os.Environ(), 300*time.Millisecond)
	// The script's own child (sleep) must die with it: while it lived it held the output pipe and the
	// check waited out the 5 second WaitDelay.
	if ok || !strings.Contains(out, "stopped after") || !strings.Contains(out, "started") || time.Since(start) > 3*time.Second {
		t.Fatalf("timeout: %v %q after %s", ok, out, time.Since(start))
	}
	t.Setenv("PATH", t.TempDir())
	if ok, out := runCheck(t.TempDir(), script, os.Environ(), time.Second); ok || !strings.Contains(out, "python3 was not found") {
		t.Fatalf("missing python: %v %q", ok, out)
	}
}

func TestTailWriterKeepsTheEnd(t *testing.T) {
	w := &tailWriter{max: 10}
	for i := 0; i < 5; i++ {
		_, _ = w.Write([]byte("0123456789"))
	}
	_, _ = w.Write([]byte("END"))
	if got := w.String(); len(got) > 10 || !strings.HasSuffix(got, "END") {
		t.Fatalf("%q", got)
	}
}

// A code-review script of the owner's runs as the check review/<name> on the piece's branch when
// its builder reports done, and a failure asks for changes even when the reviewer passes everything.
func TestCodeReviewScriptsRunAsChecksOnTheBranch(t *testing.T) {
	w := newBuildersHarness(t)
	fakePython(t, filepath.Join(w.home, "bin"))
	w.srv.checkTimeout = 15 * time.Second
	w.want(200, "POST", "/v1/rubrics/code-review", RubricFileCreate{File: "Has feature.py", Content: "test -f pkg/a/a.txt\n"}, nil)
	w.want(200, "POST", "/v1/rubrics/code-review", RubricFileCreate{File: "No todo.py", Content: "if grep -rq TODO pkg; then echo 'a TODO is left'; exit 1; fi\n"}, nil)
	id, mgr := w.plannedWork(1)
	w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 1, "pkg/a/**")), "")
	w.mustTool(mgr, "submit_plan", nil, "")
	a := w.waitPiece(id, "a", "building")
	w.commitBuilder(t, a, "pkg/a/a.txt", "TODO\n")
	w.mustTool(a.Session, "report_done", map[string]any{"summary": "built a", "verification": "ok"}, "")

	r := w.waitReviewer(id, "a")
	var checks []store.WorkEntry
	w.pump("the checks are recorded", func() bool { checks = entriesOfKind(w.entriesOf(id), work.KindChecksRun); return len(checks) == 1 })
	raw, _ := json.Marshal(checks[0].Data["results"])
	var res []factory.CheckResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if len(res) != 2 || res[0].Name != "review/has-feature" || !res[0].Passed || res[0].Rubric != "review" ||
		res[1].Name != "review/no-todo" || res[1].Passed || !strings.Contains(res[1].Output, "a TODO is left") {
		t.Fatalf("the scripts ran on the branch: %+v", res)
	}
	plan := w.mustTool(r.ReviewerSession, "get_plan", nil, "")
	w.submitReviewWith(r.ReviewerSession, plan["review"].(map[string]any)["items"].([]any), true)
	var reviews []store.WorkEntry
	w.pump("the review is recorded", func() bool { reviews = entriesOfKind(w.entriesOf(id), work.KindReview); return len(reviews) == 1 })
	if reviews[0].Data["verdict"] != factory.VerdictChangesRequested || !strings.Contains(reviews[0].Body, "review/no-todo") {
		t.Fatalf("a failed script must ask for changes: %v\n%s", reviews[0].Data["verdict"], reviews[0].Body)
	}
}

// The checks of a work item recorded before rubrics were files per use (library documents with
// checks) still run, named <document id>/<check>.
func TestOldSnapshotChecksStillRun(t *testing.T) {
	h := newHarness(t)
	fakePython(t, filepath.Join(h.home, "bin"))
	repo := gitRepo(t)
	old := factory.DefaultRubrics()
	old.Library = []factory.RubricDoc{{ID: "style", Name: "Style", Markdown: "Be kind.", Checks: []factory.RubricCheck{{Name: "lint", Script: "exit 4\n"}}}}
	h.srv.checkTimeout = 5 * time.Second
	res := h.srv.runRubricChecks(store.Work{ID: "w1", Repo: repo, Base: "main"}, work.ChecksTarget{Ref: "main"}, old.Checks())
	if len(res) != 1 || res[0].Name != "style/lint" || res[0].Rubric != "style" || res[0].Passed || !strings.Contains(res[0].Output, "exit status 4") {
		t.Fatalf("%+v", res)
	}
}
