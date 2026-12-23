//go:build integration

package daemon

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

func TestCloudRouteOfEachAction(t *testing.T) {
	r := cloudsync.Repo{Name: "app", Slug: "acme/app"}
	for _, c := range []struct {
		action, kind, args, path, body string
	}{
		{wire.ActionWorkAnswer, wire.KindWork, `{"entry":3,"you_decide":true}`, "/v1/work/T/answer", `{"entry":3,"you_decide":true}`},
		{wire.ActionWorkApprove, wire.KindWork, `{"version":2}`, "/v1/work/T/approve", `{"version":2}`},
		{wire.ActionWorkReject, wire.KindWork, `{"version":2,"reason":"no"}`, "/v1/work/T/reject", `{"version":2,"reason":"no"}`},
		{wire.ActionWorkMessage, wire.KindWork, `{"text":"hi"}`, "/v1/work/T/message", `{"text":"hi"}`},
		{wire.ActionWorkPause, wire.KindWork, `{}`, "/v1/work/T/pause", `{}`},
		{wire.ActionWorkResume, wire.KindWork, ``, "/v1/work/T/resume", `{}`},
		{wire.ActionWorkCancel, wire.KindWork, `{}`, "/v1/work/T/cancel", `{}`},
		{wire.ActionWorkClose, wire.KindWork, `{}`, "/v1/work/T/close", `{}`},
		{wire.ActionWorkCap, wire.KindWork, `{"usd":7.5}`, "/v1/work/T/cap", `{"usd":7.5}`},
		{wire.ActionWorkAutonomy, wire.KindWork, `{"level":7}`, "/v1/work/T/autonomy", `{"level":7}`},
		{wire.ActionWorkAutonomy, wire.KindWork, `{"level":0,"dials":{"discovery":2,"supervision":5}}`, "/v1/work/T/autonomy",
			`{"level":0,"dials":{"discovery":2,"requirements":0,"planner_freedom":0,"plan_detail":0,"supervision":5,"consult_rights":0,"code_review":0,"test_level":0}}`},
		{wire.ActionWorkPieceRoute, wire.KindWork, `{"piece":"p1","model":"opus","effort":"high"}`, "/v1/work/T/pieces/p1/route", `{"model":"opus","effort":"high"}`},
		{wire.ActionWorkPieceRoute, wire.KindWork, `{"piece":"api/v 2","model":"opus"}`, "/v1/work/T/pieces/api%2Fv%202/route", `{"model":"opus"}`},
		{wire.ActionWorkPieceRetry, wire.KindWork, `{"piece":"p1"}`, "/v1/work/T/pieces/p1/retry", `{}`},
		{wire.ActionWorkPieceSkip, wire.KindWork, `{"piece":"p1"}`, "/v1/work/T/pieces/p1/skip", `{"confirm":true}`},
		{wire.ActionWorkRestart, wire.KindWork, `{"role":"manager"}`, "/v1/work/T/restart", `{"role":"manager"}`},
		{wire.ActionWorkRestart, wire.KindWork, `{"role":"worker","piece":"p1"}`, "/v1/work/T/restart", `{"role":"worker","piece":"p1"}`},
		{wire.ActionChatSend, wire.KindSession, `{"text":"hi"}`, "/v1/sessions/T/chat/send", `{"text":"hi"}`},
		{wire.ActionChatPermission, wire.KindSession, `{"id":"p1","allow":true}`, "/v1/sessions/T/chat/permission", `{"id":"p1","allow":true}`},
		{wire.ActionChatInterrupt, wire.KindSession, `{}`, "/v1/sessions/T/chat/interrupt", `{}`},
		{wire.ActionSessionClose, wire.KindSession, `{}`, "/v1/sessions/T/close", `{}`},
		{wire.ActionTodoUpdate, wire.KindTodo, `{"notes":"n"}`, "/v1/todos/T", `{"notes":"n","prompt":""}`},
		{wire.ActionTodoUpdate, wire.KindTodo, `{"done":true}`, "/v1/todos/T", `{"done":true}`},
		{wire.ActionTodoCreate, wire.KindMachine, `{"title":"t","notes":"n"}`, "/v1/todos", `"repo":"app","title":"t","notes":"n"`},
		{wire.ActionTodoRun, wire.KindTodo, `{"as":"errand"}`, "/v1/todos/T/run", `{}`},
		{wire.ActionWorkCreate, wire.KindMachine, `{"kind":"commission","objective":"o","title":"t"}`, "/v1/work", `"client_key":"cloud:C"`},
		{wire.ActionWorkCreate, wire.KindMachine, `{"kind":"errand","objective":"o"}`, "/v1/sessions", `"prompt":"o"`},
		{wire.ActionSessionShip, wire.KindSession, `{"commit":true,"message":"m","push":true,"open_pr":true,"title":"t","body":"b","draft":true}`,
			"/v1/sessions/T/ship", `{"commit":true,"message":"m","push":true,"open_pr":true,"title":"t","body":"b","base":"","draft":true}`},
		{wire.ActionSessionShip, wire.KindSession, `{"commit":true,"message":"m"}`, "/v1/sessions/T/ship",
			`{"commit":true,"message":"m","push":false,"open_pr":false,"title":"","body":"","base":""}`},
		{wire.ActionSessionMerge, wire.KindSession, `{}`, "/v1/sessions/T/merge", `{}`},
		{wire.ActionSessionReopen, wire.KindSession, `{}`, "/v1/history/T/reopen", `{}`},
		{wire.ActionWorkPRReady, wire.KindWork, `{}`, "/v1/work/T/pr/ready", `{}`},
		{wire.ActionWorkPRMerge, wire.KindWork, `{}`, "/v1/work/T/pr/merge", `{}`},
		{wire.ActionWorkPRMergeCancel, wire.KindWork, `{}`, "/v1/work/T/pr/merge/cancel", `{}`},
		{wire.ActionWorkPRRetry, wire.KindWork, `{}`, "/v1/work/T/pr/retry", `{}`},
		{wire.ActionWorkMend, wire.KindWork, `{"fix":"ci","note":"lint"}`, "/v1/work/T/mend", `{"fix":"ci","note":"lint"}`},
		{wire.ActionWorkMend, wire.KindWork, `{"model":"sonnet"}`, "/v1/work/T/mend", `{"model":"sonnet"}`},
		{wire.ActionMendStart, wire.KindMachine, `{"pr":12,"fix":"comments","note":"n"}`, "/v1/mend", `{"repo":"app","pr":12,"fix":"comments","note":"n"}`},
		{wire.ActionMendStart, wire.KindMachine, `{"pr":12,"model":"sonnet"}`, "/v1/mend", `{"repo":"app","pr":12,"model":"sonnet"}`},
		{wire.ActionBugFile, wire.KindWork, `{"description":"Totals are off"}`, "/v1/work/T/bugs", `{"description":"Totals are off"}`},
	} {
		call, err := cloudLocal{}.cloudRoute(r, wire.Command{ID: "C", Kind: c.kind, TargetID: "T", Action: c.action, Args: json.RawMessage(c.args)})
		raw, _ := json.Marshal(call.body)
		if err != nil || call.path != c.path || !strings.Contains(string(raw), c.body) || call.linkTodo != "" {
			t.Errorf("%s %s: %+v %s %v", c.action, c.args, call, raw, err)
		}
		if (c.action == wire.ActionWorkCreate || c.action == wire.ActionTodoCreate || c.action == wire.ActionMendStart) &&
			!strings.Contains(string(raw), `"repo":"app"`) {
			t.Errorf("%s does not go to the local repo: %s", c.action, raw)
		}
	}
	if _, err := (cloudLocal{}).cloudRoute(r, wire.Command{Action: "work.delete"}); err == nil {
		t.Error("an unknown action has a route")
	}
	for action, args := range map[string]string{wire.ActionWorkCap: `{"usd":"lots"}`, wire.ActionSessionShip: `{"commit":1}`,
		wire.ActionWorkMend: `{"fix":2}`, wire.ActionMendStart: `{"pr":"x"}`, wire.ActionBugFile: `{"description":2}`,
		wire.ActionWorkAutonomy: `{"dials":{"discovery":"x"}}`, wire.ActionWorkPieceRoute: `{"piece":3}`, wire.ActionWorkPieceRetry: `{"piece":[]}`,
		wire.ActionWorkPieceSkip: `{"piece":true}`, wire.ActionWorkRestart: `{"role":1}`, wire.ActionWorkCreate: `{"kind":"errand","tool":2}`} {
		if _, err := (cloudLocal{}).cloudRoute(r, wire.Command{Action: action, Args: json.RawMessage(args)}); err == nil {
			t.Errorf("arguments of %s that do not decode have a route", action)
		}
	}
}

// A work.create of an errand takes the choices of the Mac's new-errand wizard; with no branch it
// works on a new one.
func TestCloudErrandTakesTheWizardsChoices(t *testing.T) {
	r := cloudsync.Repo{Name: "app", Slug: "acme/app"}
	for _, c := range []struct {
		args string
		want sessions.CreateRequest
	}{
		{`{"kind":"errand","objective":"o"}`, sessions.CreateRequest{Repo: "app", Prompt: "o", NewBranch: true}},
		{`{"kind":"errand","objective":"o","title":"t","tool":"grok","model":"grok-4","effort":"high","branch":"feat","mode":"chat"}`,
			sessions.CreateRequest{Repo: "app", Name: "t", Prompt: "o", Tool: "grok", Model: "grok-4", Effort: "high", Branch: "feat", Mode: "chat"}},
		{`{"kind":"errand","objective":"o","tool":"auto","branch":"fix/totals","new_branch":true,"mode":"terminal"}`,
			sessions.CreateRequest{Repo: "app", Prompt: "o", Tool: "auto", Branch: "fix/totals", NewBranch: true, Mode: "terminal"}},
	} {
		call, err := cloudLocal{}.cloudRoute(r, wire.Command{ID: "C", Kind: wire.KindMachine, Action: wire.ActionWorkCreate, Args: json.RawMessage(c.args)})
		if err != nil || call.path != "/v1/sessions" || !reflect.DeepEqual(call.body, c.want) {
			t.Errorf("%s: %s %+v %v", c.args, call.path, call.body, err)
		}
	}
}

// cloudRun runs a command of the action on the target through the daemon's own routes, as a
// teammate's command reaches this Mac, and returns what Run returned.
func cloudRun(h *harness, repo, kind, target, action, args string) (string, error) {
	h.t.Helper()
	return cloudLocal{s: h.srv}.Run(cloudsync.Repo{Name: repo, Slug: "acme/app"},
		wire.Command{ID: id.New(), Kind: kind, TargetID: target, Action: action, Args: json.RawMessage(args)})
}

func getWork(t *testing.T, h *harness, workID string) store.Work {
	t.Helper()
	wk, err := h.srv.store.GetWork(workID)
	if err != nil {
		t.Fatal(err)
	}
	return wk
}

func TestCloudCommandsControlACommission(t *testing.T) {
	w := newWorkHarness(t)
	wid := w.createWork().Work.ID
	run := func(action, args string) error {
		t.Helper()
		_, err := cloudRun(w.harness, w.repo, wire.KindWork, wid, action, args)
		return err
	}
	for _, step := range []struct {
		action, args string
		ok           func(store.Work) bool
	}{
		{wire.ActionWorkPause, `{}`, func(wk store.Work) bool { return wk.Paused }},
		{wire.ActionWorkResume, `{}`, func(wk store.Work) bool { return !wk.Paused }},
		{wire.ActionWorkCap, `{"usd":7.5}`, func(wk store.Work) bool { return wk.CostCapMicros == 7_500_000 }},
		{wire.ActionWorkAutonomy, `{"level":7}`, func(wk store.Work) bool { return wk.Autonomy == 7 }},
		{wire.ActionWorkClose, `{}`, func(wk store.Work) bool { return wk.Closed }},
	} {
		if err := run(step.action, step.args); err != nil {
			t.Fatalf("%s: %v", step.action, err)
		}
		if wk := getWork(t, w.harness, wid); !step.ok(wk) {
			t.Fatalf("after %s the commission is %+v", step.action, wk)
		}
	}

	// A closed commission refuses (the route's 409): the command is rejected, not failed.
	if err := run(wire.ActionWorkPause, `{}`); !cloudsync.IsRejected(err) || !strings.Contains(err.Error(), "closed") {
		t.Errorf("pausing a closed commission: %v", err)
	}

	cancelled := w.createWork().Work.ID
	if _, err := cloudRun(w.harness, w.repo, wire.KindWork, cancelled, wire.ActionWorkCancel, `{}`); err != nil {
		t.Fatal(err)
	}
	if wk := getWork(t, w.harness, cancelled); !wk.Closed {
		t.Errorf("a cancelled commission: %+v", wk)
	}

	// A commission that is not here is a failure.
	if _, err := cloudRun(w.harness, w.repo, wire.KindWork, "nope", wire.ActionWorkPause, `{}`); err == nil || cloudsync.IsRejected(err) {
		t.Errorf("pausing a missing commission: %v", err)
	}
}

func TestCloudCommandsStopAndCloseASession(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	row := h.newChat("hello")
	waitFor(t, "the chat's first answer", func() bool { return len(h.chatSnapshot(row.ID).Messages) == 2 })

	if _, err := cloudRun(h, "app", wire.KindSession, row.ID, wire.ActionChatInterrupt, `{}`); err != nil {
		t.Fatalf("chat.interrupt: %v", err)
	}
	if _, err := cloudRun(h, "app", wire.KindSession, row.ID, wire.ActionSessionClose, `{}`); err != nil {
		t.Fatalf("session.close: %v", err)
	}
	if sess, err := h.srv.store.GetSession(row.ID); err != nil || !sess.Closed {
		t.Fatalf("the closed session: %+v %v", sess, err)
	}
	// Closed, it has no chat to stop: a failure, not a refusal.
	if _, err := cloudRun(h, "app", wire.KindSession, row.ID, wire.ActionChatInterrupt, `{}`); err == nil || cloudsync.IsRejected(err) {
		t.Errorf("chat.interrupt on a closed session: %v", err)
	}
}

func TestCloudTodoCreateAndRunAsAnErrand(t *testing.T) {
	h := newHarness(t)
	machine := "this-mac"
	if made, err := cloudRun(h, "app", wire.KindMachine, machine, wire.ActionTodoCreate, `{"title":"Write the docs","notes":"the cloud page"}`); err != nil || made != "" {
		t.Fatalf("todo.create: %q %v", made, err)
	}
	todos, err := h.srv.store.ListTodos("app")
	if err != nil || len(todos) != 1 || todos[0].Title != "Write the docs" || todos[0].Notes != "the cloud page" {
		t.Fatalf("the repo's todos: %+v %v", todos, err)
	}

	// A to-do with no repo runs without one, as the Mac's "Run as errand" runs it.
	if err := h.srv.store.SaveTodo(store.Todo{ID: "loose", Title: "Ship the thing", Notes: "carefully"}); err != nil {
		t.Fatal(err)
	}
	session, err := cloudRun(h, "app", wire.KindTodo, "loose", wire.ActionTodoRun, `{"as":"errand"}`)
	if err != nil || session == "" {
		t.Fatalf("todo.run as an errand: %q %v", session, err)
	}
	td, _, _ := h.srv.findTodo("loose")
	sess, err := h.srv.store.GetSession(session)
	if err != nil || td.SessionID != session || !strings.Contains(sess.Prompt, "carefully") {
		t.Errorf("the errand %+v (%v) and its to-do %+v", sess, err, td)
	}
	if _, err := cloudRun(h, "app", wire.KindTodo, "ghost", wire.ActionTodoRun, `{"as":"errand"}`); err == nil || cloudsync.IsRejected(err) {
		t.Errorf("running a missing to-do: %v", err)
	}
}

func TestCloudTodoUpdateOfTheNotesDropsTheOldPrompt(t *testing.T) {
	h := newHarness(t)
	if err := h.srv.store.SaveTodo(store.Todo{ID: "t1", Repo: "app", Title: "Ship it", Notes: "old notes", Prompt: "the old prompt"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cloudRun(h, "app", wire.KindTodo, "t1", wire.ActionTodoUpdate, `{"done":false}`); err != nil {
		t.Fatalf("todo.update of done: %v", err)
	}
	if td, _, _ := h.srv.findTodo("t1"); td.Prompt != "the old prompt" {
		t.Errorf("an update without notes changed the prompt: %+v", td)
	}
	if _, err := cloudRun(h, "app", wire.KindTodo, "t1", wire.ActionTodoUpdate, `{"notes":"new notes"}`); err != nil {
		t.Fatalf("todo.update of the notes: %v", err)
	}
	td, _, _ := h.srv.findTodo("t1")
	if td.Prompt != "" || td.Notes != "new notes" || td.Title != "Ship it" {
		t.Errorf("the to-do after new notes: %+v", td)
	}
	if got := todoPrompt(td); !strings.Contains(got, "new notes") || strings.Contains(got, "old prompt") {
		t.Errorf("Run would send %q", got)
	}
}

func TestCloudTodoRunAsACommission(t *testing.T) {
	w := newWorkHarness(t)
	td := store.Todo{ID: "t1", Repo: w.repo, Title: "Speed up search", Notes: "p95 under 200ms", IssueNumber: 4, IssueURL: "https://github.com/acme/app/issues/4"}
	if err := w.srv.store.SaveTodo(td); err != nil {
		t.Fatal(err)
	}
	cmd := wire.Command{ID: id.New(), Kind: wire.KindTodo, TargetID: "t1", Action: wire.ActionTodoRun, Args: json.RawMessage(`{"as":"commission"}`)}
	l, r := cloudLocal{s: w.srv}, cloudsync.Repo{Name: w.repo, Slug: "acme/app"}
	made, err := l.Run(r, cmd)
	if err != nil || made == "" {
		t.Fatalf("todo.run as a commission: %q %v", made, err)
	}
	wk := getWork(t, w.harness, made)
	if wk.Title != "Speed up search" || wk.Objective != todoPrompt(td) || !strings.Contains(wk.Objective, "GitHub issue #4") {
		t.Errorf("the commission %+v", wk)
	}
	if linked, _, _ := w.srv.findTodo("t1"); linked.WorkID != made {
		t.Errorf("the to-do is linked to %q, want %q", linked.WorkID, made)
	}

	// The same command run again gets the same commission back.
	before, _ := w.srv.store.ListWork(true)
	again, err := l.Run(r, cmd)
	after, _ := w.srv.store.ListWork(true)
	if err != nil || again != made || len(after) != len(before) {
		t.Errorf("the command run again: %q %v, %d commissions then %d", again, err, len(before), len(after))
	}
}

// Planning a to-do that is not here fails, and makes no commission.
func TestCloudTodoRunAsACommissionOfAMissingTodo(t *testing.T) {
	w := newWorkHarness(t)
	before, _ := w.srv.store.ListWork(true)
	made, err := cloudRun(w.harness, w.repo, wire.KindTodo, "ghost", wire.ActionTodoRun, `{"as":"commission"}`)
	after, _ := w.srv.store.ListWork(true)
	if err == nil || cloudsync.IsRejected(err) || made != "" || len(after) != len(before) {
		t.Errorf("planning a missing to-do: %q %v, %d commissions then %d", made, err, len(before), len(after))
	}
}

// The commission is made even when the to-do cannot be linked to it: the command is done.
func TestCloudTodoRunAsACommissionWhoseLinkFails(t *testing.T) {
	w := newWorkHarness(t)
	if err := w.srv.store.SaveTodo(store.Todo{ID: "t1", Repo: w.repo, Title: "Speed up search"}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.srv.store.(*store.Store).DB.Exec(`CREATE TRIGGER refuse_link BEFORE UPDATE OF work_id ON todos BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	made, err := cloudRun(w.harness, w.repo, wire.KindTodo, "t1", wire.ActionTodoRun, `{"as":"commission"}`)
	if err != nil || made == "" {
		t.Fatalf("todo.run as a commission: %q %v", made, err)
	}
	if wk := getWork(t, w.harness, made); wk.Title != "Speed up search" {
		t.Errorf("the commission %+v", wk)
	}
	if td, _, _ := w.srv.findTodo("t1"); td.WorkID != "" {
		t.Errorf("the to-do was linked through the refusing store: %+v", td)
	}
}

// work.create returns the commission's id, which its route's reply holds under work.
func TestCloudWorkCreateReturnsTheCommission(t *testing.T) {
	w := newWorkHarness(t)
	made, err := cloudRun(w.harness, w.repo, wire.KindMachine, "this-mac", wire.ActionWorkCreate, `{"kind":"commission","objective":"Make it fast","title":"Fast"}`)
	if err != nil || made == "" {
		t.Fatalf("work.create: %q %v", made, err)
	}
	if wk := getWork(t, w.harness, made); wk.Title != "Fast" {
		t.Errorf("the commission %+v", wk)
	}
}

// A teammate's command reaches the commission's Mac through the cloud and takes effect there; a
// closed commission stays published, marked closed, and refuses one.
func TestCloudTeammateControlsACommission(t *testing.T) {
	w := newCloudWorld(t)
	a := w.newCloudDaemon("alice")
	open, _ := a.seedQuestion("app")
	closed, _ := a.seedQuestion("app")
	if _, err := a.srv.store.UpdateWork(closed.ID, func(x *store.Work) error { x.Closed = true; return nil }); err != nil {
		t.Fatal(err)
	}
	b := w.newCloudDaemon("bob")
	waitFor(t, "alice's closed commission on bob's daemon, marked closed", func() bool {
		for _, r := range b.records("acme/app", wire.KindWork) {
			var body cloudsync.WorkBody
			if r.ID == closed.ID && json.Unmarshal(r.Body, &body) == nil {
				return body.Status == cloudsync.StatusClosed
			}
		}
		return false
	})

	budget := CloudCommandRequest{Repo: "acme/app", CommandPost: wire.CommandPost{Kind: wire.KindWork, ID: open.ID, Action: wire.ActionWorkCap,
		Args: json.RawMessage(`{"usd":12}`)}}
	if cmd := b.command(budget); cmd.Status != wire.StatusDone || cmd.Login != "bob" {
		t.Fatalf("work.cap: %+v", cmd)
	}
	if wk := getWork(t, a.harness, open.ID); wk.CostCapMicros != 12_000_000 {
		t.Errorf("alice's commission after bob's work.cap: %+v", wk)
	}

	pause := CloudCommandRequest{Repo: "acme/app", CommandPost: wire.CommandPost{Kind: wire.KindWork, ID: closed.ID, Action: wire.ActionWorkPause}}
	if cmd := b.command(pause); cmd.Status != wire.StatusRejected {
		t.Errorf("work.pause on a closed commission: %+v", cmd)
	}
}

// The pull request commands take the paths the Mac's buttons take, each refused (409) when the Mac
// would not offer it.
func TestCloudPullRequestCommandsOfACommission(t *testing.T) {
	h := newPRHarness(t)
	run := func(action, args string) error {
		t.Helper()
		_, err := cloudRun(h.harness, h.repo, wire.KindWork, h.work, action, args)
		return err
	}
	if err := run(wire.ActionWorkPRMerge, `{}`); !cloudsync.IsRejected(err) {
		t.Errorf("merging a draft: %v", err)
	}
	if err := run(wire.ActionWorkPRRetry, `{}`); !cloudsync.IsRejected(err) {
		t.Errorf("retrying a pull request that is open: %v", err)
	}

	if err := run(wire.ActionWorkMend, `{"fix":"ci","note":"only the lint job"}`); err != nil {
		t.Fatalf("work.mend: %v", err)
	}
	waitFor(t, "the Mend run is launched", func() bool { return h.launched("only the lint job") >= 1 })
	if runs := h.mendRuns(); len(runs) != 1 {
		t.Errorf("Mend runs %+v", runs)
	}
	if err := run(wire.ActionWorkMend, `{}`); !cloudsync.IsRejected(err) {
		t.Errorf("a second Mend run while one is open: %v", err)
	}

	h.setPR(fakePR{State: "OPEN", SHA: "aaa111", CI: "pending"})
	if err := run(wire.ActionWorkPRReady, `{}`); err != nil || h.phase() != work.PhaseInReview {
		t.Fatalf("work.pr.ready: %v, phase %s", err, h.phase())
	}
	if err := run(wire.ActionWorkPRReady, `{}`); !cloudsync.IsRejected(err) {
		t.Errorf("marking ready twice: %v", err)
	}
	h.setPR(fakePR{State: "OPEN", SHA: "aaa111", CI: "passing", MergeState: "BLOCKED"})
	if err := run(wire.ActionWorkPRMerge, `{}`); err != nil || h.pr().Merge == nil {
		t.Fatalf("work.pr.merge: %v, merge %+v", err, h.pr().Merge)
	}
	if err := run(wire.ActionWorkPRMergeCancel, `{}`); err != nil || h.pr().Merge != nil {
		t.Fatalf("work.pr.merge_cancel: %v, merge %+v", err, h.pr().Merge)
	}
	if err := run(wire.ActionWorkPRMergeCancel, `{}`); !cloudsync.IsRejected(err) {
		t.Errorf("cancelling a merge that does not wait: %v", err)
	}
}

// mend.start runs the Mend a PR panel's route on the command's repo, under its name on this Mac.
func TestCloudMendStartOfAPullRequest(t *testing.T) {
	h := newPRHarness(t)
	h.setPR(fakePR{State: "OPEN", SHA: "eee555", CI: "failing"})
	if _, err := cloudRun(h.harness, h.repo, wire.KindMachine, "this-mac", wire.ActionMendStart, `{"pr":7,"fix":"ci","note":"the lint job"}`); err != nil {
		t.Fatalf("mend.start: %v", err)
	}
	waitFor(t, "the Mend session is launched", func() bool { return h.launched("Mend pull request #7") >= 1 })
	if h.launched("the lint job") != 1 || h.launched("gh pr view 7 --comments") != 0 {
		t.Error("the prompt is not the one asked for")
	}
	if _, err := cloudRun(h.harness, "nowhere", wire.KindMachine, "this-mac", wire.ActionMendStart, `{"pr":7}`); err == nil || cloudsync.IsRejected(err) ||
		!strings.Contains(err.Error(), "unknown repo") {
		t.Errorf("mend.start in a repo this Mac does not have: %v", err)
	}
	h.setPR(fakePR{State: "CLOSED", SHA: "eee555", CI: "failing"})
	if _, err := cloudRun(h.harness, h.repo, wire.KindMachine, "this-mac", wire.ActionMendStart, `{"pr":7}`); !cloudsync.IsRejected(err) {
		t.Errorf("mend.start on a closed pull request: %v", err)
	}
}

// setBugStatus moves the bug to status, as the Mac's own flow would have.
func setBugStatus(t *testing.T, h *harness, bugID, status string) {
	t.Helper()
	if _, err := h.srv.store.UpdateBug(bugID, func(b *store.Bug) ([]store.BugNote, error) {
		b.Status = status
		return []store.BugNote{{Kind: store.BugEventMergedAwaitingDeploy}}, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func bugStatus(t *testing.T, h *harness, bugID string) string {
	t.Helper()
	b, err := h.srv.store.GetBug(bugID)
	if err != nil {
		t.Fatal(err)
	}
	return b.Status
}

// A bug filed from the cloud is the owner's description, filed in the commission.
func TestCloudBugFileFilesItInTheCommission(t *testing.T) {
	h := newBugHarness(t)
	h.triageReplies(goodTriage)
	if _, err := cloudRun(h.harness, h.repo, wire.KindWork, h.feature, wire.ActionBugFile, `{"description":"The totals row is off by one"}`); err != nil {
		t.Fatalf("bug.file: %v", err)
	}
	bugs, err := h.srv.store.ListBugs(store.BugQuery{WorkID: h.feature})
	if err != nil || len(bugs) != 1 || bugs[0].Description != "The totals row is off by one" || bugs[0].Source != store.BugSourceOwner {
		t.Fatalf("the commission's bugs: %+v %v", bugs, err)
	}
	h.triaged(bugs[0].ID)
	if _, err := cloudRun(h.harness, h.repo, wire.KindWork, "nope", wire.ActionBugFile, `{"description":"x"}`); err == nil || cloudsync.IsRejected(err) {
		t.Errorf("filing in a commission that is not here: %v", err)
	}
}

// bug.start takes the way to fix it the phone chose, else triage's, else an errand.
func TestCloudBugStartTakesTheWayToFixIt(t *testing.T) {
	h := newBugHarness(t)
	l, r := cloudLocal{s: h.srv}, cloudsync.Repo{Name: h.repo, Slug: "acme/app"}
	suggested := store.Bug{ID: "b-suggested", WorkID: h.feature, Repo: h.repo, Title: "Suggested"}
	plain := store.Bug{ID: "b-plain", WorkID: h.feature, Repo: h.repo, Title: "Plain"}
	for _, b := range []store.Bug{suggested, plain} {
		if _, err := h.srv.store.FileBug(b); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.srv.store.UpdateBug(suggested.ID, func(b *store.Bug) ([]store.BugNote, error) {
		b.TriageKind = store.BugFixCommission
		return nil, nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ bug, args, as string }{
		{suggested.ID, `"as":"errand"`, store.BugFixErrand},
		{plain.ID, `"as":"commission"`, store.BugFixCommission},
		{suggested.ID, `"as":""`, store.BugFixCommission},
		{plain.ID, `"as":""`, store.BugFixErrand},
	} {
		cmd := wire.Command{Kind: wire.KindWork, TargetID: h.feature, Action: wire.ActionBugStart, Args: json.RawMessage(`{"bug_id":"` + c.bug + `",` + c.args + `}`)}
		call, err := l.cloudRoute(r, cmd)
		if err != nil || call.path != "/v1/bugs/"+c.bug+"/start" || call.body != (BugStartRequest{As: c.as}) {
			t.Errorf("%s with %s: %+v %v, want as %s", c.bug, c.args, call, err, c.as)
		}
	}

	if _, err := cloudRun(h.harness, h.repo, wire.KindWork, h.feature, wire.ActionBugStart, `{"bug_id":"b-plain"}`); err != nil {
		t.Fatalf("bug.start: %v", err)
	}
	if b, _ := h.srv.store.GetBug(plain.ID); b.Status != store.BugFixing || b.FixKind != store.BugFixErrand || b.FixSessionID == "" {
		t.Errorf("the bug after bug.start: %+v", b)
	}
	if _, err := cloudRun(h.harness, h.repo, wire.KindWork, h.feature, wire.ActionBugStart, `{"bug_id":"b-plain"}`); !cloudsync.IsRejected(err) {
		t.Errorf("starting the fix of a bug being fixed: %v", err)
	}
}

// bug.reopen and bug.deployed act as the Mac's buttons do, and are refused where the Mac shows no
// button.
func TestCloudBugReopenAndDeployed(t *testing.T) {
	h := newBugHarness(t)
	b := store.Bug{ID: "b1", WorkID: h.feature, Repo: h.repo, Title: "Deploy broke"}
	if _, err := h.srv.store.FileBug(b); err != nil {
		t.Fatal(err)
	}
	run := func(action string) error {
		t.Helper()
		_, err := cloudRun(h.harness, h.repo, wire.KindWork, h.feature, action, `{"bug_id":"b1"}`)
		return err
	}
	for _, action := range []string{wire.ActionBugReopen, wire.ActionBugDeployed} {
		if err := run(action); !cloudsync.IsRejected(err) {
			t.Errorf("%s on an open bug: %v", action, err)
		}
	}
	setBugStatus(t, h.harness, b.ID, store.BugAwaitingDeploy)
	if err := run(wire.ActionBugDeployed); err != nil || bugStatus(t, h.harness, b.ID) != store.BugFixed {
		t.Fatalf("bug.deployed: %v, status %s", err, bugStatus(t, h.harness, b.ID))
	}
	if err := run(wire.ActionBugReopen); err != nil || bugStatus(t, h.harness, b.ID) != store.BugOpen {
		t.Fatalf("bug.reopen: %v, status %s", err, bugStatus(t, h.harness, b.ID))
	}
}

// A command on a bug runs only on a bug of its commission: another commission's, or one that is not
// here, fails and is left alone.
func TestCloudBugCommandsStayInTheirCommission(t *testing.T) {
	h := newBugHarness(t)
	other := h.saveFeature()
	theirs := store.Bug{ID: "b-theirs", WorkID: other, Repo: h.repo, Title: "Theirs"}
	loose := store.Bug{ID: "b-loose", Repo: h.repo, Title: "Filed on its own"}
	for _, b := range []store.Bug{theirs, loose} {
		if _, err := h.srv.store.FileBug(b); err != nil {
			t.Fatal(err)
		}
	}
	setBugStatus(t, h.harness, theirs.ID, store.BugAwaitingDeploy)
	for _, bug := range []string{theirs.ID, loose.ID, "b-ghost"} {
		for _, action := range []string{wire.ActionBugStart, wire.ActionBugReopen, wire.ActionBugDeployed} {
			_, err := cloudRun(h.harness, h.repo, wire.KindWork, h.feature, action, `{"bug_id":"`+bug+`"}`)
			if err == nil || cloudsync.IsRejected(err) || !strings.Contains(err.Error(), "has no bug "+bug) {
				t.Errorf("%s of %s through commission %s: %v", action, bug, h.feature, err)
			}
		}
	}
	if s := bugStatus(t, h.harness, theirs.ID); s != store.BugAwaitingDeploy {
		t.Errorf("the other commission's bug is %s", s)
	}
	if s := bugStatus(t, h.harness, loose.ID); s != store.BugOpen {
		t.Errorf("the bug on its own is %s", s)
	}
}

// session.reopen reopens a closed errand, as History's Reopen does.
func TestCloudSessionReopen(t *testing.T) {
	h := newHarness(t)
	row := h.newSession("tidy the docs")
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/close", nil, nil)
	if _, err := cloudRun(h, "app", wire.KindSession, row.ID, wire.ActionSessionReopen, `{}`); err != nil {
		t.Fatalf("session.reopen: %v", err)
	}
	if sess, err := h.srv.store.GetSession(row.ID); err != nil || sess.Closed {
		t.Fatalf("the reopened session: %+v %v", sess, err)
	}
	if _, err := cloudRun(h, "app", wire.KindSession, "ghost", wire.ActionSessionReopen, `{}`); err == nil || cloudsync.IsRejected(err) {
		t.Errorf("reopening a session that is not here: %v", err)
	}
}

// session.ship commits as the Ship sheet does, against the Mac's default base; session.merge of a
// session with no pull request fails without asking GitHub.
func TestCloudSessionShipAndMerge(t *testing.T) {
	h, ghLog := shortHarness(t)
	repo := gitRepo(t)
	h.want(200, "POST", "/v1/repos", RepoAddRequest{Path: repo}, nil)
	var row sessions.Row
	h.want(200, "POST", "/v1/sessions", sessions.CreateRequest{Repo: "proj", Tool: "claude", Model: "opus", Prompt: "go", Name: "s"}, &row)
	if err := os.WriteFile(filepath.Join(row.Worktree, "new.txt"), []byte("n\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cloudRun(h, "proj", wire.KindSession, row.ID, wire.ActionSessionShip, `{"commit":true,"message":"Add the new file"}`); err != nil {
		t.Fatalf("session.ship: %v", err)
	}
	if out, err := exec.Command("git", "-C", row.Worktree, "log", "-1", "--format=%s").Output(); err != nil || strings.TrimSpace(string(out)) != "Add the new file" {
		t.Errorf("the last commit: %q %v", out, err)
	}
	if _, err := cloudRun(h, "proj", wire.KindSession, row.ID, wire.ActionSessionShip, `{"commit":true,"message":" "}`); err == nil || cloudsync.IsRejected(err) {
		t.Errorf("a commit with no message: %v", err)
	}
	if _, err := cloudRun(h, "proj", wire.KindSession, row.ID, wire.ActionSessionMerge, `{}`); err == nil || cloudsync.IsRejected(err) {
		t.Errorf("merging a session with no pull request: %v", err)
	}
	if raw, _ := os.ReadFile(ghLog); strings.Contains(string(raw), "pr merge") {
		t.Errorf("gh was asked to merge: %s", raw)
	}
}

// The piece controls of a commission being built take the Mac's routes, and a piece the route
// refuses (a retry of one that has not failed, a skip of one already skipped) is rejected, not
// failed.
func TestCloudPieceCommandsOfACommission(t *testing.T) {
	w := newBuildersHarness(t)
	id, _ := w.buildersGraph()
	w.waitPiece(id, "a", "building")
	run := func(action, args string) error {
		t.Helper()
		_, err := cloudRun(w.harness, w.repo, wire.KindWork, id, action, args)
		return err
	}

	if err := run(wire.ActionWorkPieceRoute, `{"piece":"c","model":"opus","effort":"high"}`); err != nil {
		t.Fatalf("work.piece.route: %v", err)
	}
	if p := w.pieceView(id, "c"); !p.Overridden || p.Model != "opus" || p.Effort != "high" {
		t.Errorf("the routed piece %+v", p)
	}
	if err := run(wire.ActionWorkPieceRoute, `{"piece":"a","model":"opus"}`); !cloudsync.IsRejected(err) {
		t.Errorf("routing a piece that has started: %v", err)
	}
	if err := run(wire.ActionWorkPieceRoute, `{"piece":"c","model":"no-such-model"}`); err == nil || cloudsync.IsRejected(err) {
		t.Errorf("routing to a model this Mac does not have: %v", err)
	}
	if err := run(wire.ActionWorkPieceRetry, `{"piece":"a"}`); !cloudsync.IsRejected(err) {
		t.Errorf("retrying a piece that has not failed: %v", err)
	}
	if err := run(wire.ActionWorkPieceRetry, `{"piece":"zzz"}`); err == nil || cloudsync.IsRejected(err) {
		t.Errorf("retrying a piece that is not in the plan: %v", err)
	}
	if err := run(wire.ActionWorkPieceSkip, `{"piece":"a"}`); err != nil {
		t.Fatalf("work.piece.skip: %v", err)
	}
	if p := w.pieceView(id, "a"); p.Status != "skipped" {
		t.Errorf("the skipped piece %+v", p)
	}
	if err := run(wire.ActionWorkPieceSkip, `{"piece":"a"}`); !cloudsync.IsRejected(err) {
		t.Errorf("skipping a piece twice: %v", err)
	}
}

// work.autonomy with dials fine-tunes the commission's involvement, keeping its level, and
// work.restart relaunches its manager, as the Mac's More menu does.
func TestCloudDialsAndRestartOfACommission(t *testing.T) {
	w := newWorkHarness(t)
	id, _ := w.plannedWork(5)
	run := func(action, args string) error {
		t.Helper()
		_, err := cloudRun(w.harness, w.repo, wire.KindWork, id, action, args)
		return err
	}
	if err := run(wire.ActionWorkAutonomy, `{"level":0,"dials":{"discovery":2}}`); err != nil {
		t.Fatalf("work.autonomy with dials: %v", err)
	}
	wk := getWork(t, w.harness, id)
	if pol := work.ParsePolicy(wk.PolicyJSON, wk.Autonomy); wk.Autonomy != 5 || !pol.Custom || pol.Dials.Discovery != 2 {
		t.Errorf("the fine-tuned commission: autonomy %d, policy %+v", wk.Autonomy, pol)
	}
	if err := run(wire.ActionWorkAutonomy, `{"level":0,"dials":{"discovery":9}}`); err == nil || cloudsync.IsRejected(err) {
		t.Errorf("a dial out of range: %v", err)
	}

	before := len(w.managerLaunches())
	if err := run(wire.ActionWorkRestart, `{"role":"manager"}`); err != nil {
		t.Fatalf("work.restart of the manager: %v", err)
	}
	waitFor(t, "the manager is relaunched", func() bool { return len(w.managerLaunches()) > before })
}

// managerLaunches are the logged launches of manager sessions (told apart by their prompt).
func (w *workHarness) managerLaunches() []string {
	return slices.DeleteFunc(w.roLaunches(), func(l string) bool { return !strings.Contains(l, "You are the manager of one piece") })
}

// compareSessions are the sessions a work.compare's result names, in its order.
func compareSessions(t *testing.T, h *harness, result string) []store.Session {
	t.Helper()
	var out []store.Session
	for _, sid := range strings.Split(result, compareIDSeparator) {
		sess, err := h.srv.store.GetSession(sid)
		if err != nil {
			t.Fatalf("session %s of %q: %v", sid, result, err)
		}
		out = append(out, sess)
	}
	return out
}

// compareHarness is a harness with the repo proj, whose fake claude speaks chat.
func compareHarness(t *testing.T) *harness {
	t.Helper()
	h := newHarness(t)
	useChatAgent(t, h)
	h.want(200, "POST", "/v1/repos", RepoAddRequest{Path: gitRepo(t)}, nil)
	return h
}

// work.compare starts the errand with Claude and then Grok as the Mac's Compare does, both in chat
// from the branch asked for, each on its own new branch, and names both in its result.
func TestCloudCompareStartsClaudeAndGrokInChat(t *testing.T) {
	h := compareHarness(t)
	made, err := cloudRun(h, "proj", wire.KindMachine, "this-mac", wire.ActionWorkCompare, `{"objective":"Fix the totals","title":"Totals","branch":"main"}`)
	if err != nil {
		t.Fatalf("work.compare: %v", err)
	}
	got := compareSessions(t, h, made)
	if len(got) != 2 {
		t.Fatalf("the result %q", made)
	}
	for i, want := range []struct{ tool, name string }{{"claude", "Totals (claude)"}, {"grok", "Totals (grok)"}} {
		s := got[i]
		if s.Tool != want.tool || s.Name != want.name || s.Prompt != "Fix the totals" || s.Mode != sessions.ModeChat || s.BaseBranch != "main" ||
			s.Repo != "proj" || s.Branch == "" || s.Branch == "main" {
			t.Errorf("side %d: %+v", i, s)
		}
	}
	if got[0].Branch == got[1].Branch {
		t.Errorf("both sides work on %s", got[0].Branch)
	}
	if _, err := cloudRun(h, "proj", wire.KindMachine, "this-mac", wire.ActionWorkCompare, `{"objective":3}`); err == nil {
		t.Error("a work.compare whose arguments do not decode ran")
	}
}

// work.compare gives each side the model and effort chosen for its tool.
func TestCloudCompareGivesEachToolItsModelAndEffort(t *testing.T) {
	h := compareHarness(t)
	made, err := cloudRun(h, "proj", wire.KindMachine, "this-mac", wire.ActionWorkCompare,
		`{"objective":"Fix the totals","claude_model":"opus","claude_effort":"high","grok_model":"grok-4","grok_effort":"low"}`)
	if err != nil {
		t.Fatalf("work.compare: %v", err)
	}
	got := compareSessions(t, h, made)
	if len(got) != 2 || got[0].Model != "opus" || got[0].Effort != "high" || got[1].Model != "grok-4" || got[1].Effort != "low" {
		t.Errorf("the sides: %+v", got)
	}
}

// work.compare with no choices starts both sides on their tool's default, as it always did.
func TestCloudCompareWithNoChoicesKeepsTheDefaults(t *testing.T) {
	h := compareHarness(t)
	made, err := cloudRun(h, "proj", wire.KindMachine, "this-mac", wire.ActionWorkCompare, `{"objective":"Fix the totals"}`)
	if err != nil {
		t.Fatalf("work.compare: %v", err)
	}
	plain := h.create(sessions.CreateRequest{Repo: "proj", Tool: "claude", Name: "plain", Prompt: "x", Mode: sessions.ModeChat})
	baseline, err := h.srv.store.GetSession(plain.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := compareSessions(t, h, made)
	if len(got) != 2 || got[0].Model != baseline.Model || got[0].Effort != "" || got[1].Model != "" || got[1].Effort != "" {
		t.Errorf("the sides %+v are not on the defaults (claude's is %q)", got, baseline.Model)
	}
}

// A model of the other tool fails the command before anything starts.
func TestCloudCompareRefusesAModelOfTheOtherTool(t *testing.T) {
	for _, c := range []struct{ args, want string }{
		{`{"objective":"x","claude_model":"grok-4"}`, "That isn't a Claude model."},
		{`{"objective":"x","grok_model":"opus"}`, "That isn't a Grok model."},
	} {
		h := compareHarness(t)
		made, err := cloudRun(h, "proj", wire.KindMachine, "this-mac", wire.ActionWorkCompare, c.args)
		if err == nil || err.Error() != c.want || made != "" {
			t.Errorf("%s: %q %v", c.args, made, err)
		}
		open, lerr := h.srv.store.ListSessions(false)
		if lerr != nil || len(open) != 0 {
			t.Errorf("%s: sessions started: %+v %v", c.args, open, lerr)
		}
	}
}

// removeAgent takes the fake tool away, so a session of it cannot start.
func removeAgent(t *testing.T, h *harness, tool string) {
	t.Helper()
	if err := os.Remove(filepath.Join(h.home, "bin", tool)); err != nil {
		t.Fatal(err)
	}
	agents.ForgetCached()
}

// When Grok cannot start after Claude did, the command fails in plain words and names Claude's
// session alone.
func TestCloudCompareWhoseGrokCannotStart(t *testing.T) {
	h := compareHarness(t)
	removeAgent(t, h, "grok")
	made, err := cloudRun(h, "proj", wire.KindMachine, "this-mac", wire.ActionWorkCompare, `{"objective":"Fix the totals"}`)
	if err == nil || cloudsync.IsRejected(err) || !strings.HasPrefix(err.Error(), "Grok could not start: ") ||
		!strings.HasSuffix(err.Error(), ". The Claude errand started.") {
		t.Fatalf("work.compare: %v", err)
	}
	if got := compareSessions(t, h, made); len(got) != 1 || got[0].Tool != "claude" {
		t.Errorf("the result %q names %+v", made, got)
	}
}

// When Claude cannot start, Grok is never tried.
func TestCloudCompareWhoseClaudeCannotStart(t *testing.T) {
	h := compareHarness(t)
	removeAgent(t, h, "claude")
	made, err := cloudRun(h, "proj", wire.KindMachine, "this-mac", wire.ActionWorkCompare, `{"objective":"Fix the totals"}`)
	if err == nil || made != "" {
		t.Fatalf("work.compare: %q %v", made, err)
	}
	open, err := h.srv.store.ListSessions(false)
	if err != nil || len(open) != 0 {
		t.Errorf("sessions started: %+v %v", open, err)
	}
}

// session.forget forgets a closed errand, as History's Forget does, and refuses one that is open.
func TestCloudSessionForget(t *testing.T) {
	h := newHarness(t)
	open := h.newSession("still going")
	if _, err := cloudRun(h, "app", wire.KindSession, open.ID, wire.ActionSessionForget, `{}`); !cloudsync.IsRejected(err) {
		t.Errorf("forgetting an open errand: %v", err)
	}
	if _, err := h.srv.store.GetSession(open.ID); err != nil {
		t.Errorf("the open errand is gone: %v", err)
	}
	done := h.newSession("tidy the docs")
	h.want(200, "POST", "/v1/sessions/"+done.ID+"/close", nil, nil)
	if _, err := cloudRun(h, "app", wire.KindSession, done.ID, wire.ActionSessionForget, `{}`); err != nil {
		t.Fatalf("session.forget: %v", err)
	}
	if _, err := h.srv.store.GetSession(done.ID); err == nil {
		t.Error("the forgotten errand is still in History")
	}
	if _, err := cloudRun(h, "app", wire.KindSession, "ghost", wire.ActionSessionForget, `{}`); err == nil || cloudsync.IsRejected(err) {
		t.Errorf("forgetting an errand that is not here: %v", err)
	}
}
