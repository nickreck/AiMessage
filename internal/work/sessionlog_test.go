//go:build integration

package work

import (
	"errors"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/store"
)

// Every work tool call a job's agent makes is recorded, allowed or refused, with its role, its piece,
// whether it worked, how long it took and why it failed.
func TestToolCallsAreRecordedAllowedAndRefused(t *testing.T) {
	f := newOrch(t)
	f.graphWork(t, pieceSpec{"a", 1, nil}, pieceSpec{"b", 1, nil})
	f.orch.Reconcile("w1")
	sid := f.piece(t, "a").SessionID
	f.builder(t, "a", "get_plan", nil)
	// Refused by ToolAllowed: a builder cannot submit a plan.
	if _, err := f.svc.CallSession("w1", RoleWorker, sid, "submit_plan", map[string]any{"x": "y"}, "k9"); err == nil {
		t.Fatal("a builder cannot submit a plan")
	}
	// Refused by the builder mapping: a session that serves no piece.
	if _, err := f.svc.CallSession("w1", RoleWorker, "ghost", "get_plan", nil, ""); err == nil {
		t.Fatal("a session without a piece must be refused")
	}
	f.manager(t, "get_work_state", nil)

	calls, err := f.st.ListToolCalls("w1", time.Time{})
	if err != nil || len(calls) != 4 {
		t.Fatalf("four calls recorded: %+v %v", calls, err)
	}
	ok, refused, ghost, mgr := calls[0], calls[1], calls[2], calls[3]
	if !ok.OK || ok.Name != "get_plan" || ok.Role != RoleWorker || ok.PieceID != "a" || ok.SessionID != sid || ok.Error != "" || ok.DurationMS < 0 || ok.At.IsZero() {
		t.Fatalf("allowed call: %+v", ok)
	}
	if refused.OK || refused.Name != "submit_plan" || refused.PieceID != "a" || refused.Error == "" || refused.ArgsBytes == 0 || refused.IdemKey != "k9" || refused.DurationMS < 0 {
		t.Fatalf("refused call: %+v", refused)
	}
	if ghost.OK || ghost.SessionID != "ghost" || ghost.PieceID != "" || ghost.Error == "" {
		t.Fatalf("call of a session that serves nothing: %+v", ghost)
	}
	if !mgr.OK || mgr.Role != RoleManager || mgr.PieceID != "" || mgr.Name != "get_work_state" {
		t.Fatalf("manager call: %+v", mgr)
	}
}

// A failure to record a tool call never fails the call.
func TestAToolCallWorksWhenItCannotBeRecorded(t *testing.T) {
	f := newOrch(t)
	if _, err := f.st.DB.Exec(`DROP TABLE work_tool_calls`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.CallSession("w1", RoleManager, "m1", "get_work_state", nil, ""); err != nil {
		t.Fatalf("the call fails with its record: %v", err)
	}
}

// The manager's session_started is written once, with its model, whether the daemon wrote it when it
// created the session or the orchestrator's repair started a manager that was never created.
func TestManagerSessionStartedOnceWithItsModel(t *testing.T) {
	f := newOrch(t)
	// The daemon created it.
	f.svc.SessionStarted("w1", "m1", RoleManager, "opus", "high", "claude")
	f.svc.SessionStarted("w1", "m1", RoleManager, "opus", "high", "claude")
	es := f.entriesOfKind(KindSessionStarted)
	if len(es) != 1 {
		t.Fatalf("one entry: %+v", es)
	}
	e := es[0]
	if e.Data["model"] != "opus" || e.Data["effort"] != "high" || e.Data["tool"] != "claude" || e.Data["role"] != RoleManager || e.Data["session"] != "m1" ||
		e.FromRole != RoleSystem || e.ToRole != RoleOwner || e.Title == "" {
		t.Fatalf("%+v", e)
	}
}

func TestManagerSessionStartedByTheRepairPath(t *testing.T) {
	f := newOrch(t)
	f.agents.set("m1", SessionInfo{}) // no session at all: the daemon stopped before creating it
	f.kickoff(t)
	// The daemon's StartManager writes the session record; the ledger entry takes its model from it.
	if err := f.st.SaveSession(store.Session{ID: "m1", Name: "Plan", Tool: "claude", Model: "opus", Effort: "medium", Status: "idle", StartedAt: f.now, StateAt: f.now}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		f.orch.Reconcile("w1")
	}
	if len(f.agents.mgrStarted) != 1 {
		t.Fatalf("managers started: %v", f.agents.mgrStarted)
	}
	es := f.entriesOfKind(KindSessionStarted)
	if len(es) != 1 || es[0].Data["model"] != "opus" || es[0].Data["effort"] != "medium" || es[0].Data["session"] != "m1" {
		t.Fatalf("one session_started with the model: %+v", es)
	}
	// The daemon's own record of the same start (a race with the repair) is not a second entry.
	f.svc.SessionStarted("w1", "m1", RoleManager, "opus", "medium", "claude")
	if es := f.entriesOfKind(KindSessionStarted); len(es) != 1 {
		t.Fatalf("still one: %+v", es)
	}
}

// The single worker's start is recorded too.
func TestWorkerSessionStarted(t *testing.T) {
	f := newOrch(t)
	wid := f.settled(t)
	var found bool
	for _, e := range f.entriesOfKind(KindSessionStarted) {
		if e.Data["session"] == wid && e.Data["role"] == RoleWorker {
			found = true
		}
	}
	if !found {
		t.Fatalf("no session_started for the worker: %+v", f.entriesOfKind(KindSessionStarted))
	}
}

// A resume and a restart of an exited manager each write a session_relaunched entry, and so does
// the owner's restart.
func TestRelaunchesAreRecorded(t *testing.T) {
	f := newOrch(t)
	f.kickoff(t)
	f.orch.Reconcile("w1")
	f.agents.ack(f.agents.sendsTo("m1")[0].id)
	f.orch.Reconcile("w1")
	f.svc.Store.SavePlan("w1", "THE PLAN BODY", "n", "", store.PlanCurrent)

	f.agents.set("m1", SessionInfo{Exists: true, Exited: true, ChatID: "chat1"})
	f.orch.Reconcile("w1") // resume
	f.orch.Reconcile("w1") // still exited: a fresh restart
	if len(f.agents.resumes) != 1 || len(f.agents.restarts) != 1 {
		t.Fatalf("%v %v", f.agents.resumes, f.agents.restarts)
	}
	if err := f.orch.RestartRole("w1", RoleManager); err != nil {
		t.Fatal(err)
	}
	es := f.entriesOfKind(KindSessionRelaunched)
	if len(es) != 3 {
		t.Fatalf("three relaunches: %+v", es)
	}
	want := [][2]string{{RelaunchResume, RelaunchExited}, {RelaunchRestart, RelaunchExited}, {RelaunchRestart, RelaunchOwner}}
	for i, e := range es {
		if e.Data["how"] != want[i][0] || e.Data["reason"] != want[i][1] || e.Data["session"] != "m1" || e.Data["role"] != RoleManager || e.Data["ok"] != true ||
			e.FromRole != RoleSystem || e.ToRole != RoleOwner {
			t.Fatalf("entry %d: %+v", i, e)
		}
	}
	// None of them is delivered to an agent.
	for _, role := range []string{RoleManager, RoleWorker} {
		pend, _ := f.st.PendingDelivery("w1", role)
		for _, p := range pend {
			if p.Kind == KindSessionRelaunched || p.Kind == KindSessionStarted {
				t.Fatalf("delivered to the %s: %+v", role, p)
			}
		}
	}
}

// A relaunch that fails is recorded too, with its error.
func TestAFailedResumeIsRecorded(t *testing.T) {
	f := newOrch(t)
	f.kickoff(t)
	f.orch.Reconcile("w1")
	f.agents.resumeErr = errors.New("no conversation")
	f.agents.set("m1", SessionInfo{Exists: true, Exited: true, ChatID: "chat1"})
	f.orch.Reconcile("w1")
	es := f.entriesOfKind(KindSessionRelaunched)
	if len(es) != 1 || es[0].Data["ok"] != false || es[0].Data["error"] != "no conversation" || es[0].Data["how"] != RelaunchResume {
		t.Fatalf("%+v", es)
	}
}

// The owner's chat shows neither kind.
func TestChatViewLeavesOutSessionEntries(t *testing.T) {
	f := newOrch(t)
	f.svc.SessionStarted("w1", "m1", RoleManager, "opus", "high", "claude")
	f.svc.SessionRelaunched("w1", "m1", RoleManager, RelaunchResume, RelaunchExited, nil)
	if es, _ := f.st.ListEntries("w1", 0, 0); len(es) != 2 {
		t.Fatalf("%+v", es)
	}
	if _, err := f.svc.SendMessage("w1", "hello planner"); err != nil {
		t.Fatal(err)
	}
	cv, err := f.svc.Chat("w1")
	if err != nil {
		t.Fatal(err)
	}
	if len(cv.Messages) != 1 || cv.Messages[0].Text != "hello planner" {
		t.Fatalf("only the owner's message is in the chat: %+v", cv.Messages)
	}
}

// A model switch is written as its own entry each time, with who, from what and to what, and
// is never delivered to an agent.
func TestModelChangedIsRecordedForEachSwitch(t *testing.T) {
	f := newOrch(t)
	var changed []string
	f.svc.Changed = func(id string) { changed = append(changed, id) }

	f.svc.ModelChanged("w1", "m1", RoleManager, "opus", "sonnet")
	f.svc.ModelChanged("w1", "m1", RoleManager, "sonnet", "haiku")
	f.svc.ModelChanged("w1", "m1", RoleManager, "", "opus")

	es := f.entriesOfKind(KindModelChanged)
	if len(es) != 3 {
		t.Fatalf("one entry per switch: %+v", es)
	}
	want := []struct{ title, from, to string }{
		{"The planner now runs on sonnet (was opus)", "opus", "sonnet"},
		{"The planner now runs on haiku (was sonnet)", "sonnet", "haiku"},
		{"The planner now runs on opus (was the default)", "", "opus"},
	}
	for i, e := range es {
		if e.Title != want[i].title || e.Data["from"] != want[i].from || e.Data["to"] != want[i].to || e.Data["session"] != "m1" || e.Data["role"] != RoleManager ||
			e.FromRole != RoleSystem || e.ToRole != RoleOwner {
			t.Fatalf("entry %d: %+v", i, e)
		}
	}
	if len(changed) != 3 || changed[0] != "w1" {
		t.Fatalf("the app is told after each write: %v", changed)
	}
	pend, _ := f.st.PendingDelivery("w1", RoleManager)
	for _, p := range pend {
		if p.Kind == KindModelChanged {
			t.Fatalf("delivered to the manager: %+v", p)
		}
	}
}

// A work item that is gone gets no entry and no change event.
func TestModelChangedForAMissingWorkItemWritesNothing(t *testing.T) {
	f := newOrch(t)
	var changed int
	f.svc.Changed = func(string) { changed++ }
	f.svc.ModelChanged("nope", "m1", RoleManager, "opus", "sonnet")
	if es, _ := f.st.EntriesOfKind("nope", KindModelChanged); len(es) != 0 || changed != 0 {
		t.Fatalf("%+v %d", es, changed)
	}
}
