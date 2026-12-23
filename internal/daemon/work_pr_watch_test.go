//go:build integration

package daemon

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/analytics"
	"github.com/nickreck/guild/internal/github"
	"github.com/nickreck/guild/internal/recap"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// prHarness is a commission whose draft pull request #7 is open (phase pr_open), with a gh on the PATH
// that answers from files the test writes: pr.json for `gh pr view`, inline.json for the inline
// comments, repo.json for the merge methods, issues.json for `gh issue list`, and view.fail,
// ready.fail, merge.fail, runs.fail or issues.fail to make those refuse. merged.json, when present, replaces pr.json on `gh pr merge`, as GitHub merging it does.
type prHarness struct {
	*buildersHarness
	state string
	work  string
	mgr   string
	// head is the pull request's branch: the single builder's.
	head string
}

func newPRHarness(t *testing.T) *prHarness {
	t.Helper()
	w := newBuildersHarness(t)
	h := &prHarness{buildersHarness: w, state: filepath.Join(w.home, "ghstate")}
	if err := os.MkdirAll(h.state, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$@\" >> '" + w.ghLog + "'\nS='" + h.state + "'\n" +
		"case \"$1 $2\" in\n" +
		"\"pr create\") echo https://github.com/o/r/pull/7;;\n" +
		"\"pr view\") if [ -f \"$S/view.fail\" ]; then cat \"$S/view.fail\" >&2; exit 1; fi; cat \"$S/pr.json\";;\n" +
		"\"pr ready\") if [ -f \"$S/ready.fail\" ]; then cat \"$S/ready.fail\" >&2; exit 1; fi;;\n" +
		"\"pr merge\") if [ -f \"$S/merged.json\" ]; then cp \"$S/merged.json\" \"$S/pr.json\"; fi; if [ -f \"$S/merge.fail\" ]; then cat \"$S/merge.fail\" >&2; exit 1; fi;;\n" +
		"\"repo view\") cat \"$S/repo.json\";;\n" +
		"\"issue list\") if [ -f \"$S/issues.fail\" ]; then cat \"$S/issues.fail\" >&2; exit 1; fi; cat \"$S/issues.json\";;\n" +
		"\"run list\") if [ -f \"$S/runs.fail\" ]; then cat \"$S/runs.fail\" >&2; exit 1; fi; if [ -f \"$S/runs.json\" ]; then cat \"$S/runs.json\"; else echo '[]'; fi;;\n" +
		"api*) cat \"$S/inline.json\";;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(w.home, "bin", "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	h.write("inline.json", "[]")
	h.write("repo.json", `{"squashMergeAllowed":true,"mergeCommitAllowed":true,"rebaseMergeAllowed":true}`)
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "aaa111", CI: "pending"})
	id, mgr := w.handOff(1)
	row := w.waitWorker(id)
	w.mustTool(row.ID, "report_done", map[string]any{"summary": "Done."}, "")
	w.mustTool(mgr, "complete_work", map[string]any{"type": "feature", "report": "Everything holds."}, "")
	w.pump("the draft pull request is open", func() bool { d := w.detail(id); return d.Work.Phase == "pr_open" && len(d.Deliverables) == 1 })
	h.work, h.mgr, h.head = id, mgr, row.Branch
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "aaa111", CI: "pending"})
	return h
}

func (h *prHarness) write(name, body string) {
	h.t.Helper()
	if err := os.WriteFile(filepath.Join(h.state, name), []byte(body), 0o644); err != nil {
		h.t.Fatal(err)
	}
}

func (h *prHarness) remove(name string) {
	h.t.Helper()
	if err := os.Remove(filepath.Join(h.state, name)); err != nil {
		h.t.Fatal(err)
	}
}

// fakePR is what `gh pr view` answers.
type fakePR struct {
	State string
	Draft bool
	SHA   string
	// CI is passing, failing, pending or none (no checks).
	CI         string
	MergeState string
	Body       string
	Labels     []string
	Comments   []map[string]any
	Reviews    []map[string]any
	// Additions and Deletions are the pull request's size.
	Additions int
	Deletions int
}

func (h *prHarness) setPR(p fakePR) {
	h.t.Helper()
	h.write("pr.json", h.prJSON(p))
}

// prJSON is what `gh pr view` answers for p.
func (h *prHarness) prJSON(p fakePR) string {
	h.t.Helper()
	checks := []map[string]any{}
	switch p.CI {
	case "passing":
		checks = append(checks, map[string]any{"__typename": "CheckRun", "name": "test", "status": "COMPLETED", "conclusion": "SUCCESS", "detailsUrl": "https://ci/1"})
	case "failing":
		checks = append(checks, map[string]any{"__typename": "CheckRun", "name": "test", "status": "COMPLETED", "conclusion": "FAILURE", "detailsUrl": "https://ci/1"})
	case "pending":
		checks = append(checks, map[string]any{"__typename": "CheckRun", "name": "test", "status": "IN_PROGRESS"})
	}
	labels := []map[string]any{}
	for _, l := range p.Labels {
		labels = append(labels, map[string]any{"name": l})
	}
	head := h.head
	if head == "" {
		head = "agent/x"
	}
	raw, err := json.Marshal(map[string]any{
		"number": 7, "url": "https://github.com/o/r/pull/7", "state": p.State, "title": "Speed up search", "baseRefName": "main", "headRefName": head,
		"isDraft": p.Draft, "headRefOid": p.SHA, "mergeStateStatus": p.MergeState, "body": p.Body, "reviewDecision": "",
		"statusCheckRollup": checks, "labels": labels, "comments": orEmpty(p.Comments), "reviews": orEmpty(p.Reviews),
		"additions": p.Additions, "deletions": p.Deletions,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return string(raw)
}

func orEmpty(v []map[string]any) []map[string]any {
	if v == nil {
		return []map[string]any{}
	}
	return v
}

// poll runs the watcher once with every pull request due.
func (h *prHarness) poll() {
	h.srv.pollDuePRs(time.Now().Add(time.Hour))
}

func (h *prHarness) phase() string { return h.detail(h.work).Work.Phase }

func (h *prHarness) pr() WorkPRReply {
	h.t.Helper()
	var r WorkPRReply
	h.want(200, "GET", "/v1/work/"+h.work+"/pr", nil, &r)
	return r
}

func (h *prHarness) ghCalls(prefix string) int {
	n := 0
	for _, l := range h.logLines("gh.log") {
		if strings.HasPrefix(l, prefix) {
			n++
		}
	}
	return n
}

// launched counts text in the agents' launch arguments, where a quick session's prompt is.
func (h *prHarness) launched(text string) int {
	raw, _ := os.ReadFile(filepath.Join(h.home, "argv.log"))
	return strings.Count(string(raw), text)
}

// openQuestion is the open owner question of the given kind.
func (h *prHarness) openQuestion(kind string) (store.WorkEntry, bool) {
	for _, e := range h.entriesOf(h.work) {
		if e.Kind == work.KindOwnerQuestion && e.Data["kind"] == kind && e.ResolvedAt == nil {
			return e, true
		}
	}
	return store.WorkEntry{}, false
}

// toInReview takes the pull request out of draft.
func (h *prHarness) toInReview(mergeState string) {
	h.t.Helper()
	h.setPR(fakePR{State: "OPEN", SHA: "aaa111", CI: "passing", MergeState: mergeState})
	h.poll()
	if p := h.phase(); p != work.PhaseInReview {
		h.t.Fatalf("phase %s, want in_review", p)
	}
}

func (h *prHarness) mendRuns() []work.MendRun { return h.srv.workSvc().MendRuns(h.work) }

// mendSessions are the commission's Mend sessions: quick sessions with its work id.
func (h *prHarness) mendSessions() []sessions.Row {
	var out []sessions.Row
	for _, r := range h.detail(h.work).Sessions {
		if r.Role == sessions.RoleQuick {
			out = append(out, r)
		}
	}
	return out
}

func TestTheWatcherDrivesAPullRequestFromDraftToMerged(t *testing.T) {
	h := newPRHarness(t)
	h.poll()
	if p := h.phase(); p != work.PhasePROpen {
		t.Fatalf("pending CI keeps pr_open, got %s", p)
	}
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "aaa111", CI: "passing"})
	h.poll()
	if p := h.phase(); p != work.PhaseDraftReady {
		t.Fatalf("green CI on a draft is draft_ready, got %s", p)
	}
	h.setPR(fakePR{State: "OPEN", SHA: "aaa111", CI: "passing"})
	h.poll()
	if p := h.phase(); p != work.PhaseInReview {
		t.Fatalf("out of draft is in_review, got %s", p)
	}
	h.setPR(fakePR{State: "MERGED", SHA: "aaa111", CI: "passing"})
	h.poll()
	d := h.detail(h.work)
	if d.Work.Phase != work.PhaseMerged || !d.Work.Closed {
		t.Fatalf("a merged pull request closes the commission: %+v", d.Work)
	}
	h.pump("the master closes with the commission", func() bool {
		for _, r := range h.detail(h.work).Sessions {
			if r.ID == h.mgr {
				return r.Closed
			}
		}
		return false
	})
	// A closed commission is no longer watched.
	before := h.ghCalls("pr view")
	h.poll()
	if after := h.ghCalls("pr view"); after != before {
		t.Fatalf("a closed commission's pull request was read again: %d to %d", before, after)
	}
	var rep analytics.BusinessReport
	h.want(200, "GET", "/v1/analytics/business", nil, &rep)
	merged := false
	for _, q := range rep.Requests {
		merged = merged || (q.PRNumber == 7 && q.PRMerged)
	}
	if !merged {
		t.Fatalf("the business report counts the pull request merged: %+v", rep.Requests)
	}
}

func TestAnUnfinishedActionsRunHoldsDraftReady(t *testing.T) {
	h := newPRHarness(t)
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "aaa111", CI: "passing"})
	h.write("runs.json", `[{"status":"completed"},{"status":"in_progress"}]`)
	h.poll()
	if p := h.phase(); p != work.PhasePROpen {
		t.Fatalf("a run still going keeps pr_open, got %s", p)
	}
	if ci := h.pr().CI; ci != "pending" {
		t.Fatalf("the pull request page agrees CI is pending, got %q", ci)
	}
	h.write("runs.json", `[{"status":"completed"},{"status":"completed"}]`)
	h.poll()
	if p := h.phase(); p != work.PhaseDraftReady {
		t.Fatalf("every run finished is draft_ready, got %s", p)
	}
}

func TestAFailingRunListFallsBackToTheRollup(t *testing.T) {
	h := newPRHarness(t)
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "aaa111", CI: "passing"})
	h.write("runs.fail", "actions are disabled")
	h.poll()
	if p := h.phase(); p != work.PhaseDraftReady {
		t.Fatalf("an unreadable run list must not block draft_ready, got %s", p)
	}
	if h.ghCalls("run list") == 0 {
		t.Fatal("run list was not tried")
	}
}

func TestFailingCIDoesNotListRuns(t *testing.T) {
	h := newPRHarness(t)
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "aaa111", CI: "failing"})
	h.poll()
	if n := h.ghCalls("run list"); n != 0 {
		t.Fatalf("failing CI listed runs %d times", n)
	}
}

func TestAClosedPullRequestClosesTheCommissionNotMerged(t *testing.T) {
	h := newPRHarness(t)
	h.setPR(fakePR{State: "CLOSED", Draft: true, SHA: "aaa111", CI: "passing"})
	h.poll()
	if d := h.detail(h.work); d.Work.Phase != work.PhaseNotMerged || !d.Work.Closed {
		t.Fatalf("%+v", d.Work)
	}
}

func TestGetPRReturnsEveryField(t *testing.T) {
	h := newPRHarness(t)
	at := "2026-12-01T10:00:00Z"
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "aaa111", CI: "failing", MergeState: "BLOCKED", Body: "## What\nFaster search.", Labels: []string{"minor"},
		Comments: []map[string]any{{"id": "c1", "author": map[string]any{"login": "ann"}, "body": "Looks good", "url": "https://github.com/o/r/pull/7#c1", "createdAt": at}},
		Reviews:  []map[string]any{{"id": "r1", "author": map[string]any{"login": "bob"}, "body": "Rename it", "state": "CHANGES_REQUESTED", "submittedAt": at}}})
	h.write("inline.json", `[{"id":5,"user":{"login":"cat"},"body":"typo","path":"a.go","html_url":"https://github.com/o/r/pull/7#r5","created_at":"`+at+`"}]`)
	var r WorkPRReply
	h.want(200, "GET", "/v1/work/"+h.work+"/pr?refresh=1", nil, &r)
	if r.Number != 7 || r.URL != "https://github.com/o/r/pull/7" || r.Title != "Speed up search" || r.Body != "## What\nFaster search." || !r.Draft || r.State != "OPEN" {
		t.Fatalf("identity: %+v", r)
	}
	if r.CI != "failing" || len(r.Checks) != 1 || r.Checks[0].Name != "test" || r.Checks[0].State != "failing" || r.Checks[0].URL != "https://ci/1" {
		t.Fatalf("CI: %s %+v", r.CI, r.Checks)
	}
	if len(r.Labels) != 1 || r.Labels[0] != "minor" {
		t.Fatalf("labels: %v", r.Labels)
	}
	kinds := map[string]string{}
	for _, c := range r.Comments {
		kinds[c.Kind] = c.Author
	}
	if len(r.Comments) != 3 || kinds["comment"] != "ann" || kinds["review"] != "bob" || kinds["inline"] != "cat" {
		t.Fatalf("comments, reviews and inline comments: %+v", r.Comments)
	}
	if r.Review != "" || r.MergeState != "BLOCKED" || r.HeadSHA != "aaa111" || r.Head != h.head || r.Base != "main" || r.Phase != work.PhasePROpen {
		t.Fatalf("state: %+v", r)
	}
	if r.Merge != nil || r.MendRuns == nil || r.PolledAt == nil || r.Error != "" {
		t.Fatalf("merge, Mend runs and poll time: %+v", r)
	}
	// Without refresh the reply is the last read: GitHub is not asked again.
	before := h.ghCalls("pr view")
	if again := h.pr(); again.Body != r.Body || h.ghCalls("pr view") != before {
		t.Fatalf("the cached read is served: %d calls before, %d after", before, h.ghCalls("pr view"))
	}
	// GitHub failing keeps the last read and says why.
	h.write("pr.json", "not json")
	h.want(200, "GET", "/v1/work/"+h.work+"/pr?refresh=1", nil, &r)
	if r.Error == "" || r.Body != "## What\nFaster search." || r.Number != 7 {
		t.Fatalf("a failed read keeps the last one: %+v", r)
	}
}

func TestGetPRIs404BeforeThePullRequestExists(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork()
	w.want(404, "GET", "/v1/work/"+d.Work.ID+"/pr", nil, nil)
	w.want(404, "GET", "/v1/work/nope/pr", nil, nil)
}

func TestReadyMarksTheDraftReadyOnlyFromADraftPhase(t *testing.T) {
	h := newPRHarness(t)
	h.write("ready.fail", "GraphQL: not allowed")
	h.want(502, "POST", "/v1/work/"+h.work+"/pr/ready", nil, nil)
	for _, e := range h.entriesOf(h.work) {
		if e.Kind == work.KindPRReady {
			t.Fatal("a refused ready is not recorded")
		}
	}
	h.remove("ready.fail")
	// GitHub now reports it out of draft, as after gh pr ready.
	h.setPR(fakePR{State: "OPEN", SHA: "aaa111", CI: "pending"})
	var r WorkPRReply
	h.want(200, "POST", "/v1/work/"+h.work+"/pr/ready", nil, &r)
	if h.ghCalls("pr ready 7") != 2 || r.Phase != work.PhaseInReview || r.Draft {
		t.Fatalf("gh pr ready ran and the phase followed: calls %d, %+v", h.ghCalls("pr ready 7"), r)
	}
	ready := 0
	for _, e := range h.entriesOf(h.work) {
		if e.Kind == work.KindPRReady {
			ready++
		}
	}
	if ready != 1 {
		t.Fatalf("one pr_ready entry, got %d", ready)
	}
	h.want(409, "POST", "/v1/work/"+h.work+"/pr/ready", nil, nil)
	if h.ghCalls("pr ready 7") != 2 {
		t.Fatal("a refused phase never reaches GitHub")
	}
}

func TestMergeWaitsWhileBlockedThenSquashesWhenClean(t *testing.T) {
	h := newPRHarness(t)
	h.want(409, "POST", "/v1/work/"+h.work+"/pr/merge", nil, nil) // a draft is not merged
	h.toInReview("BLOCKED")
	var r WorkPRReply
	h.want(200, "POST", "/v1/work/"+h.work+"/pr/merge", nil, &r)
	if r.Merge == nil || r.Merge.State != "BLOCKED" || r.Merge.Reason != "required reviews or checks are missing" || r.Merge.EntryID == 0 {
		t.Fatalf("the merge waits with its reason: %+v", r.Merge)
	}
	if h.ghCalls("pr merge") != 0 {
		t.Fatal("a blocked pull request is not merged")
	}
	if p := h.pr(); p.Merge == nil || p.Merge.Reason == "" {
		t.Fatalf("GET pr shows the waiting merge: %+v", p.Merge)
	}
	h.write("repo.json", `{"squashMergeAllowed":true,"mergeCommitAllowed":true,"rebaseMergeAllowed":false}`)
	h.setPR(fakePR{State: "OPEN", SHA: "aaa111", CI: "passing", MergeState: "CLEAN"})
	h.poll()
	if h.ghCalls("pr merge 7 --squash") != 1 {
		t.Fatalf("merged once with squash: %v", h.logLines("gh.log"))
	}
	// GitHub still shows it open (lag): it is not merged a second time.
	h.poll()
	if h.ghCalls("pr merge") != 1 {
		t.Fatalf("merged again: %v", h.logLines("gh.log"))
	}
	h.setPR(fakePR{State: "MERGED", SHA: "aaa111", CI: "passing", MergeState: "CLEAN"})
	h.poll()
	if d := h.detail(h.work); d.Work.Phase != work.PhaseMerged || !d.Work.Closed {
		t.Fatalf("%+v", d.Work)
	}
	if n := h.mergesRemembered(); n != 1 {
		t.Fatalf("the merge is remembered until a read settles it: %d", n)
	}
	h.poll()
	if n := h.mergesRemembered(); n != 0 {
		t.Fatalf("a settled merge is forgotten: %d remembered", n)
	}
}

func (h *prHarness) mergesRemembered() int {
	h.srv.prWatch.mu.Lock()
	defer h.srv.prWatch.mu.Unlock()
	return len(h.srv.prWatch.merged)
}

// After a restart the watcher has forgotten the merges it sent. When GitHub refuses a merge because the
// pull request is merged already, a fresh read says so and the commission ends merged, with nothing
// asked of the owner.
func TestARefusedMergeOfAPullRequestMergedAlreadyEndsMerged(t *testing.T) {
	h := newPRHarness(t)
	h.toInReview("CLEAN")
	h.write("merge.fail", "Pull request is already merged")
	h.write("merged.json", h.prJSON(fakePR{State: "MERGED", SHA: "aaa111", CI: "passing", MergeState: "CLEAN"}))
	h.srv.prWatch.mu.Lock()
	h.srv.prWatch.merged = nil // a fresh watcher, as after a restart
	h.srv.prWatch.mu.Unlock()
	var r WorkPRReply
	h.want(200, "POST", "/v1/work/"+h.work+"/pr/merge", nil, &r)
	if h.ghCalls("pr merge 7 --squash") != 1 {
		t.Fatalf("the merge was sent: %v", h.logLines("gh.log"))
	}
	if _, asked := h.openQuestion("merge_failed"); asked {
		t.Fatal("a pull request merged already is not a failed merge")
	}
	for _, e := range h.entriesOf(h.work) {
		if e.Kind == work.KindMergeFailed {
			t.Fatalf("no merge_failed entry: %+v", e)
		}
	}
	if d := h.detail(h.work); d.Work.Phase != work.PhaseMerged || !d.Work.Closed || r.State != "MERGED" {
		t.Fatalf("the commission ends merged: %+v, reply state %s", d.Work, r.State)
	}
}

func TestMergeUsesTheMethodTheRepositoryAllows(t *testing.T) {
	h := newPRHarness(t)
	h.write("repo.json", `{"squashMergeAllowed":false,"mergeCommitAllowed":false,"rebaseMergeAllowed":true}`)
	h.toInReview("CLEAN")
	h.want(200, "POST", "/v1/work/"+h.work+"/pr/merge", nil, nil)
	if h.ghCalls("pr merge 7 --rebase") != 1 {
		t.Fatalf("%v", h.logLines("gh.log"))
	}
}

func TestADirtyMergeStopsAndAsksTheOwner(t *testing.T) {
	h := newPRHarness(t)
	h.toInReview("BLOCKED")
	h.want(200, "POST", "/v1/work/"+h.work+"/pr/merge", nil, nil)
	h.setPR(fakePR{State: "OPEN", SHA: "aaa111", CI: "passing", MergeState: "DIRTY"})
	h.poll()
	if r := h.pr(); r.Merge != nil {
		t.Fatalf("the merge stopped waiting: %+v", r.Merge)
	}
	if _, ok := h.openQuestion(work.KindMergeConflict); !ok {
		t.Fatal("the owner is asked about the conflict")
	}
	told := false
	for _, e := range h.entriesOf(h.work) {
		told = told || (e.Kind == work.KindMergeBlocked && e.ToRole == work.RoleManager)
	}
	if !told || h.ghCalls("pr merge") != 0 {
		t.Fatalf("the master is told and nothing is merged: told %v, merges %d", told, h.ghCalls("pr merge"))
	}
	q, _ := h.openQuestion(work.KindMergeConflict)
	h.want(200, "POST", "/v1/work/"+h.work+"/answer", WorkAnswerRequest{Entry: q.ID, Text: "Start Mend"}, nil)
	runs := h.mendRuns()
	if len(runs) != 1 || runs[0].Auto || runs[0].Fix != work.MendFixBoth || !strings.Contains(runs[0].Note, "conflicts with its base branch") || runs[0].HeadSHA != "aaa111" {
		t.Fatalf("Start Mend starts a run that resolves the conflicts: %+v", runs)
	}
	waitFor(t, "the Mend session is launched", func() bool {
		return h.launched("Resolve the conflicts") >= 0 && h.launched("Merge the base branch into it") == 1
	})
	h.want(409, "POST", "/v1/work/"+h.work+"/answer", WorkAnswerRequest{Entry: q.ID, Text: "Start Mend"}, nil)
	if len(h.mendRuns()) != 1 {
		t.Fatal("an answered question starts nothing more")
	}
}

func TestAnAnswerThatAsksForNothingIsOnlyRecorded(t *testing.T) {
	h := newPRHarness(t)
	h.toInReview("CLEAN")
	h.write("merge.fail", "nope")
	h.want(200, "POST", "/v1/work/"+h.work+"/pr/merge", nil, nil)
	q, _ := h.openQuestion("merge_failed")
	h.want(200, "POST", "/v1/work/"+h.work+"/answer", WorkAnswerRequest{Entry: q.ID, Text: "Leave it, I will look on GitHub."}, nil)
	if _, waiting := h.srv.workSvc().PendingMerge(h.work); waiting {
		t.Fatal("no merge is asked for")
	}
	if _, open := h.openQuestion("merge_failed"); open {
		t.Fatal("the answer is recorded")
	}
}

func TestARepositoryThatAllowsNoMergeMethodFailsTheMerge(t *testing.T) {
	h := newPRHarness(t)
	h.write("repo.json", `{"squashMergeAllowed":false,"mergeCommitAllowed":false,"rebaseMergeAllowed":false}`)
	h.toInReview("CLEAN")
	h.want(200, "POST", "/v1/work/"+h.work+"/pr/merge", nil, nil)
	if _, ok := h.openQuestion("merge_failed"); !ok || h.ghCalls("pr merge") != 0 {
		t.Fatalf("the owner is asked and nothing is merged: %v", h.logLines("gh.log"))
	}
}

func TestOnlyThePullRequestsOwnQuestionsAreAnsweredByAction(t *testing.T) {
	for _, c := range []struct {
		data map[string]any
		want bool
	}{
		{map[string]any{"kind": "mend_offer", "piece": ""}, true},
		{map[string]any{"kind": "merge_failed", "piece": ""}, true},
		{map[string]any{"kind": "merge_conflict", "piece": ""}, true},
		{map[string]any{"kind": "merge_conflict", "piece": "p1"}, false}, // a piece's conflict is the orchestrator's
		{map[string]any{"kind": "pr_failed", "piece": ""}, false},
		{map[string]any{}, false},
	} {
		if got := prQuestion(store.WorkEntry{Data: c.data}); got != c.want {
			t.Errorf("prQuestion(%v) = %v", c.data, got)
		}
	}
}

func TestCancelWithdrawsAWaitingMerge(t *testing.T) {
	h := newPRHarness(t)
	h.want(409, "POST", "/v1/work/"+h.work+"/pr/merge/cancel", nil, nil)
	h.toInReview("BEHIND")
	h.want(200, "POST", "/v1/work/"+h.work+"/pr/merge", nil, nil)
	var r WorkPRReply
	h.want(200, "POST", "/v1/work/"+h.work+"/pr/merge/cancel", nil, &r)
	if r.Merge != nil {
		t.Fatalf("%+v", r.Merge)
	}
	h.setPR(fakePR{State: "OPEN", SHA: "aaa111", CI: "passing", MergeState: "CLEAN"})
	h.poll()
	if h.ghCalls("pr merge") != 0 {
		t.Fatal("a cancelled merge does not happen")
	}
	h.want(409, "POST", "/v1/work/"+h.work+"/pr/merge/cancel", nil, nil)
}

func TestARefusedMergeAsksTheOwnerAndRetryMergesAgain(t *testing.T) {
	h := newPRHarness(t)
	h.toInReview("CLEAN")
	h.write("merge.fail", "Pull request is not mergeable: required status check")
	var r WorkPRReply
	h.want(200, "POST", "/v1/work/"+h.work+"/pr/merge", nil, &r)
	q, ok := h.openQuestion("merge_failed")
	if !ok || r.Merge != nil {
		t.Fatalf("a refused merge is withdrawn and the owner asked: %v %+v", ok, r.Merge)
	}
	h.remove("merge.fail")
	h.want(200, "POST", "/v1/work/"+h.work+"/answer", WorkAnswerRequest{Entry: q.ID, Text: "Retry"}, nil)
	if _, open := h.openQuestion("merge_failed"); open {
		t.Fatal("the answer closes the question")
	}
	if _, waiting := h.srv.workSvc().PendingMerge(h.work); !waiting {
		t.Fatal("retry asks for the merge again")
	}
	h.poll()
	if h.ghCalls("pr merge 7 --squash") != 2 {
		t.Fatalf("the retry merged: %v", h.logLines("gh.log"))
	}
}

func TestRedCIStartsOneAutomaticMendRunUpToTheCapThenOffersOne(t *testing.T) {
	h := newPRHarness(t)
	h.setWorkerModel("sonnet")
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "aaa111", CI: "failing"})
	h.poll()
	runs := h.mendRuns()
	if len(runs) != 1 || !runs[0].Auto || runs[0].HeadSHA != "aaa111" || runs[0].Fix != work.MendFixCI || runs[0].Model != "sonnet" {
		t.Fatalf("one automatic run on the failing commit with the worker model: %+v", runs)
	}
	ms := h.mendSessions()
	if len(ms) != 1 || ms[0].ID != runs[0].Session || ms[0].WorkID != h.work || ms[0].Branch != h.head {
		t.Fatalf("a quick session with the work id on the head branch: %+v", ms)
	}
	waitFor(t, "the Mend session is launched", func() bool { return h.launched("Mend pull request #7") >= 1 })
	if h.launched("make its failing CI checks pass.") != 1 || h.launched("gh pr view 7 --comments") != 0 {
		t.Fatal("the automatic run fixes the failing checks only")
	}
	// While it is open, nothing more starts.
	h.poll()
	if n := len(h.mendRuns()); n != 1 {
		t.Fatalf("%d runs while one is open", n)
	}
	// Its session closes; a new commit fails: the second run.
	h.want(200, "POST", "/v1/sessions/"+runs[0].Session+"/close", nil, nil)
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "bbb222", CI: "failing"})
	h.poll()
	runs = h.mendRuns()
	if len(runs) != 2 || runs[1].HeadSHA != "bbb222" || !runs[1].Auto {
		t.Fatalf("%+v", runs)
	}
	h.want(200, "POST", "/v1/sessions/"+runs[1].Session+"/close", nil, nil)
	// The cap: a third failure offers a run to the owner instead.
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "ccc333", CI: "failing"})
	h.poll()
	if n := len(h.mendRuns()); n != 2 {
		t.Fatalf("the cap holds: %d runs", n)
	}
	q, ok := h.openQuestion("mend_offer")
	if !ok {
		t.Fatal("the owner is offered a Mend run")
	}
	h.want(200, "POST", "/v1/work/"+h.work+"/answer", WorkAnswerRequest{Entry: q.ID, Answers: map[string]string{"CI failed on the pull request. Start a Mend run?": "Start Mend"}}, nil)
	runs = h.mendRuns()
	if len(runs) != 3 || runs[2].Auto || runs[2].HeadSHA != "ccc333" || runs[2].Fix != work.MendFixCI {
		t.Fatalf("the owner's answer starts a run on the commit: %+v", runs)
	}
	if _, open := h.openQuestion("mend_offer"); open {
		t.Fatal("the offer is answered")
	}
}

func (h *prHarness) setWorkerModel(model string) {
	h.t.Helper()
	cfg, err := h.srv.store.LoadConfig()
	if err != nil {
		h.t.Fatal(err)
	}
	cfg.WorkWorkerModel = model
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		h.t.Fatal(err)
	}
}

func TestTheOwnersMendRunStartsOnTheHeadWithTheGoPrompt(t *testing.T) {
	h := newPRHarness(t)
	h.want(400, "POST", "/v1/work/"+h.work+"/mend", WorkMendRequest{Fix: "everything"}, nil)
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "ddd444", CI: "passing"})
	var row sessions.Row
	h.want(200, "POST", "/v1/work/"+h.work+"/mend", WorkMendRequest{Fix: "comments", Note: "Keep the API as it is.", Model: "haiku"}, &row)
	if row.WorkID != h.work || row.Role != sessions.RoleQuick || row.Branch != h.head || row.Model != "haiku" {
		t.Fatalf("a quick session of the commission on the head branch: %+v", row.Session)
	}
	runs := h.mendRuns()
	if len(runs) != 1 || runs[0].Session != row.ID || runs[0].Auto || runs[0].HeadSHA != "ddd444" || runs[0].Fix != work.MendFixComments || runs[0].Note != "Keep the API as it is." {
		t.Fatalf("the run is recorded with the head commit GitHub reported: %+v", runs)
	}
	waitFor(t, "the Mend session is launched", func() bool { return h.launched("Mend pull request #7") >= 1 })
	if h.launched("address its open review comments.") != 1 || h.launched("Keep the API as it is.") != 1 || h.launched("gh pr checks") != 0 {
		t.Fatal("the prompt covers the comments and carries the note")
	}
	h.want(409, "POST", "/v1/work/"+h.work+"/mend", WorkMendRequest{}, nil) // one run at a time
	if len(h.mendRuns()) != 1 {
		t.Fatal("a refused run is not recorded")
	}
}

func TestTheOwnersMendRunIs502WhenGitHubCannotBeRead(t *testing.T) {
	h := newPRHarness(t)
	h.write("view.fail", "HTTP 502: Bad Gateway")
	h.want(502, "POST", "/v1/work/"+h.work+"/mend", WorkMendRequest{}, nil)
	if !strings.Contains(h.lastBody, "reading the pull request on GitHub") {
		t.Fatalf("the error says what failed: %s", h.lastBody)
	}
	if len(h.mendRuns()) != 0 || len(h.mendSessions()) != 0 || h.launched("Mend pull request") != 0 {
		t.Fatal("no session starts and no run is recorded")
	}
}

func TestTheOwnersMendRunNeedsAnOpenPullRequest(t *testing.T) {
	h := newPRHarness(t)
	h.setPR(fakePR{State: "MERGED", SHA: "aaa111", CI: "passing"})
	h.poll()
	h.want(409, "POST", "/v1/work/"+h.work+"/mend", WorkMendRequest{}, nil)
	if len(h.mendRuns()) != 0 || len(h.mendSessions()) != 0 {
		t.Fatal("nothing starts on a merged pull request")
	}
}

func TestTheMendPanelStartsARunOnAnyOpenPullRequest(t *testing.T) {
	h := newPRHarness(t)
	h.setPR(fakePR{State: "OPEN", SHA: "eee555", CI: "failing"})
	var row sessions.Row
	h.want(200, "POST", "/v1/mend", MendRequest{Repo: h.repo, PR: 7, WorkMendRequest: WorkMendRequest{Fix: "ci"}}, &row)
	if row.WorkID != "" || row.Role != sessions.RoleQuick || row.Branch != h.head || row.Name != "Mend PR #7: Speed up search" {
		t.Fatalf("a standalone quick session on the head branch: %+v", row.Session)
	}
	waitFor(t, "the Mend session is launched", func() bool { return h.launched("Mend pull request #7") >= 1 })
	if h.launched("make its failing CI checks pass.") != 1 || h.launched("gh pr view 7 --comments") != 0 {
		t.Fatal("the prompt covers the failing checks only")
	}
	if len(h.mendRuns()) != 0 {
		t.Fatal("a panel run is not a run of the commission")
	}
	h.want(400, "POST", "/v1/mend", MendRequest{Repo: "nowhere", PR: 7}, nil)
	h.want(400, "POST", "/v1/mend", MendRequest{Repo: h.repo}, nil)
	h.want(400, "POST", "/v1/mend", MendRequest{Repo: h.repo, PR: 7, WorkMendRequest: WorkMendRequest{Fix: "x"}}, nil)
	h.setPR(fakePR{State: "CLOSED", SHA: "eee555", CI: "failing"})
	h.want(409, "POST", "/v1/mend", MendRequest{Repo: h.repo, PR: 7}, nil)
}

// startOwnersMend starts a Mend run of the commission and returns its session.
func (h *prHarness) startOwnersMend() string {
	h.t.Helper()
	var row sessions.Row
	h.want(200, "POST", "/v1/work/"+h.work+"/mend", WorkMendRequest{}, &row)
	return row.ID
}

func (h *prHarness) finished(session string) bool {
	for _, r := range h.mendRuns() {
		if r.Session == session {
			return r.FinishedAt != nil
		}
	}
	h.t.Fatalf("no Mend run %s", session)
	return false
}

func TestAMendRunFinishesWhenItsSessionIsClosed(t *testing.T) {
	h := newPRHarness(t)
	id := h.startOwnersMend()
	if h.finished(id) {
		t.Fatal("a new run is open")
	}
	h.want(200, "POST", "/v1/sessions/"+id+"/close", nil, nil)
	if !h.finished(id) {
		t.Fatal("closing the session finishes the run at once")
	}
}

func TestAMendRunFinishesWhenItsSessionExits(t *testing.T) {
	h := newPRHarness(t)
	id := h.startOwnersMend()
	h.want(200, "POST", "/v1/sessions/"+id+"/kill", nil, nil)
	waitFor(t, "the watcher sees the session ended", func() bool { h.poll(); return h.finished(id) })
}

func TestAMendRunFinishesWhenItsPullRequestEnds(t *testing.T) {
	h := newPRHarness(t)
	id := h.startOwnersMend()
	rec, err := h.srv.store.GetSession(id)
	if err != nil {
		t.Fatal(err)
	}
	pr := github.PR{Number: 7, URL: "https://github.com/o/r/pull/7", State: "MERGED", Head: h.head, Base: "main"}
	if err := recap.RecordPR(h.srv.store, id, pr); err != nil {
		t.Fatal(err)
	}
	a, err := recap.Load(h.srv.store, id)
	if err != nil {
		t.Fatal(err)
	}
	a.NewlyClosed = []int{7}
	h.srv.closeIfDone(rec, a)
	if !h.finished(id) {
		t.Fatal("the session closed with its pull request finishes the run")
	}
}

func TestAMendRunWhoseSessionEndedWhileTheDaemonWasDownFinishesAtStart(t *testing.T) {
	h := newPRHarness(t)
	id := h.startOwnersMend()
	// Closed without the daemon's close path, as when the daemon was not running to see it.
	if err := h.srv.sess.Close(id); err != nil {
		t.Fatal(err)
	}
	if h.finished(id) {
		t.Fatal("nothing has seen the close yet")
	}
	h.srv.settleAllMendRuns() // startWork runs it when the daemon starts
	if !h.finished(id) {
		t.Fatal("the start-up sweep finishes the run")
	}
}

func TestDeliverablesListTheCommissionsPullRequestOnce(t *testing.T) {
	h := newPRHarness(t)
	id := h.startOwnersMend()
	// The Mend session records the same pull request, by a link of another form.
	if err := recap.RecordPR(h.srv.store, id, github.PR{Number: 7, URL: "https://github.com/o/r/pull/7/", State: "OPEN", Head: h.head}); err != nil {
		t.Fatal(err)
	}
	if d := h.detail(h.work).Deliverables; len(d) != 1 || d[0].Number != 7 {
		t.Fatalf("one deliverable: %+v", d)
	}
}

func TestThePullRequestIsPolledFastWhileItNeedsWatching(t *testing.T) {
	h := newPRHarness(t)
	srv := h.srv
	wk := func() store.Work {
		w, err := srv.store.GetWork(h.work)
		if err != nil {
			t.Fatal(err)
		}
		return w
	}
	now := time.Now()
	if !srv.prDue(wk(), now) {
		t.Fatal("never read: due")
	}
	h.poll()
	polled, _ := srv.prWatch.poll(h.work)
	at := polled.at
	if srv.prDue(wk(), at.Add(prWatchFast-time.Second)) || !srv.prDue(wk(), at.Add(prWatchFast)) {
		t.Fatal("pr_open is read every 30 seconds")
	}
	h.setPR(fakePR{State: "OPEN", Draft: true, SHA: "aaa111", CI: "passing"})
	h.poll()
	if p := h.phase(); p != work.PhaseDraftReady {
		t.Fatal(p)
	}
	polled, _ = srv.prWatch.poll(h.work)
	at = polled.at
	if srv.prDue(wk(), at.Add(prWatchFast)) || !srv.prDue(wk(), at.Add(prWatchSlow)) {
		t.Fatal("draft_ready off screen is read every 2 minutes")
	}
	srv.prWatch.setViewed([]string{h.work}, at.Add(prWatchFast))
	if !srv.prDue(wk(), at.Add(prWatchFast)) {
		t.Fatal("on screen it is read every 30 seconds")
	}
	if srv.prDue(wk(), at.Add(prWatchFast+prViewedFor+time.Second)) {
		t.Fatal("once off screen again, the slow interval is back")
	}
	h.toInReview("BLOCKED")
	h.want(200, "POST", "/v1/work/"+h.work+"/pr/merge", nil, nil)
	polled, _ = srv.prWatch.poll(h.work)
	if !srv.prDue(wk(), polled.at.Add(prWatchFast)) {
		t.Fatal("a waiting merge is read every 30 seconds")
	}
}
