//go:build integration

package daemon

import (
	"encoding/json"
	"os"
	"os/exec"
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

// A check that runs too long, or cannot run because python3 is missing, fails with the reason
// (the shared runner's own tests cover how it stops a script and its children).
func TestRubricCheckTimeoutAndMissingPython(t *testing.T) {
	h := newHarness(t)
	fakePython(t, filepath.Join(h.home, "bin"))
	repo := gitRepo(t)
	wk := store.Work{ID: "w1", Repo: repo, Base: "main"}
	slow := []factory.RubricCheck{{Name: "r/slow", Script: "echo started\nsleep 30\n"}}
	h.srv.checkTimeout = 300 * time.Millisecond
	start := time.Now()
	res := h.srv.runRubricChecks(wk, work.ChecksTarget{Ref: "main"}, slow)
	if len(res) != 1 || res[0].Passed || !strings.Contains(res[0].Output, "stopped after 300ms") || !strings.Contains(res[0].Output, "started") || time.Since(start) > 4*time.Second {
		t.Fatalf("timeout: %+v after %s", res, time.Since(start))
	}
	// A PATH with git (for the checkout) but no python3.
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	noPython := t.TempDir()
	if err := os.Symlink(git, filepath.Join(noPython, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", noPython)
	isolateAgents(t)
	if res := h.srv.runRubricChecks(wk, work.ChecksTarget{Ref: "main"}, slow); res[0].Passed || !strings.Contains(res[0].Output, "python3 was not found") {
		t.Fatalf("missing python: %+v", res)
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

// The owner's estimating and routing scripts, saved as rubric files, run when the planner submits a
// graph: they are told the work item's repository, their facts raise the grade of the piece they
// name and their reviewer choice is stored on the graph.
func TestEstimatingAndRoutingScriptsRunOnSubmit(t *testing.T) {
	w := newWorkHarness(t)
	fakePython(t, filepath.Join(w.home, "bin"))
	in := filepath.Join(t.TempDir(), "in.json")
	w.want(200, "POST", "/v1/rubrics/estimating", RubricFileCreate{File: "Risky.py", Content: "cat > '" + in + "'\necho '{\"b\": [\"handles_secrets_or_credentials\"]}'\n"}, nil)
	w.want(200, "POST", "/v1/rubrics/routing", RubricFileCreate{File: "Pick.py", Content: "cat > /dev/null\necho '{\"a\": {\"reviewer\": \"haiku\"}}'\n"}, nil)
	id, mgr := w.plannedWork(5)
	res := w.mustTool(mgr, "submit_plan_graph", graphArg(t, testPiece("a", 1, "pkg/a/**"), testPiece("b", 1, "pkg/b/**")), "")
	if res["status"] != "stored" || res["failed_scripts"] != nil {
		t.Fatalf("reply: %v", res)
	}
	raw, err := os.ReadFile(in)
	if err != nil {
		t.Fatal(err)
	}
	var input factory.EstimatingInput
	if err := json.Unmarshal(raw, &input); err != nil {
		t.Fatal(err)
	}
	repo, _ := filepath.EvalSymlinks(w.repo)
	if got, _ := filepath.EvalSymlinks(input.Repo); got != repo || len(input.Pieces) != 2 {
		t.Fatalf("the script is told the repository %q, want %q", input.Repo, w.repo)
	}
	var g WorkGraphReply
	w.want(200, "GET", "/v1/work/"+id+"/graph", nil, &g)
	if g.Graph == nil || g.Graph.Pieces[0].Grade != 1 || g.Graph.Pieces[1].Grade != 4 {
		t.Fatalf("the script's fact raises b only: %+v", g.Graph)
	}
	stored, ok, err := w.srv.store.LatestGraph(id, 0)
	if err != nil || !ok {
		t.Fatal(err)
	}
	var graph factory.Graph
	_ = json.Unmarshal([]byte(stored.GraphJSON), &graph)
	if sr := graph.Pieces[0].ScriptRoute; sr == nil || sr.Reviewer != "haiku" || !strings.EqualFold(sr.ReviewerScript, "pick") {
		t.Fatalf("a's script route: %+v", sr)
	}
}
