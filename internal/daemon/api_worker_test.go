//go:build integration

package daemon

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/guard"
	"github.com/nickreck/guild/internal/readonly"
	"github.com/nickreck/guild/internal/recap"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
)

const handoffPlan = "Do X then Y.\nAcceptance: tests pass."

// handOff has the manager write and submit a plan; at levels that ask, the owner approves it. It
// returns the work item and manager ids. The worker is not waited for.
func (w *workHarness) handOff(level int) (workID, mgr string) {
	w.t.Helper()
	d := w.createWork(func(r *WorkCreateRequest) { r.Autonomy = level })
	workID, mgr = d.Work.ID, d.Work.ManagerSession
	w.mustTool(mgr, "update_plan", map[string]any{"body": handoffPlan, "change_note": "draft"}, "")
	res := w.mustTool(mgr, "submit_plan", nil, "")
	if res["status"] == "awaiting_approval" {
		w.want(200, "POST", "/v1/work/"+workID+"/approve", WorkApproveRequest{Version: 1}, nil)
	}
	return workID, mgr
}

// waitWorker waits for the work item's worker session to exist and returns its row.
func (w *workHarness) waitWorker(workID string) sessions.Row {
	w.t.Helper()
	var row sessions.Row
	w.pump("the worker is started", func() bool {
		var d WorkDetail
		if w.call("GET", "/v1/work/"+workID, nil, &d) != 200 || d.Work.WorkerSession == "" {
			return false
		}
		for _, r := range d.Sessions {
			if r.ID == d.Work.WorkerSession {
				row = r
				return true
			}
		}
		return false
	})
	return row
}

func (w *workHarness) workerCount(workID string) int {
	n := 0
	for _, r := range w.detail(workID).Sessions {
		if r.Role == "worker" {
			n++
		}
	}
	return n
}

// workerLaunches are the logged launches of worker sessions (told apart by their prompt).
func (w *workHarness) workerLaunches() []string {
	var out []string
	for _, l := range w.roLaunches() {
		if strings.Contains(l, "You are the implementer of one piece of structured engineering work") {
			out = append(out, l)
		}
	}
	return out
}

func (w *workHarness) waitWorkerLaunches(n int) []string {
	w.t.Helper()
	var got []string
	waitFor(w.t, "worker launches logged", func() bool { got = w.workerLaunches(); return len(got) >= n })
	return got
}

func wantWorkerArgv(t *testing.T, label, argv string) {
	t.Helper()
	for _, want := range []string{
		"--permission-mode auto", "--disallowedTools AskUserQuestion", "mcp__guild-work__*", "mcp__guild-memory__*",
		"--mcp-config ", "--append-system-prompt ", "You are the implementer of one piece of structured engineering work",
		"Do X then Y.", "consult_manager", "get_plan",
	} {
		if !strings.Contains(argv, want) {
			t.Errorf("%s: argv lacks %q:\n%s", label, want, argv)
		}
	}
	for _, no := range []string{"dontAsk", "--permission-prompts none", "bypassPermissions", "dangerously", "read-only"} {
		if strings.Contains(argv, no) {
			t.Errorf("%s: argv must not contain %q", label, no)
		}
	}
}

func TestWorkerStartsAtFreeReinWithoutApprovalAndOnlyAfterApprovalAtBalanced(t *testing.T) {
	w := newWorkHarness(t)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "work_worker_model", Value: "haiku"}, nil)

	// Balanced: the plan waits for the owner, and no worker exists meanwhile.
	d := w.createWork(func(r *WorkCreateRequest) { r.Autonomy = 5 })
	id, mgr := d.Work.ID, d.Work.ManagerSession
	w.mustTool(mgr, "update_plan", map[string]any{"body": handoffPlan, "change_note": "draft"}, "")
	w.mustTool(mgr, "submit_plan", nil, "")
	for i := 0; i < 3; i++ {
		w.pump("tick", func() bool { return true })
	}
	if d = w.detail(id); d.Work.WorkerSession != "" || d.Work.Phase != "awaiting_approval" || w.workerCount(id) != 0 {
		t.Fatalf("no worker before approval: %+v", d.Work)
	}
	w.want(200, "POST", "/v1/work/"+id+"/approve", WorkApproveRequest{Version: 1}, nil)
	row := w.waitWorker(id)
	if row.Role != "worker" || row.WorkID != id || row.Policy != "" || row.Mode != "chat" || row.Model != "haiku" {
		t.Fatalf("%+v", row.Session)
	}
	if !strings.HasPrefix(row.Branch, "agent/") || row.Worktree == "" || readonly.IsScratch(row.Worktree) || row.BaseBranch != "main" {
		t.Fatalf("a worker has its own normal worktree and branch: %+v", row.Session)
	}
	w.pump("phase implementing", func() bool { return w.detail(id).Work.Phase == "implementing" })
	wantWorkerArgv(t, "create", w.waitWorkerLaunches(1)[0])
	// The manager is told, with the path and how to read it.
	w.pump("manager told", func() bool { return w.delivered("Its worktree is "+row.Worktree) >= 1 })

	// Free rein: the manager's own submit_plan starts the worker.
	w2 := newWorkHarness(t)
	id2, _ := w2.handOff(1)
	row2 := w2.waitWorker(id2)
	if row2.Role != "worker" {
		t.Fatalf("%+v", row2.Session)
	}
}

func TestWorkerIsStartedExactlyOnceUnderConcurrentTriggers(t *testing.T) {
	w := newWorkHarness(t)
	d := w.createWork(func(r *WorkCreateRequest) { r.Autonomy = 5 })
	id, mgr := d.Work.ID, d.Work.ManagerSession
	w.mustTool(mgr, "update_plan", map[string]any{"body": handoffPlan, "change_note": "draft"}, "")
	w.mustTool(mgr, "submit_plan", nil, "")
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(2)
		go func() { defer wg.Done(); w.srv.workSvc().Approve(id, 1) }()
		go func() { defer wg.Done(); w.srv.orch.Load().Reconcile(id) }()
	}
	wg.Wait()
	w.waitWorker(id)
	for i := 0; i < 3; i++ {
		w.srv.orch.Load().Reconcile(id)
		w.pump("tick", func() bool { return true })
	}
	if n := w.workerCount(id); n != 1 {
		t.Fatalf("%d workers", n)
	}
	if n := len(w.waitWorkerLaunches(1)); n != 1 {
		t.Fatalf("%d worker launches", n)
	}
}

func TestWorkerProfileSurvivesRetryFallbackAndRestore(t *testing.T) {
	w := newWorkHarness(t)
	w.want(200, "POST", "/v1/settings", SettingRequest{Key: "claude_fallback", Value: "haiku"}, nil)
	id, mgr := w.handOff(1)
	row := w.waitWorker(id)
	wk := row.ID
	wantWorkerArgv(t, "create", w.waitWorkerLaunches(1)[0])

	w.want(200, "POST", "/v1/sessions/"+wk+"/retry", nil, nil)
	got := w.waitWorkerLaunches(2)
	wantWorkerArgv(t, "retry", got[1])
	if !strings.Contains(got[1], "haiku") {
		t.Errorf("fallback model missing: %s", got[1])
	}
	if code, res := w.tool(wk, "get_plan", nil, ""); code != 200 || res.(map[string]any)["body"] != handoffPlan {
		t.Fatalf("the worker's token works after a relaunch: %d %v", code, res)
	}

	// Exactly two launches so far: a retry must not also be answered by the orchestrator's own
	// relaunch of a session it wrongly thought had died (that fresh copy has no transcript).
	before := len(w.workerLaunches())
	if before != 2 {
		t.Fatalf("create and retry are two launches, got %d: %v", before, w.workerLaunches())
	}
	w.restart(t, mgr, wk)
	got = w.waitWorkerLaunches(before + 1)
	wantWorkerArgv(t, "restore", got[before])
	if !strings.Contains(got[before], "--resume") {
		t.Errorf("restore should resume: %s", got[before])
	}
	if code, _ := w.tool(wk, "get_plan", nil, ""); code != 200 {
		t.Fatalf("the token keeps working after a restart: %d", code)
	}
}

func TestManagerReadsTheWorkerTreeButCannotWriteIt(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.handOff(1)
	row := w.waitWorker(id)
	w.pump("manager told", func() bool { return w.delivered("git -C "+row.Worktree+" diff") >= 1 })
	// The manager's next launch (a retry) carries the worker tree as an added directory.
	w.want(200, "POST", "/v1/sessions/"+mgr+"/retry", nil, nil)
	var last string
	waitFor(t, "relaunch with the worker tree", func() bool {
		for _, l := range w.roLaunches() {
			if strings.Contains(l, "You are the manager of one piece") && strings.Contains(l, "--add-dir "+row.Worktree) {
				last = l
				return true
			}
		}
		return false
	})
	if !strings.Contains(last, "--permission-mode dontAsk") || !strings.Contains(last, "mcp__guild-work__*") {
		t.Fatalf("the manager keeps its read-only profile: %s", last)
	}
	// Readable yes, writable no: the sandbox writes only the scratch tree and the cache list.
	set := readSettings(t, mgr)
	fs := set["sandbox"].(map[string]any)["filesystem"].(map[string]any)
	for _, p := range toStrings(fs["allowWrite"]) {
		if strings.HasPrefix(row.Worktree, p) || strings.HasPrefix(p, row.Worktree) {
			t.Fatalf("the worker tree must not be writable for the manager: allowWrite has %s", p)
		}
	}
	if _, err := os.Stat(row.Worktree); err != nil {
		t.Fatal(err)
	}
}

// consultAs runs a consult as the worker in the background and returns where its result will be.
func (w *workHarness) consultAs(workID, idem, question string) chan map[string]any {
	ch := make(chan map[string]any, 1)
	go func() {
		out, err := w.srv.workSvc().Call(workID, "worker", "consult_manager", map[string]any{"kind": "ambiguity", "question": question, "context": "ctx"}, idem)
		m, _ := out.(map[string]any)
		if err != nil {
			m = map[string]any{"error": err.Error()}
		}
		ch <- m
	}()
	return ch
}

func (w *workHarness) waitConsult(workID string) store.WorkEntry {
	w.t.Helper()
	var c store.WorkEntry
	waitFor(w.t, "the consult is recorded", func() bool {
		cs, _ := w.srv.store.OpenConsults(workID)
		if len(cs) > 0 {
			c = cs[len(cs)-1]
		}
		return len(cs) > 0
	})
	return c
}

func TestConsultInBandAndSlowOverTheDaemon(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.handOff(1)
	wk := w.waitWorker(id).ID

	// In time: the answer is the tool result; no message carries it.
	w.srv.workSvc().ConsultWait = 30 * time.Second
	res := w.consultAs(id, "c-fast", "Cache or not?")
	c := w.waitConsult(id)
	w.pump("the consult reaches the manager", func() bool { return w.delivered(fmt.Sprintf("Consult #%d from the worker", c.ID)) >= 1 })
	w.mustTool(mgr, "answer_worker", map[string]any{"consult_id": float64(c.ID), "answer": "Cache it, ttl 60s.", "class": "none", "facts": noFacts()}, "")
	if r := <-res; r["status"] != "answered" || r["answer"] != "Cache it, ttl 60s." {
		t.Fatalf("%v", r)
	}
	for i := 0; i < 3; i++ {
		w.pump("tick", func() bool { return true })
	}
	if n := w.delivered("Cache it, ttl 60s."); n != 0 {
		t.Fatalf("answered in-band, so never also a message: %d", n)
	}

	// Slow: pending now, the answer arrives later as exactly one message from the manager.
	w.srv.workSvc().ConsultWait = 40 * time.Millisecond
	if r := <-w.consultAs(id, "c-slow", "Which API?"); r["status"] != "pending" {
		t.Fatalf("%v", r)
	}
	slow := w.waitConsult(id)
	w.mustTool(mgr, "answer_worker", map[string]any{"consult_id": float64(slow.ID), "answer": "Use the v2 API.", "class": "none", "facts": noFacts()}, "")
	w.pump("the answer arrives as a message", func() bool { return w.delivered("Use the v2 API.") >= 1 })
	for i := 0; i < 3; i++ {
		w.pump("tick", func() bool { return true })
	}
	if n := w.delivered("Use the v2 API."); n != 1 {
		t.Fatalf("%d", n)
	}
	var tagged string
	for _, l := range w.logLines("msgs.log") {
		if strings.Contains(l, "Use the v2 API.") {
			tagged = l
		}
	}
	if !strings.Contains(tagged, "[from manager]") {
		t.Fatalf("the message carries its source: %s", tagged)
	}
	if code, _ := w.tool(wk, "ask_owner", map[string]any{"questions": []any{"?"}, "context": "c"}, ""); code != 400 {
		t.Fatalf("the worker cannot use an owner-facing tool: %d", code)
	}
	if d := w.detail(id); d.NeedsYou != 0 {
		t.Fatalf("%+v", d.OpenItems)
	}
}

func TestDaemonRestartMidConsultLosesNothingAndDuplicatesNothing(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.handOff(1)
	wk := w.waitWorker(id).ID
	w.srv.workSvc().ConsultWait = 30 * time.Second
	res := w.consultAs(id, "consult-1", "Should I rename the table?")
	c := w.waitConsult(id)
	tag := fmt.Sprintf("Consult #%d from the worker", c.ID)
	w.pump("the consult reaches the manager", func() bool { return w.delivered(tag) >= 1 })

	w.restart(t, mgr, wk) // the old daemon stops: the waiting call degrades to "pending, retry"
	r := <-res
	if r["status"] == "answered" || r["error"] != nil {
		t.Fatalf("%v", r)
	}
	// The worker repeats the same call on the new daemon: it finds the same consult.
	w.srv.workSvc().ConsultWait = 20 * time.Millisecond
	if again := <-w.consultAs(id, "consult-1", "Should I rename the table?"); again["status"] != "pending" {
		t.Fatalf("%v", again)
	}
	if cs, _ := w.srv.store.EntriesOfKind(id, "consult"); len(cs) != 1 {
		t.Fatalf("the consult must not be duplicated: %d", len(cs))
	}
	// The manager answers after the restart: one message, delivered once.
	w.mustTool(mgr, "answer_worker", map[string]any{"consult_id": float64(c.ID), "answer": "Keep the table name.", "class": "none", "facts": noFacts()}, "")
	w.pump("the answer reaches the worker", func() bool { return w.delivered("Keep the table name.") >= 1 })
	for i := 0; i < 3; i++ {
		w.pump("tick", func() bool { return true })
	}
	if n := w.delivered("Keep the table name."); n != 1 {
		t.Fatalf("%d", n)
	}
	if n := w.delivered(tag); n != 1 {
		t.Fatalf("the consult reached the manager %d times across the restart", n)
	}
	w.pump("the worker was told it was resumed", func() bool { return w.delivered("consult #"+itoa(c.ID)) >= 1 })
}

func TestPlanRevisionAfterHandoffReachesTheWorkerPerPolicy(t *testing.T) {
	// Balanced: a plan revision is only told, not asked. A scope change must wait for the owner.
	w := newWorkHarness(t)
	id, mgr := w.handOff(1)
	w.waitWorker(id)
	w.mustTool(mgr, "update_plan", map[string]any{"body": handoffPlan + "\nAlso Z.", "change_note": "add Z", "change_class": "plan_revision"}, "")
	w.pump("the worker is told", func() bool { return w.delivered("Plan version 2: add Z") >= 1 })

	w4 := newWorkHarness(t)
	d := w4.createWork(func(r *WorkCreateRequest) { r.Autonomy = 7 })
	id4, mgr4 := d.Work.ID, d.Work.ManagerSession
	w4.mustTool(mgr4, "update_plan", map[string]any{"body": handoffPlan, "change_note": "draft"}, "")
	w4.mustTool(mgr4, "submit_plan", nil, "")
	w4.want(200, "POST", "/v1/work/"+id4+"/approve", WorkApproveRequest{Version: 1}, nil)
	wk := w4.waitWorker(id4).ID
	out := w4.mustTool(mgr4, "update_plan", map[string]any{"body": handoffPlan + "\nAlso Z.", "change_note": "add Z"}, "")
	if out["state"] != "proposed" {
		t.Fatalf("%v", out)
	}
	for i := 0; i < 3; i++ {
		w4.pump("tick", func() bool { return true })
	}
	if w4.delivered("Plan version 2") != 0 {
		t.Fatal("the worker is not told before the owner approves")
	}
	if _, res := w4.tool(wk, "get_plan", nil, ""); res.(map[string]any)["version"].(float64) != 1 {
		t.Fatalf("%v", res)
	}
	w4.want(200, "POST", "/v1/work/"+id4+"/approve", WorkApproveRequest{Version: 2}, nil)
	w4.pump("told after approval", func() bool { return w4.delivered("Plan version 2: add Z") >= 1 })
	if _, res := w4.tool(wk, "get_plan", nil, ""); res.(map[string]any)["version"].(float64) != 2 {
		t.Fatalf("%v", res)
	}
}

func TestReportDoneVerifyInstructBackAndCompleteOpensADraftPRFromTheWorkerBranch(t *testing.T) {
	w := newBuildersHarness(t)
	id, mgr := w.handOff(1)
	row := w.waitWorker(id)
	wk := w.srv.workSvc()
	_ = wk
	w.mustTool(row.ID, "report_progress", map[string]any{"milestone": "half way", "summary": "s"}, "")
	w.mustTool(row.ID, "report_done", map[string]any{"summary": "Did X and Y.", "verification": "go test passed"}, "")
	if d := w.detail(id); d.Work.Phase != "verifying" {
		t.Fatalf("%s", d.Work.Phase)
	}
	w.pump("the manager is asked to verify", func() bool { return w.delivered("The worker reports it is done") >= 1 })
	w.mustTool(mgr, "instruct_worker", map[string]any{"message": "Also add the test for Y."}, "")
	if d := w.detail(id); d.Work.Phase != "implementing" {
		t.Fatalf("%s", d.Work.Phase)
	}
	w.pump("the worker is sent back", func() bool { return w.delivered("Also add the test for Y.") >= 1 })
	w.mustTool(row.ID, "report_done", map[string]any{"summary": "Added."}, "")
	w.mustTool(mgr, "complete_work", map[string]any{"type": "feature", "report": "Everything holds."}, "")
	w.pump("the draft pull request is open", func() bool {
		d := w.detail(id)
		return d.Work.Phase == "pr_open" && !d.Work.Closed && len(d.Deliverables) == 1
	})
	d := w.detail(id)
	for _, r := range d.Sessions {
		if (r.ID == mgr) == r.Closed {
			t.Fatalf("the worker closes and the master stays: session %s (%s) closed=%v", r.ID, r.Role, r.Closed)
		}
	}
	log, _ := os.ReadFile(w.ghLog)
	if n := strings.Count(string(log), "pr create"); n != 1 || !strings.Contains(string(log), "--draft") || !strings.Contains(string(log), "Everything holds.") {
		t.Fatalf("exactly one draft PR with the report in its body: %s", log)
	}
	if gitOut(t, w.origin, "rev-parse", row.Branch) == "" {
		t.Fatalf("the worker's branch %s is pushed", row.Branch)
	}
	// The branch is left for the owner.
	out, _ := exec.Command("git", "-C", w.repo, "branch", "--list", row.Branch).Output()
	if !strings.Contains(string(out), row.Branch) {
		t.Fatalf("the worker's branch is left alone: %q", out)
	}
	ents := w.entriesOf(id)
	done := false
	for _, e := range ents {
		done = done || (e.Kind == "checkpoint" && e.Data["completion"] == true && strings.Contains(e.Body, "Everything holds."))
	}
	if !done {
		t.Fatal("the report went to the owner")
	}
}

func TestMergedPRIsRoutedToTheWorkItemForWorkSessionsOnly(t *testing.T) {
	w := newWorkHarness(t)
	id, _ := w.handOff(1)
	row := w.waitWorker(id)
	w.srv.closeIfDone(row.Session, recap.Activity{PRs: []store.SessionPR{{State: "MERGED"}}, NewlyClosed: []int{7}})
	r, err := w.srv.sess.Get(row.ID)
	if err != nil || r.Closed {
		t.Fatalf("a work session is not auto-closed when its PR merges: %+v %v", r.Closed, err)
	}
	w.pump("verifying", func() bool { return w.detail(id).Work.Phase == "verifying" })
	w.pump("the manager is told", func() bool { return w.delivered("pull request (#7)") >= 1 })
	if _, err := os.Stat(row.Worktree); err != nil {
		t.Fatalf("the worktree stays: %v", err)
	}
	// An ordinary session still closes.
	plain := w.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "hi", Name: "plain", Mode: "chat"})
	w.srv.closeIfDone(plain.Session, recap.Activity{PRs: []store.SessionPR{{State: "MERGED"}}, NewlyClosed: []int{8}})
	if r, _ := w.srv.sess.Get(plain.ID); !r.Closed {
		t.Fatal("ordinary sessions still auto-close")
	}
}

func TestClosingAWorkSessionByHandPausesTheWorkAndRestartRecovers(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.handOff(1)
	row := w.waitWorker(id)
	// The session row exists before its launch is logged; closing first can kill it before the
	// launch is ever recorded, so wait for the launch.
	w.waitWorkerLaunches(1)
	w.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	w.pump("paused with an owner item", func() bool {
		d := w.detail(id)
		return d.Work.Paused && d.NeedsYou == 1
	})
	d := w.detail(id)
	it := d.OpenItems[0]
	if it.Kind != "owner_question" || it.Data["kind"] != "session_closed" || it.Data["role"] != "worker" || it.Title != "A session was closed. Resume, restart it, or close the work?" {
		t.Fatalf("%+v", it)
	}
	for i := 0; i < 3; i++ {
		w.pump("tick", func() bool { return true })
	}
	launches := len(w.waitWorkerLaunches(1))
	// Restart the worker: a fresh conversation (same session), and the item is resolved.
	d = WorkDetail{} // omitted fields would keep their old values
	w.want(200, "POST", "/v1/work/"+id+"/restart", WorkRestartRequest{Role: "worker"}, &d)
	if d.Work.Paused || d.NeedsYou != 0 {
		t.Fatalf("%+v", d)
	}
	got := w.waitWorkerLaunches(launches + 1)
	if !strings.Contains(got[len(got)-1], "You are the implementer") {
		t.Fatal("restarted with the worker profile")
	}
	if r, _ := w.srv.sess.Get(row.ID); r.Closed {
		t.Fatal("the session is open again")
	}
	w.want(400, "POST", "/v1/work/"+id+"/restart", WorkRestartRequest{Role: "nobody"}, nil)

	// Closing the manager the same way, then resuming reopens it.
	w.want(200, "POST", "/v1/sessions/"+mgr+"/close", nil, nil)
	w.pump("paused again", func() bool { return w.detail(id).Work.Paused })
	d = WorkDetail{}
	w.want(200, "POST", "/v1/work/"+id+"/resume", nil, &d)
	if d.Work.Paused || d.NeedsYou != 0 {
		t.Fatalf("%+v", d)
	}
	if r, _ := w.srv.sess.Get(mgr); r.Closed {
		t.Fatal("resume reopens the manager")
	}
	// Answering the item with "Close the work" closes the item.
	w.want(200, "POST", "/v1/sessions/"+mgr+"/close", nil, nil)
	w.pump("paused", func() bool { return w.detail(id).NeedsYou == 1 })
	d = w.detail(id)
	w.want(200, "POST", "/v1/work/"+id+"/answer", WorkAnswerRequest{Entry: d.OpenItems[0].ID, Text: "Close the work"}, &d)
	if !d.Work.Closed {
		t.Fatalf("%+v", d.Work)
	}
}

func TestWorkerAndManagerSessionsKeepTheirRoleRules(t *testing.T) {
	w := newWorkHarness(t)
	id, mgr := w.handOff(1)
	row := w.waitWorker(id)
	w.want(400, "POST", "/v1/sessions/"+row.ID+"/mode", ModeRequest{Mode: "terminal"}, nil)
	w.want(409, "POST", "/v1/sessions/"+row.ID+"/model", map[string]string{"model": "grok-4"}, nil)
	_ = mgr
	for _, a := range row.Actions {
		if a == "view" {
			t.Fatalf("a worker has no terminal view: %v", row.Actions)
		}
	}
}

// guard: the manager may read the worker's tree through read-only git, and only that way.
func TestGuardAllowsReadOnlyGitOnTheWorkerTree(t *testing.T) {
	tree := filepath.Join(t.TempDir(), "wt")
	for _, cmd := range []string{"git -C " + tree + " diff", "git -C " + tree + " log --oneline -5", "git -C " + tree + " status --short", "git -C " + tree + " diff --stat main...HEAD"} {
		if got := guard.Classify(cmd); !got.Allow {
			t.Errorf("%q should be allowed: %s", cmd, got.Reason)
		}
	}
	for _, cmd := range []string{"git -C " + tree + " commit -am x", "git -C " + tree + " checkout -b y", "echo x > " + tree + "/f.go", "git -C " + tree + " reset --hard"} {
		if got := guard.Classify(cmd); got.Allow {
			t.Errorf("%q must be denied", cmd)
		}
	}
}
