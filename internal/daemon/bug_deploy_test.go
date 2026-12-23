//go:build integration

package daemon

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

const deploymentTriage = `{"kind": "errand", "severity": "high", "category": "deployment", "impact": "everyone", "area": "Release workflow", "title": "The deploy drops the env file", "reason": "One step misses a flag."}`

// mergeSHA is the merge commit of the fix pull requests in these tests.
const mergeSHA = "m3rg3"

// deployHarness is the bug harness whose triage makes every bug a deployment bug, with a gh that also
// answers the deploy questions from its state folder: deploy-runs.json for `gh run list --workflow`
// (deploy-runs.fail makes it fail), and compare.HEAD for comparing the fix with commit HEAD (identical,
// ahead, behind or diverged; a missing file fails). Every other call goes to the pull request gh.
type deployHarness struct {
	*bugHarness
}

func newDeployHarness(t *testing.T) *deployHarness {
	t.Helper()
	h := &deployHarness{newBugHarness(t)}
	bin := filepath.Join(h.home, "bin")
	if err := os.Rename(filepath.Join(bin, "gh"), filepath.Join(bin, "gh-pr")); err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/sh\nS='" + h.state + "'\n" +
		"case \"$*\" in\n" +
		"\"run list --workflow\"*) echo \"$@\" >> '" + h.ghLog + "'\n" +
		"  if [ -f \"$S/deploy-runs.fail\" ]; then cat \"$S/deploy-runs.fail\" >&2; exit 1; fi; cat \"$S/deploy-runs.json\";;\n" +
		"\"api repos/{owner}/{repo}/compare/\"*) echo \"$@\" >> '" + h.ghLog + "'\n" +
		"  head=${2##*...}; if [ -f \"$S/compare.$head\" ]; then cat \"$S/compare.$head\"; else echo 'Not Found' >&2; exit 1; fi;;\n" +
		"*) exec \"$(dirname \"$0\")/gh-pr\" \"$@\";;\n" +
		"esac\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	h.write("deploy-runs.json", "[]")
	h.triageReplies(deploymentTriage)
	return h
}

// setWorkflow names the project's deploy workflow.
func (h *deployHarness) setWorkflow(workflow string) {
	h.t.Helper()
	h.want(200, "PATCH", "/v1/repos/"+filepath.Base(h.repo)+"/deploy", RepoDeployRequest{Workflow: workflow}, nil)
}

// mergedPR makes `gh pr view` answer a merged pull request whose merge commit is sha ("" for none).
func (h *deployHarness) mergedPR(sha string) {
	h.t.Helper()
	var pr map[string]any
	if err := json.Unmarshal([]byte(h.prJSON(fakePR{State: "MERGED", SHA: "aaa111", CI: "passing"})), &pr); err != nil {
		h.t.Fatal(err)
	}
	if sha != "" {
		pr["mergeCommit"] = map[string]any{"oid": sha}
	}
	raw, _ := json.Marshal(pr)
	h.write("pr.json", string(raw))
}

// awaiting files a deployment bug and merges its errand's fix, pull request #9 with merge commit sha.
func (h *deployHarness) awaiting(sha string) BugView {
	h.t.Helper()
	b, row := h.startErrand(h.file(h.feature, BugFileRequest{Description: "The deploy drops the env file"}).ID)
	h.mergedPR(sha)
	h.endErrandPR(row, "MERGED")
	got := h.bug(b.ID)
	if got.Status != store.BugAwaitingDeploy {
		h.t.Fatalf("the merged deployment bug is %s: %+v", got.Status, got.Bug)
	}
	return got
}

// deployRun is a completed run of the deploy workflow, as `gh run list` answers it; Attempt 0 is its
// first.
type deployRun struct {
	ID         int
	Attempt    int
	Head       string
	Conclusion string
	Created    time.Time
	Updated    time.Time
}

func (r deployRun) url() string { return fmt.Sprintf("https://github.com/o/r/actions/runs/%d", r.ID) }

// attemptURL is the page of the run's attempt.
func (r deployRun) attemptURL() string {
	if r.Attempt <= 1 {
		return r.url()
	}
	return fmt.Sprintf("%s/attempts/%d", r.url(), r.Attempt)
}

// setRuns makes the deploy workflow's runs, newest first.
func (h *deployHarness) setRuns(runs ...deployRun) {
	h.t.Helper()
	out := []map[string]any{}
	for _, r := range runs {
		out = append(out, map[string]any{"databaseId": r.ID, "attempt": max(r.Attempt, 1), "headSha": r.Head, "conclusion": r.Conclusion, "url": r.url(),
			"createdAt": r.Created.UTC().Format(time.RFC3339Nano), "updatedAt": r.Updated.UTC().Format(time.RFC3339Nano)})
	}
	raw, _ := json.Marshal(out)
	h.write("deploy-runs.json", string(raw))
}

// watch runs one pass of the deploy watcher.
func (h *deployHarness) watch() { h.srv.watchDeploys(context.Background()) }

func lastEvent(b BugView) store.BugEvent { return b.Events[len(b.Events)-1] }

func TestAMergedFixWaitsForADeployOnlyForADeploymentBug(t *testing.T) {
	for _, tc := range []struct {
		name, triage, want string
	}{
		{"deployment", deploymentTriage, store.BugAwaitingDeploy},
		{"user facing", goodTriage, store.BugFixed},
		{"not set", `{"kind": "errand"}`, store.BugFixed}, // triage fails: no category
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newDeployHarness(t)
			h.triageReplies(tc.triage)
			b, row := h.startErrand(h.file(h.feature, BugFileRequest{Description: "The deploy drops the env file"}).ID)
			h.mergedPR(mergeSHA)
			h.endErrandPR(row, "MERGED")
			got := h.bug(b.ID)
			if got.Status != tc.want || got.FixPRNumber != 9 || got.FixPRURL != "https://github.com/o/r/pull/9" {
				t.Fatalf("bug = %+v", got.Bug)
			}
			if tc.want == store.BugFixed {
				if got.FixedAt == nil || got.ClosedAt == nil || got.DeploySHA != "" || got.DeployWaitingAt != nil || lastEvent(got).Kind != store.BugEventFixed {
					t.Fatalf("a bug that needs no deploy: %+v", got)
				}
				if n := h.ghCalls("pr view https://github.com/o/r/pull/9"); n != 0 {
					t.Fatalf("GitHub was asked for the merge commit of a bug that needs no deploy (%d times)", n)
				}
				return
			}
			ev := lastEvent(got)
			switch {
			case got.FixedAt != nil || got.ClosedAt != nil || got.DeployedAt != nil:
				t.Fatalf("a bug waiting for a deploy has fix times: %+v", got.Bug)
			case got.DeploySHA != mergeSHA || got.DeployWaitingAt == nil || got.FixSessionID != row.ID:
				t.Fatalf("the deploy wait: %+v", got.Bug)
			case ev.Kind != store.BugEventMergedAwaitingDeploy || ev.ToStatus != store.BugAwaitingDeploy || ev.Data["sha"] != mergeSHA || ev.Data["pr_number"] != float64(9):
				t.Fatalf("events = %+v", got.Events)
			}
			if n := h.ghCalls("pr view https://github.com/o/r/pull/9"); n != 1 {
				t.Fatalf("GitHub was asked for the merge commit %d times, want once", n)
			}
			es := h.bugEntries(h.feature)
			if last := es[len(es)-1]; last.Data["event"] != store.BugEventMergedAwaitingDeploy || last.FromRole != work.RoleSystem {
				t.Fatalf("the commission's ledger = %+v", es)
			}
		})
	}
}

func TestAFixCommissionMergedStartsTheDeployWait(t *testing.T) {
	h := newDeployHarness(t)
	b := h.linkFix()
	h.mergedPR(mergeSHA)
	h.poll()
	got := h.bug(b.ID)
	if got.Status != store.BugAwaitingDeploy || got.DeploySHA != mergeSHA || got.FixPRNumber != 7 || got.FixedAt != nil || got.ClosedAt != nil {
		t.Fatalf("bug = %+v", got.Bug)
	}
}

func TestASuccessfulDeployWithTheFixFixesTheBug(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	b := h.awaiting(mergeSHA)
	finished := time.Now().Add(time.Minute).Truncate(time.Millisecond)
	run := deployRun{ID: 42, Head: "later1", Conclusion: "success", Created: time.Now(), Updated: finished}
	h.setRuns(run, deployRun{ID: 41, Head: "older", Conclusion: "failure", Created: time.Now().Add(-time.Hour), Updated: time.Now().Add(-time.Hour)})
	h.write("compare.later1", "ahead")
	h.watch()
	got := h.bug(b.ID)
	ev := lastEvent(got)
	switch {
	case got.Status != store.BugFixed || got.DeployedAt == nil || !got.DeployedAt.Equal(finished):
		t.Fatalf("bug = %+v", got.Bug)
	case got.FixedAt == nil || !got.FixedAt.Equal(*got.DeployedAt) || got.ClosedAt == nil || !got.ClosedAt.Equal(*got.DeployedAt):
		t.Fatalf("fixed_at %v and closed_at %v are not deployed_at %v", got.FixedAt, got.ClosedAt, got.DeployedAt)
	case got.DeployRunURL != run.url() || got.DeployFailures != 0:
		t.Fatalf("the deploy run: %+v", got.Bug)
	case ev.Kind != store.BugEventDeployed || ev.ToStatus != store.BugFixed || ev.Data["run_url"] != run.url() || ev.Data["run_id"] != float64(42) || ev.Data["sha"] != "later1":
		t.Fatalf("events = %+v", got.Events)
	}
	es := h.bugEntries(h.feature)
	if last := es[len(es)-1]; last.Data["event"] != store.BugEventDeployed || last.FromRole != work.RoleSystem {
		t.Fatalf("the commission's ledger = %+v", es)
	}
	for _, want := range []string{"run list --workflow cloud-deploy.yml --branch main --status completed", "api repos/{owner}/{repo}/compare/" + mergeSHA + "...later1"} {
		if h.ghCalls(want) != 1 {
			t.Fatalf("gh was not asked %q once: %v", want, h.logLines("gh.log"))
		}
	}
	h.watch()
	if again := h.bug(b.ID); len(again.Events) != len(got.Events) || h.ghCalls("run list --workflow") != 1 {
		t.Fatalf("a deployed bug was watched again: %+v", again.Events)
	}
}

// A deploy that finished before Guild saw the merge counts as deployed when the wait began.
func TestADeployNeverPredatesTheWait(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	b := h.awaiting(mergeSHA)
	h.setRuns(deployRun{ID: 42, Head: mergeSHA, Conclusion: "success", Created: b.DeployWaitingAt.Add(-5 * time.Minute), Updated: b.DeployWaitingAt.Add(-time.Minute)})
	h.write("compare."+mergeSHA, "identical")
	h.watch()
	if got := h.bug(b.ID); got.Status != store.BugFixed || !got.DeployedAt.Equal(*b.DeployWaitingAt) {
		t.Fatalf("bug = %+v (waited since %v)", got.Bug, b.DeployWaitingAt)
	}
}

func TestAFailedDeployIsRecordedOnceAndTheBugKeepsWaiting(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	b := h.awaiting(mergeSHA)
	failed := deployRun{ID: 50, Head: "later1", Conclusion: "failure", Created: time.Now(), Updated: time.Now()}
	h.setRuns(failed)
	h.write("compare.later1", "ahead")
	h.watch()
	h.watch()
	got := h.bug(b.ID)
	ev := lastEvent(got)
	switch {
	case got.Status != store.BugAwaitingDeploy || got.DeployFailures != 1 || got.DeployRunURL != failed.url() || got.FixedAt != nil:
		t.Fatalf("bug = %+v", got.Bug)
	case strings.Count(eventKinds(got), store.BugEventDeployFailed) != 1:
		t.Fatalf("events = %s", eventKinds(got))
	case ev.Kind != store.BugEventDeployFailed || ev.ToStatus != store.BugAwaitingDeploy || ev.Data["run_url"] != failed.url() || ev.Data["conclusion"] != "failure":
		t.Fatalf("events = %+v", got.Events)
	}
	if es := h.bugEntries(h.feature); es[len(es)-1].Data["event"] != store.BugEventDeployFailed {
		t.Fatalf("the commission's ledger = %+v", es)
	}
	// A newer run that is cancelled is a second failure, and a later success deploys it.
	cancelled := deployRun{ID: 51, Head: "later2", Conclusion: "cancelled", Created: time.Now().Add(time.Second), Updated: time.Now().Add(time.Second)}
	h.setRuns(cancelled, failed)
	h.write("compare.later2", "ahead")
	h.watch()
	if got := h.bug(b.ID); got.Status != store.BugAwaitingDeploy || got.DeployFailures != 2 || got.DeployRunURL != cancelled.url() {
		t.Fatalf("after a cancelled run: %+v", got.Bug)
	}
	h.setRuns(deployRun{ID: 52, Head: "later3", Conclusion: "success", Created: time.Now().Add(2 * time.Second), Updated: time.Now().Add(2 * time.Second)}, cancelled, failed)
	h.write("compare.later3", "ahead")
	h.watch()
	if got := h.bug(b.ID); got.Status != store.BugFixed || got.DeployFailures != 2 || eventKinds(got) != "filed,triaged,fix_started,merged_awaiting_deploy,deploy_failed,deploy_failed,deployed" {
		t.Fatalf("after a success: %+v %s", got.Bug, eventKinds(got))
	}
}

func TestADeployRunWithoutTheFixChangesNothing(t *testing.T) {
	for _, status := range []string{"behind", "diverged"} {
		t.Run(status, func(t *testing.T) {
			h := newDeployHarness(t)
			h.setWorkflow("cloud-deploy.yml")
			b := h.awaiting(mergeSHA)
			h.setRuns(deployRun{ID: 60, Head: "before", Conclusion: "success", Created: time.Now(), Updated: time.Now()})
			h.write("compare.before", status)
			h.watch()
			if got := h.bug(b.ID); got.Status != store.BugAwaitingDeploy || len(got.Events) != len(b.Events) || got.DeployRunURL != "" {
				t.Fatalf("bug = %+v", got)
			}
		})
	}
}

// A run that started well before the fix merged is not asked about.
func TestADeployRunFromBeforeTheWaitIsIgnored(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	b := h.awaiting(mergeSHA)
	old := b.DeployWaitingAt.Add(-deployGrace - time.Minute)
	h.setRuns(deployRun{ID: 61, Head: "old1", Conclusion: "success", Created: old, Updated: old})
	h.write("compare.old1", "ahead")
	h.watch()
	if got := h.bug(b.ID); got.Status != store.BugAwaitingDeploy || h.ghCalls("api repos/{owner}/{repo}/compare/") != 0 {
		t.Fatalf("an old run was looked at: %+v", got.Bug)
	}
}

func TestAGitHubErrorChangesNothingAndIsRetried(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	b := h.awaiting(mergeSHA)
	h.setRuns(deployRun{ID: 70, Head: "later1", Conclusion: "success", Created: time.Now(), Updated: time.Now()})
	h.write("deploy-runs.fail", "HTTP 502")
	h.watch()
	if got := h.bug(b.ID); got.Status != store.BugAwaitingDeploy || len(got.Events) != len(b.Events) {
		t.Fatalf("a failed run list changed the bug: %+v", got)
	}
	h.remove("deploy-runs.fail")
	h.watch() // no compare.later1: the comparison fails
	if got := h.bug(b.ID); got.Status != store.BugAwaitingDeploy || len(got.Events) != len(b.Events) {
		t.Fatalf("a failed comparison changed the bug: %+v", got)
	}
	h.write("compare.later1", "ahead")
	h.watch()
	if got := h.bug(b.ID); got.Status != store.BugFixed || lastEvent(got).Kind != store.BugEventDeployed {
		t.Fatalf("the retry did not deploy the bug: %+v", got.Bug)
	}
	if n := h.ghCalls("run list --workflow"); n != 3 {
		t.Fatalf("the runs were read %d times, want 3", n)
	}
}

// Each pair of commits is compared once in a pass, however many bugs wait on it.
func TestOnePassComparesEachPairOnce(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	first := h.awaiting(mergeSHA)
	second := h.awaiting(mergeSHA)
	h.setRuns(deployRun{ID: 80, Head: "later1", Conclusion: "success", Created: time.Now(), Updated: time.Now()})
	h.write("compare.later1", "ahead")
	h.watch()
	for _, id := range []string{first.ID, second.ID} {
		if got := h.bug(id); got.Status != store.BugFixed {
			t.Fatalf("bug %s = %+v", id, got.Bug)
		}
	}
	if n := h.ghCalls("api repos/{owner}/{repo}/compare/"); n != 1 {
		t.Fatalf("compared %d times, want once", n)
	}
}

// With nothing waiting, or nothing the watcher can check, GitHub is asked nothing.
func TestTheWatcherAsksNothingWhenNoBugAwaitsADeploy(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	h.triageReplies(goodTriage)
	b, row := h.startErrand(h.file(h.feature, BugFileRequest{Description: "Totals are off by one"}).ID)
	h.file(h.feature, BugFileRequest{Description: "Search is slow"})
	h.mergedPR(mergeSHA)
	h.endErrandPR(row, "MERGED")
	if got := h.bug(b.ID); got.Status != store.BugFixed {
		t.Fatalf("bug = %+v", got.Bug)
	}
	h.watch()
	if n := h.ghCalls("run list"); n != 0 {
		t.Fatalf("gh run list was called %d times with no bug waiting", n)
	}
	// A deployment bug whose merge commit is unknown waits for the owner alone.
	h.triageReplies(deploymentTriage)
	h.awaiting("")
	h.watch()
	if n := h.ghCalls("run list"); n != 0 {
		t.Fatalf("gh run list was called %d times for a bug with no merge commit", n)
	}
}

func TestWithoutADeployWorkflowTheOwnerMarksItDeployed(t *testing.T) {
	h := newDeployHarness(t)
	b := h.awaiting(mergeSHA)
	h.watch()
	if n := h.ghCalls("run list"); n != 0 {
		t.Fatalf("gh run list was called %d times for a project with no deploy workflow", n)
	}
	before := time.Now().Truncate(time.Millisecond)
	var got BugView
	h.want(200, "POST", "/v1/bugs/"+b.ID+"/deployed", nil, &got)
	ev := lastEvent(got)
	switch {
	case got.Status != store.BugFixed || got.DeployedAt == nil || got.DeployedAt.Before(before) || !got.FixedAt.Equal(*got.DeployedAt) || !got.ClosedAt.Equal(*got.DeployedAt):
		t.Fatalf("bug = %+v", got.Bug)
	case ev.Kind != store.BugEventDeployed || ev.Data["by"] != store.SetByOwner || got.DeployRunURL != "":
		t.Fatalf("events = %+v", got.Events)
	}
	if es := h.bugEntries(h.feature); es[len(es)-1].Data["event"] != store.BugEventDeployed || es[len(es)-1].FromRole != work.RoleOwner {
		t.Fatalf("the commission's ledger = %+v", es)
	}
	if code := h.call("POST", "/v1/bugs/"+b.ID+"/deployed", nil, nil); code != 409 {
		t.Fatalf("marking a fixed bug deployed: %d", code)
	}
	open := h.file(h.feature, BugFileRequest{Description: "Another one"})
	if code := h.call("POST", "/v1/bugs/"+open.ID+"/deployed", nil, nil); code != 409 {
		t.Fatalf("marking an open bug deployed: %d", code)
	}
	if code := h.call("POST", "/v1/bugs/nope/deployed", nil, nil); code != 404 {
		t.Fatalf("marking an unknown bug deployed: %d", code)
	}
}

// A merge commit GitHub does not give still starts the wait; the owner ends it.
func TestAnUnknownMergeCommitStillWaits(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	b := h.awaiting("")
	if b.DeploySHA != "" || b.DeployWaitingAt == nil {
		t.Fatalf("bug = %+v", b.Bug)
	}
	h.want(200, "POST", "/v1/bugs/"+b.ID+"/deployed", nil, nil)
	if got := h.bug(b.ID); got.Status != store.BugFixed {
		t.Fatalf("bug = %+v", got.Bug)
	}
}

func TestABugWaitingForADeployCanBeReopenedOrEnded(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	b := h.awaiting(mergeSHA)
	h.setRuns(deployRun{ID: 90, Head: "later1", Conclusion: "failure", Created: time.Now(), Updated: time.Now()})
	h.write("compare.later1", "ahead")
	h.watch()
	var got BugView
	h.want(200, "POST", "/v1/bugs/"+b.ID+"/reopen", nil, &got)
	switch {
	case got.Status != store.BugOpen || got.ReopenCount != 1 || got.FixPRNumber != 0 || got.FixSessionID != "":
		t.Fatalf("bug = %+v", got.Bug)
	case got.DeploySHA != "" || got.DeployWaitingAt != nil || got.DeployedAt != nil || got.DeployRunURL != "" || got.DeployFailures != 0:
		t.Fatalf("the deploy wait was not cleared: %+v", got.Bug)
	}
	other := h.awaiting(mergeSHA)
	h.want(200, "PATCH", "/v1/bugs/"+other.ID, BugPatchRequest{Status: ptr(store.BugWontFix)}, &got)
	if got.Status != store.BugWontFix || got.ClosedAt == nil {
		t.Fatalf("won't fix from awaiting deploy: %+v", got.Bug)
	}
}

// The owner changing the category of a bug that waits for a deploy leaves it waiting.
func TestACategoryChangeLeavesTheDeployWait(t *testing.T) {
	h := newDeployHarness(t)
	b := h.awaiting(mergeSHA)
	var got BugView
	h.want(200, "PATCH", "/v1/bugs/"+b.ID, BugPatchRequest{Category: ptr(store.CategoryUserFacing)}, &got)
	if got.Status != store.BugAwaitingDeploy || got.Category != store.CategoryUserFacing || got.DeploySHA != mergeSHA {
		t.Fatalf("bug = %+v", got.Bug)
	}
}

func TestListingBugsAwaitingADeploy(t *testing.T) {
	h := newDeployHarness(t)
	b := h.awaiting(mergeSHA)
	h.file(h.feature, BugFileRequest{Description: "Another one"})
	var list BugList
	h.want(200, "GET", "/v1/bugs?status=awaiting_deploy", nil, &list)
	if len(list.Bugs) != 1 || list.Bugs[0].ID != b.ID {
		t.Fatalf("%+v", list)
	}
}

// The watcher passes again on its interval and stops, and is waited for, when its tasks stop.
func TestTheDeployWatcherStops(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	h.awaiting(mergeSHA)
	h.srv.deploys.run(func(ctx context.Context) { h.srv.deployWatchLoop(ctx, 10*time.Millisecond) })
	waitFor(t, "the watcher to pass twice", func() bool { return h.ghCalls("run list --workflow") >= 2 })
	stopped := make(chan struct{})
	go func() {
		h.srv.deploys.stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(15 * time.Second):
		t.Fatal("stopping did not end the deploy watcher")
	}
	if h.srv.deploys.run(func(context.Context) { t.Error("a task ran after stop") }) {
		t.Fatal("a task started after stop")
	}
}

// A fix that deployed counts as deployed even when a later run, also with the fix, failed.
func TestASuccessBeforeANewerFailureStillDeploys(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	b := h.awaiting(mergeSHA)
	finished := time.Now().Truncate(time.Millisecond)
	success := deployRun{ID: 100, Head: "later1", Conclusion: "success", Created: time.Now().Add(-time.Minute), Updated: finished}
	h.setRuns(deployRun{ID: 101, Head: "later2", Conclusion: "failure", Created: time.Now(), Updated: time.Now()}, success)
	h.write("compare.later1", "ahead")
	h.write("compare.later2", "ahead")
	h.watch()
	got := h.bug(b.ID)
	switch {
	case got.Status != store.BugFixed || !got.DeployedAt.Equal(finished) || got.DeployRunURL != success.url():
		t.Fatalf("bug = %+v", got.Bug)
	case got.DeployFailures != 0 || strings.Contains(eventKinds(got), store.BugEventDeployFailed):
		t.Fatalf("a failure after the deploy was recorded: %s", eventKinds(got))
	}
}

// Of the runs without a success, only the newest with the fix decides, and runs older than it that did
// not succeed are not compared.
func TestOnlyTheNewestRunWithTheFixIsAFailure(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	b := h.awaiting(mergeSHA)
	newest := deployRun{ID: 112, Head: "later3", Conclusion: "failure", Created: time.Now(), Updated: time.Now()}
	h.setRuns(newest,
		deployRun{ID: 111, Head: "later2", Conclusion: "timed_out", Created: time.Now().Add(-time.Minute), Updated: time.Now()},
		deployRun{ID: 110, Head: "later1", Conclusion: "cancelled", Created: time.Now().Add(-2 * time.Minute), Updated: time.Now()})
	h.write("compare.later3", "ahead")
	h.watch()
	got := h.bug(b.ID)
	if got.DeployFailures != 1 || got.DeployRunURL != newest.url() || lastEvent(got).Data["run_id"] != float64(112) {
		t.Fatalf("bug = %+v %+v", got.Bug, got.Events)
	}
	if n := h.ghCalls("api repos/{owner}/{repo}/compare/"); n != 1 {
		t.Fatalf("compared %d times, want once", n)
	}
}

// A re-run of a failed run that fails again is a second failure: each attempt counts.
func TestEachFailedAttemptOfARunCounts(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	b := h.awaiting(mergeSHA)
	first := deployRun{ID: 120, Head: "later1", Conclusion: "failure", Created: time.Now(), Updated: time.Now()}
	h.setRuns(first)
	h.write("compare.later1", "ahead")
	h.watch()
	rerun := first
	rerun.Attempt, rerun.Updated = 2, time.Now().Add(time.Minute)
	h.setRuns(rerun)
	h.watch()
	h.watch()
	got := h.bug(b.ID)
	switch {
	case got.Status != store.BugAwaitingDeploy || got.DeployFailures != 2 || got.DeployRunURL != rerun.attemptURL():
		t.Fatalf("bug = %+v", got.Bug)
	case strings.Count(eventKinds(got), store.BugEventDeployFailed) != 2 || lastEvent(got).Data["attempt"] != float64(2) || lastEvent(got).Data["run_url"] != rerun.attemptURL():
		t.Fatalf("events = %+v", got.Events)
	}
}

// One fix of two deployment bugs asks GitHub for its merge commit once.
func TestOneFixLooksUpItsMergeCommitOnce(t *testing.T) {
	h := newDeployHarness(t)
	first, row := h.startErrand(h.file(h.feature, BugFileRequest{Description: "The deploy drops the env file"}).ID)
	second := h.file(h.feature, BugFileRequest{Description: "The deploy forgets the cache"})
	if _, err := h.srv.store.UpdateBug(second.ID, func(x *store.Bug) ([]store.BugNote, error) {
		x.Status, x.FixKind, x.FixSessionID = store.BugFixing, store.BugFixErrand, row.ID
		return []store.BugNote{{Kind: store.BugEventFixStarted, Data: map[string]any{"as": store.BugFixErrand, "session_id": row.ID}}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	h.mergedPR(mergeSHA)
	h.endErrandPR(row, "MERGED")
	for _, id := range []string{first.ID, second.ID} {
		if got := h.bug(id); got.Status != store.BugAwaitingDeploy || got.DeploySHA != mergeSHA {
			t.Fatalf("bug %s = %+v", id, got.Bug)
		}
	}
	if n := h.ghCalls("pr view https://github.com/o/r/pull/9"); n != 1 {
		t.Fatalf("GitHub was asked for the merge commit %d times, want once", n)
	}
}

// Starting the daemon's bug tasks starts the deploy watcher.
func TestStartingTheDaemonWatchesDeploys(t *testing.T) {
	h := newDeployHarness(t)
	h.setWorkflow("cloud-deploy.yml")
	h.awaiting(mergeSHA)
	h.srv.startBugTasks()
	waitFor(t, "the deploy watcher's first pass", func() bool { return h.ghCalls("run list --workflow") >= 1 })
}

// The merge commit is looked up only for a fix of a deployment bug whose commit is not known, and the
// caller's pull request is never changed.
func TestWithMergeCommitLeavesThePullRequestAlone(t *testing.T) {
	h := newDeployHarness(t)
	h.mergedPR(mergeSHA)
	lookups := func() int { return h.ghCalls("pr view https://github.com/o/r/pull/9") }
	pr := &fixedBy{number: 9, url: "https://github.com/o/r/pull/9"}
	user := store.Bug{ID: "u", Repo: h.repo, Category: store.CategoryUserFacing}
	deploy := store.Bug{ID: "d", Repo: h.repo, Category: store.CategoryDeployment}
	if got := h.srv.withMergeCommit(pr, []store.Bug{user}); got != pr || lookups() != 0 {
		t.Fatalf("a fix of no deployment bug: %+v, %d lookups", got, lookups())
	}
	got := h.srv.withMergeCommit(pr, []store.Bug{user, deploy})
	if got.sha != mergeSHA || got.number != 9 || pr.sha != "" || lookups() != 1 {
		t.Fatalf("got %+v, the caller's %+v, %d lookups", got, pr, lookups())
	}
	known := &fixedBy{number: 9, sha: "known"}
	if got := h.srv.withMergeCommit(known, []store.Bug{deploy}); got != known || lookups() != 1 {
		t.Fatalf("a known merge commit was looked up: %+v, %d lookups", got, lookups())
	}
	if got := h.srv.withMergeCommit(nil, []store.Bug{deploy}); got != nil || lookups() != 1 {
		t.Fatalf("an abandoned fix: %+v, %d lookups", got, lookups())
	}
}
