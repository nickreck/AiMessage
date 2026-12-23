//go:build integration

package work

import (
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// checkedOrch is an orchestrator fixture whose work item has a rubric with one check, run by
// a fake runner that returns pass or fail and counts its runs.
type checkedRunner struct {
	mu      sync.Mutex
	pass    bool
	runs    int
	targets []ChecksTarget
	release chan struct{} // when set, a run waits for it
}

func (r *checkedRunner) run(w store.Work, t ChecksTarget, checks []factory.RubricCheck) []factory.CheckResult {
	if r.release != nil {
		<-r.release
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.runs++
	r.targets = append(r.targets, t)
	var out []factory.CheckResult
	for _, c := range checks {
		res := factory.CheckResult{Rubric: rubricOfCheck(c.Name), Name: c.Name, Passed: r.pass}
		if !r.pass {
			res.Output = "AssertionError: tabs found"
		}
		out = append(out, res)
	}
	return out
}

func (r *checkedRunner) count() int { r.mu.Lock(); defer r.mu.Unlock(); return r.runs }

func checkedOrch(t *testing.T, pass bool) (*orchFixture, *checkedRunner) {
	t.Helper()
	f := newOrch(t)
	rub := libraryRubrics()
	// SaveWork never rewrites a recorded rubric (by design), so the test sets the columns itself.
	if _, err := f.st.DB.Exec(`UPDATE work SET rubrics_json=?, rubrics_hash=? WHERE id='w1'`, rub.JSON(), rub.Hash()); err != nil {
		t.Fatal(err)
	}
	r := &checkedRunner{pass: pass}
	f.svc.RunChecks = r.run
	return f, r
}

// waitFor polls until cond holds; checks run in the background.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestChecksRunBeforeTheReviewRequestAndFailedOnesAskForChanges(t *testing.T) {
	f, runner := checkedOrch(t, false)
	runner.release = make(chan struct{})
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.Reconcile("w1")
	builder := f.piece(t, "a").SessionID
	f.builder(t, "a", "report_done", map[string]any{"summary": "built a", "verification": "go test ./..."})

	// While the checks run there is no review request and no reviewer.
	f.orch.Reconcile("w1")
	if n := len(f.entriesOfKind(KindReviewRequested)); n != 0 || f.piece(t, "a").ReviewerSession != "" {
		t.Fatalf("a request must wait for the checks: %d %+v", n, f.piece(t, "a"))
	}
	f.orch.Reconcile("w1") // a second reconcile must not start a second run
	close(runner.release)
	waitFor(t, "the checks entry", func() bool { return len(f.entriesOfKind(KindChecksRun)) == 1 })
	f.orch.Reconcile("w1")
	if runner.count() != 1 {
		t.Fatalf("the checks ran %d times", runner.count())
	}
	if tg := runner.targets[0]; tg.Ref != f.piece(t, "a").Branch || tg.Builder != builder {
		t.Fatalf("target: %+v", tg)
	}
	reqs := f.entriesOfKind(KindReviewRequested)
	if len(reqs) != 1 || !strings.Contains(reqs[0].Body, "house-style/lint: FAILED") || !strings.Contains(reqs[0].Body, "tabs found") ||
		!strings.Contains(reqs[0].Body, "rubric_house_style") || !strings.Contains(reqs[0].Body, "Prefer small functions.") {
		t.Fatalf("the request carries the check results and the rubric: %+v", reqs)
	}

	// The reviewer passes everything; the failed check still decides.
	f.review(t, "a", true)
	reviews := f.entriesOfKind(KindReview)
	if len(reviews) != 1 || reviews[0].Data["verdict"] != factory.VerdictChangesRequested {
		t.Fatalf("a failed check must make the verdict changes_requested: %+v", reviews)
	}
	if !strings.Contains(reviews[0].Body, "Checks that failed") || !strings.Contains(reviews[0].Body, "tabs found") {
		t.Fatalf("the planner is told which check failed and why:\n%s", reviews[0].Body)
	}
	if v := f.svc.Reviews("w1", "a"); len(v) != 1 || len(v[0].Checks) != 2 {
		t.Fatalf("the view carries the checks: %+v", v)
	}
}

func TestPassingChecksLeaveTheVerdictToTheReviewer(t *testing.T) {
	f, runner := checkedOrch(t, true)
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "built a", "verification": "go test ./..."})
	f.orch.Reconcile("w1")
	waitFor(t, "the checks entry", func() bool { return len(f.entriesOfKind(KindChecksRun)) == 1 })
	f.orch.Reconcile("w1")
	f.review(t, "a", true)
	reviews := f.entriesOfKind(KindReview)
	if len(reviews) != 1 || reviews[0].Data["verdict"] != factory.VerdictApproved || runner.count() != 1 {
		t.Fatalf("%+v runs=%d", reviews, runner.count())
	}
}

// Without a runner a check fails with a note; it never passes unchecked.
func TestChecksWithoutARunnerFail(t *testing.T) {
	f, _ := checkedOrch(t, true)
	f.svc.RunChecks = nil
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "built a", "verification": "x"})
	f.orch.Reconcile("w1")
	waitFor(t, "the checks entry", func() bool { return len(f.entriesOfKind(KindChecksRun)) == 1 })
	res := checkResultsOf(f.entriesOfKind(KindChecksRun)[0].Data["results"])
	if len(res) != 2 || res[0].Passed || res[1].Passed {
		t.Fatalf("%+v", res)
	}
}

// A work item whose rubrics have no checks never runs the runner and asks for its review at once.
func TestNoChecksNoRun(t *testing.T) {
	f := newOrch(t)
	runner := &checkedRunner{pass: true}
	f.svc.RunChecks = runner.run
	f.graphWork(t, pieceSpec{"a", 3, nil})
	f.orch.Reconcile("w1")
	f.builder(t, "a", "report_done", map[string]any{"summary": "built a", "verification": "x"})
	if len(f.entriesOfKind(KindReviewRequested)) != 1 || runner.count() != 0 || len(f.entriesOfKind(KindChecksRun)) != 0 {
		t.Fatal("no checks: the request is written by report_done and nothing runs")
	}
}

// The whole-change review waits for its checks too, runs them on the integration tip, and a failed
// check makes it changes_requested whatever the reviewer says.
func TestWholeChangeChecksGateTheIntegrationReview(t *testing.T) {
	f, runner := checkedOrch(t, true)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil})
	f.orch.Reconcile("w1")
	// Pieces are reviewed too, so their checks pass first (the runner passes).
	for _, id := range []string{"a", "b"} {
		f.builder(t, id, "report_done", map[string]any{"summary": "built " + id, "verification": "x"})
		waitFor(t, "checks of "+id, func() bool {
			f.orch.Reconcile("w1")
			return f.piece(t, id).ReviewerSession != ""
		})
		f.review(t, id, true)
		f.manager(t, "accept_piece", map[string]any{"piece": id, "note": "ok"})
	}
	runner.mu.Lock()
	runner.pass = false // the whole-change checks fail
	runner.mu.Unlock()
	waitFor(t, "the whole-change review request", func() bool {
		f.orch.Reconcile("w1")
		for _, e := range f.entriesOfKind(KindReviewRequested) {
			if e.Data["integration"] == true {
				return true
			}
		}
		return false
	})
	last := runner.targets[len(runner.targets)-1]
	if last.Builder != "" || last.Ref != "sha-b" {
		t.Fatalf("the whole-change checks run on the integration tip: %+v", last)
	}
	f.reviewWhole(t, true)
	rv := f.entriesOfKind(KindReview)
	got := rv[len(rv)-1]
	if got.Data["integration"] != true || got.Data["verdict"] != factory.VerdictChangesRequested || !strings.Contains(got.Body, "Checks that failed") {
		t.Fatalf("%+v", got)
	}
}
