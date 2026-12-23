//go:build integration

package cloud

import (
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// commandEnv has Alice's machine m1 owning work w1, session s1 and todo t1, and Bob's machine m2
// owning work w2. Both machines sync the repo.
func commandEnv(t *testing.T) *testEnv {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	e.bind(bob, "m2", repo)
	e.mustPut(alice, "m1", wire.KindWork, "w1", 1, `{}`)
	e.mustPut(alice, "m1", wire.KindSession, "s1", 1, `{}`)
	e.mustPut(alice, "m1", wire.KindTodo, "t1", 1, `{}`)
	e.mustPut(bob, "m2", wire.KindWork, "w2", 1, `{}`)
	return e
}

func TestSendCommand(t *testing.T) {
	e := commandEnv(t)
	cmd := e.mustSend(bob, message("w1", "k1"))
	if cmd.ID == "" || cmd.Kind != wire.KindWork || cmd.TargetID != "w1" || cmd.Action != wire.ActionWorkMessage ||
		string(cmd.Args) != `{"text":"hello"}` || cmd.Login != "bob" || cmd.Status != wire.StatusPending ||
		!cmd.CreatedAt.Equal(e.clock.Now()) || !cmd.UpdatedAt.Equal(e.clock.Now()) {
		t.Fatalf("command: %+v", cmd)
	}
	var got wire.Command
	e.do(http.MethodGet, "/v1/repos/"+repo+"/commands/"+cmd.ID, carol, nil).ok(t, http.StatusOK, &got)
	if got.ID != cmd.ID || got.Status != wire.StatusPending {
		t.Fatalf("GET command: %+v", got)
	}
	e.do(http.MethodGet, "/v1/repos/acme/other/commands/"+cmd.ID, alice, nil).refused(t, http.StatusNotFound, wire.CodeNotFound)
	e.do(http.MethodGet, "/v1/repos/"+repo+"/commands/nope", alice, nil).refused(t, http.StatusNotFound, wire.CodeNotFound)
}

func TestEveryActionOnItsKind(t *testing.T) {
	e := commandEnv(t)
	for _, c := range []wire.CommandPost{
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkAnswer, Args: json.RawMessage(`{"entry":4,"text":"yes"}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkApprove, Args: json.RawMessage(`{"version":2}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkReject, Args: json.RawMessage(`{"version":2,"reason":"no"}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkMessage, Args: json.RawMessage(`{"text":"hi"}`)},
		{Kind: wire.KindSession, ID: "s1", Action: wire.ActionChatSend, Args: json.RawMessage(`{"text":"hi"}`)},
		{Kind: wire.KindSession, ID: "s1", Action: wire.ActionChatPermission, Args: json.RawMessage(`{"id":"p1","allow":true}`)},
		{Kind: wire.KindTodo, ID: "t1", Action: wire.ActionTodoUpdate, Args: json.RawMessage(`{"done":true}`)},
		{Kind: wire.KindMachine, ID: "m1", Action: wire.ActionWorkCreate, Args: json.RawMessage(`{"kind":"errand","objective":"fix it"}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPause},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkResume, Args: json.RawMessage(`{}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkCancel},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkClose},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkCap, Args: json.RawMessage(`{"usd":5}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkAutonomy, Args: json.RawMessage(`{"level":3}`)},
		{Kind: wire.KindSession, ID: "s1", Action: wire.ActionChatInterrupt},
		{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionClose},
		{Kind: wire.KindMachine, ID: "m1", Action: wire.ActionTodoCreate, Args: json.RawMessage(`{"title":"Buy milk"}`)},
		{Kind: wire.KindTodo, ID: "t1", Action: wire.ActionTodoRun, Args: json.RawMessage(`{"as":"commission"}`)},
		{Kind: wire.KindMachine, ID: "m1", Action: wire.ActionAnalyticsReport, Args: json.RawMessage(`{"view":"quality","period":"month"}`)},
		{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionShip, Args: json.RawMessage(`{"commit":true,"message":"Fix"}`)},
		{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionShipText},
		{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionMerge},
		{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionReopen},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPRReady},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPRMerge},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPRMergeCancel},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPRRetry},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkMend, Args: json.RawMessage(`{"fix":"ci","note":"lint"}`)},
		{Kind: wire.KindMachine, ID: "m1", Action: wire.ActionMendStart, Args: json.RawMessage(`{"pr":7}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionBugFile, Args: json.RawMessage(`{"description":"It breaks"}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionBugStart, Args: json.RawMessage(`{"bug_id":"b1"}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionBugReopen, Args: json.RawMessage(`{"bug_id":"b1"}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionBugDeployed, Args: json.RawMessage(`{"bug_id":"b1"}`)},
		{Kind: wire.KindMachine, ID: "m1", Action: wire.ActionWorkCompare, Args: json.RawMessage(`{"objective":"fix it","branch":"main"}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPieceRoute, Args: json.RawMessage(`{"piece":"p1","model":"opus","effort":"high"}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPieceRetry, Args: json.RawMessage(`{"piece":"p1"}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPieceSkip, Args: json.RawMessage(`{"piece":"p1"}`)},
		{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkRestart, Args: json.RawMessage(`{"role":"worker","piece":"p1"}`)},
		{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionForget},
		{Kind: wire.KindMachine, ID: "m1", Action: wire.ActionMachineOptions, Args: json.RawMessage(`{"repo":"acme/app"}`)},
	} {
		c.IdemKey = c.Action
		if cmd := e.mustSend(alice, c); cmd.TargetID != c.ID {
			t.Errorf("%s: %+v", c.Action, cmd)
		}
	}
}

func TestBadCommandsAre400(t *testing.T) {
	e := commandEnv(t)
	for name, c := range map[string]wire.CommandPost{
		"unknown action":   {Kind: wire.KindWork, ID: "w1", Action: "work.delete"},
		"wrong kind":       {Kind: wire.KindWork, ID: "w1", Action: wire.ActionChatSend, Args: json.RawMessage(`{"text":"hi"}`)},
		"record kind only": {Kind: wire.KindMemory, ID: "x", Action: wire.ActionWorkMessage, Args: json.RawMessage(`{"text":"hi"}`)},
		"missing args":     {Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkMessage},
		"unknown arg":      {Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkMessage, Args: json.RawMessage(`{"text":"hi","to":"x"}`)},
		"no idem key":      {Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkMessage, Args: json.RawMessage(`{"text":"hi"}`)},
		"args on pause":    {Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPause, Args: json.RawMessage(`{"now":true}`)},
		"no cap":           {Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkCap, Args: json.RawMessage(`{"usd":0}`)},
		"level too high":   {Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkAutonomy, Args: json.RawMessage(`{"level":10}`)},
		"stop on work":     {Kind: wire.KindWork, ID: "w1", Action: wire.ActionChatInterrupt},
		"todo no title":    {Kind: wire.KindMachine, ID: "m1", Action: wire.ActionTodoCreate, Args: json.RawMessage(`{"notes":"x"}`)},
		"run as what":      {Kind: wire.KindTodo, ID: "t1", Action: wire.ActionTodoRun, Args: json.RawMessage(`{"as":"job"}`)},
		"unknown view":     {Kind: wire.KindMachine, ID: "m1", Action: wire.ActionAnalyticsReport, Args: json.RawMessage(`{"view":"x","period":"day"}`)},
		"ship nothing":     {Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionShip, Args: json.RawMessage(`{"message":"m"}`)},
		"mend no pr":       {Kind: wire.KindMachine, ID: "m1", Action: wire.ActionMendStart, Args: json.RawMessage(`{"fix":"ci"}`)},
		"bug no id":        {Kind: wire.KindWork, ID: "w1", Action: wire.ActionBugStart, Args: json.RawMessage(`{}`)},
		"commission tool":  {Kind: wire.KindMachine, ID: "m1", Action: wire.ActionWorkCreate, Args: json.RawMessage(`{"kind":"commission","objective":"x","tool":"grok"}`)},
		"route no model":   {Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPieceRoute, Args: json.RawMessage(`{"piece":"p1"}`)},
		"skip no piece":    {Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPieceSkip, Args: json.RawMessage(`{}`)},
		"restart master piece": {Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkRestart,
			Args: json.RawMessage(`{"role":"manager","piece":"p1"}`)},
		"dial too high":    {Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkAutonomy, Args: json.RawMessage(`{"level":3,"dials":{"discovery":6}}`)},
		"forget with args": {Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionForget, Args: json.RawMessage(`{"now":true}`)},
		"options bad repo": {Kind: wire.KindMachine, ID: "m1", Action: wire.ActionMachineOptions, Args: json.RawMessage(`{"repo":"app"}`)},
	} {
		t.Run(name, func(t *testing.T) {
			if name != "no idem key" {
				c.IdemKey = "k"
			}
			e.send(alice, c).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
		})
	}
}

func TestMissingTargetIs404(t *testing.T) {
	e := commandEnv(t)
	e.send(alice, message("nope", "k1")).refused(t, http.StatusNotFound, wire.CodeNotFound)
	// The id names a record of another kind.
	e.send(alice, wire.CommandPost{Kind: wire.KindTodo, ID: "w1", Action: wire.ActionTodoUpdate,
		Args: json.RawMessage(`{"done":true}`), IdemKey: "k2"}).refused(t, http.StatusNotFound, wire.CodeNotFound)
	// A deleted record takes no commands.
	e.do(http.MethodPut, recordPath(repo, wire.KindWork, "w1"), alice, wire.RecordPut{MachineID: "m1", Version: 2, Deleted: true}).
		ok(t, http.StatusOK, nil)
	e.send(alice, message("w1", "k3")).refused(t, http.StatusNotFound, wire.CodeNotFound)
}

// A closed errand's session stays published, read-only, so it still takes commands: Reopen reaches
// the Mac that owns it.
func TestReopenReachesAClosedSession(t *testing.T) {
	e := commandEnv(t)
	e.mustPut(alice, "m1", wire.KindSession, "s1", 2, `{"title":"Fix the login","closed":true}`)
	owner := e.openFeed(alice, "machine_id=m1", "")
	cmd := e.mustSend(bob, wire.CommandPost{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionReopen, IdemKey: "r1"})
	if got := owner.nextCommand(wire.EventCommand); got.ID != cmd.ID || got.Action != wire.ActionSessionReopen || got.TargetID != "s1" {
		t.Fatalf("owner got %+v", got)
	}
}

// Forget, like Reopen, reaches the Mac that owns a closed errand's session.
func TestForgetReachesAClosedSession(t *testing.T) {
	e := commandEnv(t)
	e.mustPut(alice, "m1", wire.KindSession, "s1", 2, `{"title":"Fix the login","closed":true}`)
	owner := e.openFeed(alice, "machine_id=m1", "")
	cmd := e.mustSend(bob, wire.CommandPost{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionForget, IdemKey: "f1"})
	if got := owner.nextCommand(wire.EventCommand); got.ID != cmd.ID || got.Action != wire.ActionSessionForget || got.TargetID != "s1" {
		t.Fatalf("owner got %+v", got)
	}
}

// Only the commission's owner skips a piece, as on the Mac: Bob, who has push access too, is
// refused a skip of Alice's w1 but may still route and retry its pieces, and skips his own w2.
func TestSkipIsTheOwnersOnly(t *testing.T) {
	e := commandEnv(t)
	piece := json.RawMessage(`{"piece":"p1"}`)
	send := func(token, workID, action, idem string, args json.RawMessage) response {
		return e.send(token, wire.CommandPost{Kind: wire.KindWork, ID: workID, Action: action, Args: args, IdemKey: idem})
	}
	send(bob, "w1", wire.ActionWorkPieceSkip, "s1", piece).refused(t, http.StatusForbidden, wire.CodeOwnerOnly)
	for _, c := range []struct {
		token, work, action string
		args                json.RawMessage
	}{
		{alice, "w1", wire.ActionWorkPieceSkip, piece},
		{bob, "w2", wire.ActionWorkPieceSkip, piece},
		{bob, "w1", wire.ActionWorkPieceRoute, json.RawMessage(`{"piece":"p1","model":"opus"}`)},
		{bob, "w1", wire.ActionWorkPieceRetry, piece},
	} {
		var cmd wire.Command
		send(c.token, c.work, c.action, "ok-"+c.action, c.args).ok(t, http.StatusCreated, &cmd)
		if cmd.Action != c.action || cmd.TargetID != c.work {
			t.Errorf("%s on %s: %+v", c.action, c.work, cmd)
		}
	}
	send(alice, "w2", wire.ActionWorkPieceSkip, "s2", piece).refused(t, http.StatusForbidden, wire.CodeOwnerOnly)
}

// A record whose machine is no longer bound has no owner to skip its pieces: even the account that
// bound the machine is refused.
func TestSkipOfARecordWithoutItsMachineIs403(t *testing.T) {
	e := commandEnv(t)
	if _, err := e.srv.store.db.Exec(`DELETE FROM machines WHERE machine_id = ?`, "m1"); err != nil {
		t.Fatal(err)
	}
	e.send(alice, wire.CommandPost{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkPieceSkip,
		Args: json.RawMessage(`{"piece":"p1"}`), IdemKey: "s1"}).refused(t, http.StatusForbidden, wire.CodeOwnerOnly)
}

// An analytics.report, like every machine command, goes only to one of the sender's own machines.
func TestAnalyticsReportGoesOnlyToYourOwnMachine(t *testing.T) {
	e := commandEnv(t)
	args := json.RawMessage(`{"view":"overview","period":"month"}`)
	e.send(bob, wire.CommandPost{Kind: wire.KindMachine, ID: "m1", Action: wire.ActionAnalyticsReport, Args: args, IdemKey: "a1"}).
		refused(t, http.StatusForbidden, wire.CodeMachine)
	if cmd := e.mustSend(bob, wire.CommandPost{Kind: wire.KindMachine, ID: "m2", Action: wire.ActionAnalyticsReport, Args: args,
		IdemKey: "a2"}); cmd.TargetID != "m2" {
		t.Fatalf("command %+v", cmd)
	}
}

func TestSameIdemKeyReturnsTheSameCommand(t *testing.T) {
	e := commandEnv(t)
	first := e.mustSend(bob, message("w1", "k1"))
	e.clock.Add(time.Second)
	var again wire.Command
	e.send(bob, message("w1", "k1")).ok(t, http.StatusOK, &again)
	if again.ID != first.ID || !again.CreatedAt.Equal(first.CreatedAt) {
		t.Fatalf("repeat: %+v, want %+v", again, first)
	}
	// Another sender's key is its own.
	if other := e.mustSend(alice, message("w1", "k1")); other.ID == first.ID {
		t.Fatal("another account's command with the same key returned bob's")
	}
	// The repeat is answered even after its target is gone.
	e.do(http.MethodPut, recordPath(repo, wire.KindWork, "w1"), alice, wire.RecordPut{MachineID: "m1", Version: 2, Deleted: true}).
		ok(t, http.StatusOK, nil)
	e.send(bob, message("w1", "k1")).ok(t, http.StatusOK, &again)
	if again.ID != first.ID {
		t.Fatalf("repeat after the target went: %+v", again)
	}
}

func TestWorkCreateGoesOnlyToYourOwnMachine(t *testing.T) {
	e := commandEnv(t)
	e.bind(alice, "m1-other", "acme/other")
	create := func(machineID, idem string) wire.CommandPost {
		return wire.CommandPost{Kind: wire.KindMachine, ID: machineID, Action: wire.ActionWorkCreate,
			Args: json.RawMessage(`{"kind":"commission","objective":"ship it"}`), IdemKey: idem}
	}
	e.send(alice, create("m2", "k1")).refused(t, http.StatusForbidden, wire.CodeMachine)
	e.send(alice, create("nobody", "k2")).refused(t, http.StatusForbidden, wire.CodeMachine)
	e.send(alice, create("m1-other", "k3")).refused(t, http.StatusForbidden, wire.CodeMachine) // does not sync acme/app
	if cmd := e.mustSend(alice, create("m1", "k4")); cmd.Kind != wire.KindMachine || cmd.TargetID != "m1" {
		t.Fatalf("work.create: %+v", cmd)
	}
}

func TestCommandResult(t *testing.T) {
	e := commandEnv(t)
	cmd := e.mustSend(bob, message("w1", "k1"))
	// Only the account of the machine that owns w1 answers.
	e.result(bob, cmd.ID, wire.CommandResult{Status: wire.StatusDone}).refused(t, http.StatusForbidden, wire.CodeMachine)
	e.result(alice, cmd.ID, wire.CommandResult{Status: "maybe"}).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	e.result(alice, "nope", wire.CommandResult{Status: wire.StatusDone}).refused(t, http.StatusNotFound, wire.CodeNotFound)

	e.clock.Add(time.Minute)
	var done wire.Command
	e.result(alice, cmd.ID, wire.CommandResult{Status: wire.StatusRejected, Message: "question #4 is already answered"}).
		ok(t, http.StatusOK, &done)
	if done.Status != wire.StatusRejected || done.Message != "question #4 is already answered" ||
		!done.UpdatedAt.Equal(e.clock.Now()) || !done.CreatedAt.Equal(cmd.CreatedAt) {
		t.Fatalf("result: %+v", done)
	}
	e.result(alice, cmd.ID, wire.CommandResult{Status: wire.StatusDone}).refused(t, http.StatusConflict, wire.CodeAnswered)
	var got wire.Command
	e.do(http.MethodGet, "/v1/repos/"+repo+"/commands/"+cmd.ID, bob, nil).ok(t, http.StatusOK, &got)
	if got.Status != wire.StatusRejected {
		t.Fatalf("a second result changed the first: %+v", got)
	}
}

func TestWorkCreateResultNamesTheWork(t *testing.T) {
	e := commandEnv(t)
	cmd := e.mustSend(alice, wire.CommandPost{Kind: wire.KindMachine, ID: "m1", Action: wire.ActionWorkCreate,
		Args: json.RawMessage(`{"kind":"errand","objective":"fix it"}`), IdemKey: "k"})
	var done wire.Command
	e.result(alice, cmd.ID, wire.CommandResult{Status: wire.StatusDone, WorkID: "w9"}).ok(t, http.StatusOK, &done)
	if done.WorkID != "w9" {
		t.Fatalf("result: %+v", done)
	}
}
