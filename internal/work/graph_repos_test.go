//go:build integration

package work

import (
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/factory"
	"github.com/nickreck/guild/internal/store"
)

// mobileRubrics are rubrics of the extra project mobile: a library rubric and check of its own.
func mobileRubrics() factory.Rubrics {
	r := factory.DefaultRubrics()
	r.Library = []factory.RubricDoc{{ID: "mobile-style", Name: "Mobile style", Markdown: "Views stay small.", Checks: []factory.RubricCheck{{Name: "swiftlint", Script: "print(3)"}}}}
	return r
}

// inProjects gives the fixture's work item w1 two extra projects: mobile, with rubrics of its own,
// and cloud.
func (f *orchFixture) inProjects(t *testing.T, mobile factory.Rubrics) {
	t.Helper()
	if _, err := f.st.UpdateWork("w1", func(w *store.Work) error {
		w.ExtraRepos = []store.WorkRepo{{Repo: "mobile", Base: "main"}, {Repo: "cloud"}}
		RecordRepoRubrics(&w.ExtraRepos[0], mobile)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func (f *fakeAgents) preparedRepos() []string {
	f.gmu.Lock()
	defer f.gmu.Unlock()
	return append([]string(nil), f.preparedIn...)
}

// wholeChangeRequest waits for the request of the whole-change review.
func (f *orchFixture) wholeChangeRequest(t *testing.T) store.WorkEntry {
	t.Helper()
	var req store.WorkEntry
	waitFor(t, "the whole-change review request", func() bool {
		f.orch.Reconcile("w1")
		for _, e := range f.entriesOfKind(KindReviewRequested) {
			if e.Data["integration"] == true {
				req = e
			}
		}
		return req.ID != 0
	})
	return req
}

// A piece is built from its own project's integration branch and merged there; a project no
// piece changes gets no integration branch. Each piece's reviewer is in the piece's project, and
// the whole change's reviewer has every project at its tip.
func TestPiecesBuildMergeAndAreReviewedInTheirOwnProject(t *testing.T) {
	f := newOrch(t)
	f.inProjects(t, factory.DefaultRubrics()) // no checks: the reviews follow report_done at once
	f.graphWorkIn(t, map[string]string{"m": "mobile"}, pieceSpec{"a", 1, nil}, pieceSpec{"m", 1, nil})
	f.orch.Reconcile("w1")
	if got := f.agents.preparedRepos(); !slices.Equal(got, []string{"", "mobile"}) {
		t.Fatalf("integration branches prepared in %q, want the primary and mobile only (cloud has no piece)", got)
	}
	w, _ := f.st.GetWork("w1")
	sa, _ := f.agents.specFor("a")
	sm, _ := f.agents.specFor("m")
	if sa.Repo != "" || sm.Repo != "mobile" || sa.Base != w.IntegrationBranch || sm.Base != w.IntegrationBranch {
		t.Fatalf("each builder starts in its piece's project from the integration branch: %+v %+v", sa, sm)
	}

	f.finishPiece(t, "a")
	f.finishPiece(t, "m")
	f.agents.gmu.Lock()
	merged, mergedIn := append([]string(nil), f.agents.merges...), append([]string(nil), f.agents.mergedIn...)
	f.agents.gmu.Unlock()
	if !slices.Equal(merged, []string{"a", "m"}) || !slices.Equal(mergedIn, []string{"", "mobile"}) {
		t.Fatalf("merged %v in %q, want a in the primary and m in mobile", merged, mergedIn)
	}
	var reviewers []string
	for _, s := range f.agents.reviewerSpecs() {
		reviewers = append(reviewers, s.Piece+":"+strings.Join(s.Repos, ","))
	}
	if len(reviewers) < 2 || !slices.Equal(reviewers[:2], []string{"a:", "m:mobile"}) {
		t.Fatalf("piece reviewers in %q, want each in its piece's project", reviewers)
	}

	req := f.wholeChangeRequest(t)
	w, _ = f.st.GetWork("w1")
	if want := "r@sha-a mobile@sha-m"; req.Data["tip"] != want {
		t.Fatalf("the whole change is reviewed at %v, want %s", req.Data["tip"], want)
	}
	if !strings.Contains(req.Body, "- r: sha-a\n") || !strings.Contains(req.Body, "- mobile: sha-m\n") {
		t.Fatalf("the request lists each project's commit:\n%s", req.Body)
	}
	waitFor(t, "the whole-change reviewer", func() bool {
		f.orch.Reconcile("w1")
		specs := f.agents.reviewerSpecs()
		return len(specs) == 3
	})
	whole := f.agents.reviewerSpecs()[2]
	if whole.Piece != "" || whole.Ref != w.IntegrationBranch || !slices.Equal(whole.Repos, []string{"", "mobile"}) {
		t.Fatalf("the whole-change reviewer: %+v, want the integration branch in the primary and mobile", whole)
	}
}

// A project's tip is the newest merge of one of its pieces; a merge recorded without a project is
// the primary one's. The whole-change target is the bare tip with one project, and moves when
// either project's tip does.
func TestIntegrationTipsArePerProject(t *testing.T) {
	f := newOrch(t)
	f.inProjects(t, mobileRubrics())
	w, _ := f.st.GetWork("w1")
	merge := func(piece, repo, sha string) {
		t.Helper()
		data := map[string]any{"piece": piece, "sha": sha}
		if repo != "" {
			data["repo"] = repo
		}
		if _, _, err := f.st.AppendEntry(store.WorkEntry{WorkID: "w1", Kind: KindPieceMerged, FromRole: RoleSystem, ToRole: RoleOwner, Title: "merged", Data: data, IdemKey: "merged:" + sha}); err != nil {
			t.Fatal(err)
		}
	}
	if got := f.svc.IntegrationTarget(w); got != "" {
		t.Fatalf("nothing merged, target %q", got)
	}
	merge("a", "", "s1")
	if got := f.svc.IntegrationTarget(w); got != "s1" {
		t.Fatalf("one project: target %q, want its bare tip as before", got)
	}
	merge("m", "mobile", "m1")
	both := f.svc.IntegrationTarget(w)
	if both != "r@s1 mobile@m1" {
		t.Fatalf("target %q, want both projects' tips", both)
	}
	merge("m2", "mobile", "m2")
	moved := f.svc.IntegrationTarget(w)
	if moved == both || f.svc.IntegrationTip(w, "mobile") != "m2" || f.svc.IntegrationTip(w, "") != "s1" {
		t.Fatalf("mobile moved: target %q (was %q), tips %+v", moved, both, f.svc.IntegrationTips(w))
	}
	merge("b", "", "s2")
	if got := f.svc.IntegrationTarget(w); got == moved || got != "r@s2 mobile@m2" {
		t.Fatalf("the primary moved: target %q (was %q)", got, moved)
	}
	if got := f.svc.IntegrationTip(w, "cloud"); got != "" {
		t.Fatalf("cloud has no merged piece, tip %q", got)
	}
}

// projectRunner is a check runner that fails every check of the projects in fail and records
// what it ran.
type projectRunner struct {
	mu   sync.Mutex
	fail map[string]bool
	runs []string // "<project>@<ref>: <check names>"
}

func (r *projectRunner) run(w store.Work, t ChecksTarget, checks []factory.RubricCheck) []factory.CheckResult {
	r.mu.Lock()
	defer r.mu.Unlock()
	var names []string
	var out []factory.CheckResult
	for _, c := range checks {
		names = append(names, c.Name)
		out = append(out, factory.CheckResult{Rubric: rubricOfCheck(c.Name), Name: c.Name, Passed: !r.fail[t.Repo]})
	}
	r.runs = append(r.runs, t.Repo+"@"+t.Ref+": "+strings.Join(names, ","))
	return out
}

func (r *projectRunner) ran() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.runs...)
}

func (r *projectRunner) failIn(repo string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.fail[repo] = true
}

// checkedProjects is a fixture whose work item changes the primary project, with the library
// rubrics, and mobile, with its own; checks run through a projectRunner.
func checkedProjects(t *testing.T) (*orchFixture, *projectRunner) {
	t.Helper()
	f := newOrch(t)
	rub := libraryRubrics()
	if _, err := f.st.DB.Exec(`UPDATE work SET rubrics_json=?, rubrics_hash=? WHERE id='w1'`, rub.JSON(), rub.Hash()); err != nil {
		t.Fatal(err)
	}
	f.inProjects(t, mobileRubrics())
	r := &projectRunner{fail: map[string]bool{}}
	f.svc.RunChecks = r.run
	f.graphWorkIn(t, map[string]string{"m": "mobile"}, pieceSpec{"a", 1, nil}, pieceSpec{"m", 1, nil})
	f.orch.Reconcile("w1")
	return f, r
}

// reviewAfterChecks reports piece id done, waits for its checks and its reviewer, has it approve
// and accepts it.
func (f *orchFixture) reviewAfterChecks(t *testing.T, id string) {
	t.Helper()
	f.builder(t, id, "report_done", map[string]any{"summary": "built " + id, "verification": "x"})
	waitFor(t, "checks of "+id, func() bool {
		f.orch.Reconcile("w1")
		return f.piece(t, id).ReviewerSession != ""
	})
	f.review(t, id, true)
	f.manager(t, "accept_piece", map[string]any{"piece": id, "note": "ok"})
}

// A piece's checks run in its project with that project's rubrics, and its review request carries
// that project's written rubrics.
func TestPieceChecksAndReviewUseThePiecesProject(t *testing.T) {
	f, runner := checkedProjects(t)
	a, m := f.piece(t, "a"), f.piece(t, "m")
	f.reviewAfterChecks(t, "a")
	f.reviewAfterChecks(t, "m")
	want := []string{"@" + a.Branch + ": house-style/lint,scripts-only/vet", "mobile@" + m.Branch + ": mobile-style/swiftlint"}
	if got := runner.ran(); !slices.Equal(got, want) {
		t.Fatalf("checks ran %q, want %q", got, want)
	}
	for _, e := range f.entriesOfKind(KindReviewRequested) {
		switch e.Data["piece"] {
		case "a":
			if !strings.Contains(e.Body, "House style") || strings.Contains(e.Body, "Mobile style") {
				t.Fatalf("a's request carries the primary project's rubrics:\n%s", e.Body)
			}
		case "m":
			if !strings.Contains(e.Body, "Mobile style") || strings.Contains(e.Body, "House style") {
				t.Fatalf("m's request carries mobile's rubrics:\n%s", e.Body)
			}
		}
	}
}

// The whole change's checks run on each project's tip with its rubrics, and a failure in either
// project asks for changes whatever the reviewer says.
func TestWholeChangeChecksRunInEveryProject(t *testing.T) {
	for _, failing := range []string{"", "mobile"} {
		t.Run("failing in "+orDefault(failing, "the primary"), func(t *testing.T) {
			f, runner := checkedProjects(t)
			f.reviewAfterChecks(t, "a")
			f.reviewAfterChecks(t, "m")
			runner.failIn(failing)
			f.wholeChangeRequest(t)
			got := runner.ran()[2:]
			want := []string{"@sha-a: house-style/lint,scripts-only/vet", "mobile@sha-m: mobile-style/swiftlint"}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Fatalf("whole-change checks ran %q, want %q", got, want)
			}
			f.reviewWhole(t, true)
			rv := f.entriesOfKind(KindReview)
			last := rv[len(rv)-1]
			if last.Data["integration"] != true || last.Data["verdict"] != factory.VerdictChangesRequested {
				t.Fatalf("a failed check in %q must ask for changes: %+v", failing, last.Data)
			}
			wantFailed := "(" + orDefault(failing, "r") + ")"
			if !strings.Contains(last.Body, wantFailed) {
				t.Fatalf("the failed checks name their project %s:\n%s", wantFailed, last.Body)
			}
		})
	}
}

// Submitting a whole-change review only reads the recorded checks: a project tip whose checks were
// never recorded does not count as passed, asks for changes and is named, and no run starts.
func TestWholeChangeReviewWithAProjectsChecksMissingAsksForChanges(t *testing.T) {
	f, runner := checkedProjects(t)
	f.reviewAfterChecks(t, "a")
	f.reviewAfterChecks(t, "m")
	f.wholeChangeRequest(t)
	runs := len(runner.ran())
	tips := []RepoTip{{Tip: "sha-a"}, {Repo: "mobile", Tip: "m-unchecked"}}
	w, _ := f.st.GetWork("w1")
	target := integrationTarget(w, tips)
	if _, _, err := f.st.AppendEntry(store.WorkEntry{WorkID: "w1", Kind: KindReviewRequested, FromRole: RoleSystem, ToRole: RoleReviewer, Title: "Review the whole change, round 2", Body: "review",
		Data: map[string]any{"piece": "", "integration": true, "round": 2, "tip": target, "tips": tips, "branch": w.IntegrationBranch}, IdemKey: "intreview:w1:" + target}); err != nil {
		t.Fatal(err)
	}
	f.reviewWhole(t, true)
	rv := f.entriesOfKind(KindReview)
	last := rv[len(rv)-1]
	if last.Data["tip"] != target || last.Data["verdict"] != factory.VerdictChangesRequested {
		t.Fatalf("checks never recorded for mobile must ask for changes: %+v", last.Data)
	}
	if !strings.Contains(last.Body, "The checks of mobile at m-unchecked were not recorded") {
		t.Fatalf("the missing checks name their project:\n%s", last.Body)
	}
	time.Sleep(200 * time.Millisecond) // a short window: no run may start from the submit
	if got := runner.ran(); len(got) != runs {
		t.Fatalf("submitting a review started checks: %q", got[runs:])
	}
}
