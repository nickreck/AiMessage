package daemon

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/store"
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
	} {
		call, err := cloudLocal{}.cloudRoute(r, wire.Command{ID: "C", Kind: c.kind, TargetID: "T", Action: c.action, Args: json.RawMessage(c.args)})
		raw, _ := json.Marshal(call.body)
		if err != nil || call.path != c.path || !strings.Contains(string(raw), c.body) || call.linkTodo != "" {
			t.Errorf("%s %s: %+v %s %v", c.action, c.args, call, raw, err)
		}
		if (c.action == wire.ActionWorkCreate || c.action == wire.ActionTodoCreate) && !strings.Contains(string(raw), `"repo":"app"`) {
			t.Errorf("%s does not go to the local repo: %s", c.action, raw)
		}
	}
	if _, err := (cloudLocal{}).cloudRoute(r, wire.Command{Action: "work.delete"}); err == nil {
		t.Error("an unknown action has a route")
	}
	if _, err := (cloudLocal{}).cloudRoute(r, wire.Command{Action: wire.ActionWorkCap, Args: json.RawMessage(`{"usd":"lots"}`)}); err == nil {
		t.Error("arguments that do not decode have a route")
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
	if _, err := w.srv.store.DB.Exec(`CREATE TRIGGER refuse_link BEFORE UPDATE OF work_id ON todos BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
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
