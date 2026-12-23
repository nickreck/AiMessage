//go:build integration

package cloudsync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/work"
)

func todo(id, title string) Snapshot {
	return Snapshot{Kind: wire.KindTodo, ID: id, Body: TodoBody{ID: id, Title: title}}
}

func TestReconcilePushesChangesWithoutABusEvent(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	a.local.set(appSlug, todo("t1", "first"), Snapshot{Kind: wire.KindWork, ID: "w1", Body: WorkBody{ID: "w1", Title: "work"}})
	a.local.set(siteSlug, todo("s1", "not synced"))
	a.Start()
	waitUntil(t, "both records reach the cloud", func() bool {
		_, t1 := w.cloudRecord(a, wire.KindTodo, "t1")
		_, w1 := w.cloudRecord(a, wire.KindWork, "w1")
		return t1 && w1
	})
	first, _ := w.cloudRecord(a, wire.KindTodo, "t1")

	// The change publishes nothing: only reconcile can find it.
	a.local.set(appSlug, todo("t1", "second"))
	waitUntil(t, "the changed title and the deletion reach the cloud", func() bool {
		t1, _ := w.cloudRecord(a, wire.KindTodo, "t1")
		w1, _ := w.cloudRecord(a, wire.KindWork, "w1")
		return title(t1) == "second" && w1.Deleted
	})
	second, _ := w.cloudRecord(a, wire.KindTodo, "t1")
	if second.Version <= first.Version {
		t.Errorf("version %d after %d", second.Version, first.Version)
	}
	if w1, _ := w.cloudRecord(a, wire.KindWork, "w1"); string(w1.Body) != "null" {
		t.Errorf("a deleted record's body is %s", w1.Body)
	}

	// Unchanged records are not written again.
	a.sync()
	a.sync()
	if again, _ := w.cloudRecord(a, wire.KindTodo, "t1"); again.Seq != second.Seq {
		t.Errorf("an unchanged record was written again: seq %d then %d", second.Seq, again.Seq)
	}
	if recs := w.cloud.Records(a.token(), siteSlug); len(recs) != 0 {
		t.Errorf("a repo with sync off pushed %d records", len(recs))
	}
}

func TestBusEventsWakeAPass(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	a.Agent.o.ReconcileEvery = 1 << 62 // only a wake starts a pass after the first
	a.Start()
	waitUntil(t, "the first pass binds the machine", func() bool {
		st, _ := a.Status()
		return st.Repos[0].Connected
	})
	a.local.set(appSlug, todo("t1", "woken"))
	a.bus.Publish(events.Event{Type: "todos", Data: map[string]string{"id": "t1"}})
	waitUntil(t, "the todo reaches the cloud", func() bool {
		r, ok := w.cloudRecord(a, wire.KindTodo, "t1")
		return ok && title(r) == "woken"
	})
}

func TestBodiesCarryNoLocalPaths(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	wt := a.o.GuildHome + "/worktrees/guild/agent-x"
	a.local.set(appSlug, Snapshot{Kind: wire.KindWork, ID: "w1", Body: WorkBody{ID: "w1", Title: "Edit " + a.app + "/main.go",
		Objective: "Build in " + wt, Entries: []EntryBody{{ID: 1, Body: "see " + a.o.Home + "/notes.txt and " + a.o.GuildHome + "/state"}}}})
	a.sync()
	r, ok := w.cloudRecord(a, wire.KindWork, "w1")
	if !ok {
		t.Fatal("not pushed")
	}
	for _, local := range []string{a.app, a.o.GuildHome, a.o.Home} {
		if strings.Contains(string(r.Body), local) {
			t.Errorf("the body names %s: %s", local, r.Body)
		}
	}
	for _, want := range []string{"[repo]/main.go", "[worktrees]/guild/agent-x", "~/notes.txt", "[guild]/state"} {
		if !strings.Contains(string(r.Body), want) {
			t.Errorf("the body lacks %s: %s", want, r.Body)
		}
	}
}

// pair is alice's and bob's Macs, both syncing acme/app, with alice's work item w1 and todo t1
// mirrored on bob's.
func pair(t *testing.T) (*world, *mac, *mac) {
	w := newWorld(t)
	a, b := w.newMac("alice"), w.newMac("bob")
	a.local.set(appSlug, Snapshot{Kind: wire.KindWork, ID: "w1", Body: WorkBody{ID: "w1", Title: "Alice's work"}}, todo("t1", "Alice's todo"))
	a.Start()
	b.Start()
	waitUntil(t, "bob mirrors alice's records", func() bool {
		recs, _ := b.Records(appSlug, "")
		return len(recs) == 2
	})
	return w, a, b
}

func TestMirrorHasEveryMachinesRecords(t *testing.T) {
	_, a, b := pair(t)
	b.local.set(appSlug, todo("t2", "Bob's todo"))
	b.Wake()
	waitUntil(t, "alice mirrors bob's todo", func() bool {
		recs, _ := a.Records(appSlug, wire.KindTodo)
		return len(recs) == 2
	})
	recs, err := a.Records(appSlug, wire.KindTodo)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Mine != (r.ID == "t1") || r.Repo != appSlug {
			t.Errorf("record %s mine=%v repo=%s", r.ID, r.Mine, r.Repo)
		}
		if r.ID == "t2" && (r.Login != "bob" || title(r.Record) != "Bob's todo") {
			t.Errorf("bob's todo %+v", r)
		}
	}
	if seq, _ := a.st.CloudSeq(appSlug); seq < 3 {
		t.Errorf("cursor %d, want the last record's seq", seq)
	}
}

// send sends a command from m and waits until it has a result.
func send(t *testing.T, m *mac, post wire.CommandPost) wire.Command {
	t.Helper()
	ctx := context.Background()
	cmd, err := m.SendCommand(ctx, appSlug, post)
	if err != nil {
		t.Fatalf("send %+v: %v", post, err)
	}
	waitUntil(t, "the command has its result", func() bool {
		cmd, err = m.Command(ctx, appSlug, cmd.ID)
		return err == nil && cmd.Status != wire.StatusPending
	})
	return cmd
}

func TestCommandsRunOnTheOwningMac(t *testing.T) {
	_, a, b := pair(t)
	a.local.result = func(c wire.Command) (string, error) {
		switch c.Action {
		case wire.ActionWorkApprove:
			return "", Reject(errors.New("conflict: plan v1 is not awaiting approval"))
		case wire.ActionWorkMessage:
			return "", errors.New("the store is locked")
		}
		return "", nil
	}
	done := send(t, b, wire.CommandPost{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkAnswer, Args: json.RawMessage(`{"entry":7,"text":"SQLite"}`)})
	if done.Status != wire.StatusDone || done.Login != "bob" {
		t.Errorf("answer %+v", done)
	}
	rejected := send(t, b, wire.CommandPost{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkApprove, Args: json.RawMessage(`{"version":1}`)})
	if rejected.Status != wire.StatusRejected || !strings.Contains(rejected.Message, "not awaiting approval") {
		t.Errorf("approve %+v", rejected)
	}
	failed := send(t, b, wire.CommandPost{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkMessage, Args: json.RawMessage(`{"text":"hi"}`)})
	if failed.Status != wire.StatusFailed || failed.Message != "the store is locked" {
		t.Errorf("message %+v", failed)
	}
	ran := a.local.ran()
	if len(ran) != 3 || ran[0].Action != wire.ActionWorkAnswer || ran[0].TargetID != "w1" || string(ran[0].Args) != `{"entry":7,"text":"SQLite"}` {
		t.Errorf("alice ran %+v", ran)
	}
	if len(b.local.ran()) != 0 {
		t.Errorf("bob ran %+v", b.local.ran())
	}
}

func TestMachineCommandsOnlyForOwnMachines(t *testing.T) {
	_, a, b := pair(t)
	b.local.result = func(c wire.Command) (string, error) { return "new-work", nil }
	created := send(t, b, wire.CommandPost{Kind: wire.KindMachine, ID: b.machine(t), Action: wire.ActionWorkCreate,
		Args: json.RawMessage(`{"kind":"commission","objective":"Ship it"}`)})
	if created.Status != wire.StatusDone || created.WorkID != "new-work" {
		t.Errorf("work.create on bob's own Mac: %+v", created)
	}
	_, err := b.SendCommand(context.Background(), appSlug, wire.CommandPost{Kind: wire.KindMachine, ID: a.machine(t), Action: wire.ActionWorkCreate,
		Args: json.RawMessage(`{"kind":"errand","objective":"Ship it"}`)})
	if !isCode(err, wire.CodeMachine) {
		t.Errorf("work.create on alice's Mac from bob: %v", err)
	}
	if len(a.local.ran()) != 0 {
		t.Errorf("alice ran %+v", a.local.ran())
	}
}

func TestCommandsForAnUnsyncedRepoFail(t *testing.T) {
	w, a, b := pair(t)
	ctx := context.Background()
	if _, err := b.SendCommand(ctx, siteSlug, wire.CommandPost{Kind: wire.KindTodo, ID: "t1", Action: wire.ActionTodoUpdate}); !errors.Is(err, ErrNotSynced) {
		t.Errorf("a command in a repo bob does not sync: %v", err)
	}
	if _, err := b.SendCommand(ctx, "not a slug", wire.CommandPost{}); err == nil {
		t.Error("a bad slug was accepted")
	}

	// Alice turned sync off since: the command fails on her Mac rather than running.
	r := Repo{Name: "app", Path: a.app, Slug: appSlug}
	a.config(func(c *config.Config) { c.CloudRepos = nil })
	res := a.run(context.Background(), a.client(w.cloud.URL), a.machine(t), r, wire.Command{ID: "c1", Kind: wire.KindWork, TargetID: "w1", Action: wire.ActionWorkMessage, Args: json.RawMessage(`{"text":"x"}`)})
	if res.Status != wire.StatusFailed || !strings.Contains(res.Message, "cloud sync is off") {
		t.Errorf("result %+v", res)
	}
	if len(a.local.ran()) != 0 {
		t.Errorf("alice ran %+v", a.local.ran())
	}
}

func TestRunRefusesWhatIsNotThisMacs(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	a.local.set(appSlug, todo("t1", "mine"))
	a.sync()
	r := Repo{Name: "app", Path: a.app, Slug: appSlug}
	machine := a.machine(t)
	for _, c := range []struct {
		cmd  wire.Command
		want string
	}{
		{wire.Command{Kind: wire.KindTodo, TargetID: "t9", Action: wire.ActionTodoUpdate, Args: json.RawMessage(`{"done":true}`)}, "is not on"},
		{wire.Command{Kind: wire.KindMachine, TargetID: "other", Action: wire.ActionWorkCreate, Args: json.RawMessage(`{"kind":"errand","objective":"x"}`)}, "another machine"},
		{wire.Command{Kind: wire.KindTodo, TargetID: "t1", Action: wire.ActionWorkAnswer, Args: json.RawMessage(`{}`)}, "acts on kind work"},
		{wire.Command{Kind: wire.KindTodo, TargetID: "t1", Action: wire.ActionTodoUpdate, Args: json.RawMessage(`{"colour":"red"}`)}, "bad args"},
	} {
		if res := a.run(context.Background(), a.client(w.cloud.URL), machine, r, c.cmd); res.Status != wire.StatusFailed || !strings.Contains(res.Message, c.want) {
			t.Errorf("%+v: %+v, want failed with %q", c.cmd, res, c.want)
		}
	}
	if len(a.local.ran()) != 0 {
		t.Errorf("ran %+v", a.local.ran())
	}
	ok := a.run(context.Background(), a.client(w.cloud.URL), machine, r, wire.Command{Kind: wire.KindTodo, TargetID: "t1", Action: wire.ActionTodoUpdate, Args: json.RawMessage(`{"done":true}`)})
	if ok.Status != wire.StatusDone || len(a.local.ran()) != 1 {
		t.Errorf("a todo of this Mac: %+v", ok)
	}
}

func TestAReplayedCommandIsAnsweredNotRunAgain(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	a.sync()
	if err := a.st.SaveCloudResult("c1", `{"status":"done"}`); err != nil {
		t.Fatal(err)
	}
	r := Repo{Name: "app", Path: a.app, Slug: appSlug}
	c := a.client(w.cloud.URL)
	// The cloud no longer knows c1 (404): the kept result counts as delivered.
	if err := a.answer(context.Background(), c, a.machine(t), r, wire.Command{ID: "c1", Kind: wire.KindTodo, TargetID: "t1", Action: wire.ActionTodoUpdate}); err != nil {
		t.Fatal(err)
	}
	if len(a.local.ran()) != 0 {
		t.Errorf("a command with a kept result ran again: %+v", a.local.ran())
	}
	if _, ok, _ := a.st.CloudResult("c1"); ok {
		t.Error("the delivered result is still kept")
	}
}

func TestTurningSyncOffRetiresTheRepo(t *testing.T) {
	w, a, b := pair(t)
	if err := a.SetRepo("app", false); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "alice's records are deleted from the cloud", func() bool {
		w1, _ := w.cloudRecord(b, wire.KindWork, "w1")
		t1, _ := w.cloudRecord(b, wire.KindTodo, "t1")
		return w1.Deleted && t1.Deleted
	})
	waitUntil(t, "alice forgets the repo", func() bool {
		repos, _ := a.st.CloudRepos()
		return len(repos) == 0
	})
	waitUntil(t, "bob's mirror drops them", func() bool {
		recs, _ := b.Records(appSlug, "")
		return len(recs) == 0
	})
	st, _ := a.Status()
	if st.Repos[0].On || st.Repos[0].Connected {
		t.Errorf("status %+v", st.Repos[0])
	}
	// A command to the retired item now fails at once.
	_, err := b.SendCommand(context.Background(), appSlug, wire.CommandPost{Kind: wire.KindWork, ID: "w1", Action: wire.ActionWorkMessage, Args: json.RawMessage(`{"text":"x"}`)})
	if !isCode(err, wire.CodeNotFound) {
		t.Errorf("a command to a retired item: %v", err)
	}

	// Turned on again, the records come back.
	if err := a.SetRepo("app", true); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the records are pushed again", func() bool {
		w1, ok := w.cloudRecord(b, wire.KindWork, "w1")
		return ok && !w1.Deleted
	})
}

func TestSetRepoChecks(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	if err := a.SetRepo("nope", true); !errors.Is(err, ErrUnknownRepo) {
		t.Errorf("an unknown repo: %v", err)
	}
	a.config(func(c *config.Config) {
		c.Repos = append(c.Repos, config.Repo{Name: "lab", Path: gitInit(t, "https://gitlab.com/a/b.git")})
	})
	if err := a.SetRepo("lab", true); err == nil {
		t.Error("a GitLab repo was turned on")
	}
	if err := a.SetRepo("lab", false); err != nil {
		t.Errorf("turning off a repo that cannot sync: %v", err)
	}
	if err := a.SetRepo("site", true); err != nil {
		t.Fatal(err)
	}
	cfg, _ := a.st.LoadConfig()
	if strings.Join(cfg.CloudRepos, ",") != "app,site" {
		t.Errorf("cloud_repos %v", cfg.CloudRepos)
	}
	st, _ := a.Status()
	byName := map[string]RepoStatus{}
	for _, r := range st.Repos {
		byName[r.Name] = r
	}
	if r := byName["lab"]; r.Syncable || r.Reason == "" || r.On {
		t.Errorf("lab %+v", r)
	}
	if r := byName["site"]; !r.Syncable || r.Slug != siteSlug || !r.On {
		t.Errorf("site %+v", r)
	}
}

func TestWorkBodyThroughTheCloudKeepsItsQuestions(t *testing.T) {
	_, a, b := pair(t)
	a.local.set(appSlug, Snapshot{Kind: wire.KindWork, ID: "w1", Body: NewWorkBody(appSlug, sampleWork())})
	a.Wake()
	waitUntil(t, "bob sees the question", func() bool {
		recs, _ := b.Records(appSlug, wire.KindWork)
		return len(recs) == 1 && strings.Contains(string(recs[0].Body), "Which store?")
	})
	recs, _ := b.Records(appSlug, wire.KindWork)
	var body WorkBody
	if err := json.Unmarshal(recs[0].Body, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Questions) != 2 || body.Questions[0].Entry != 7 || body.Phase != work.PhaseImplementing {
		t.Errorf("body %+v", body)
	}
}

// resultSink is a cloud that only takes command results, and keeps them.
type resultSink struct {
	mu      sync.Mutex
	results map[string]wire.CommandResult
}

func newResultSink(t *testing.T) (*resultSink, *client) {
	t.Helper()
	sink := &resultSink{results: map[string]wire.CommandResult{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cid, ok := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/v1/repos/acme/app/commands/"), "/result")
		var res wire.CommandResult
		if !ok || r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&res) != nil {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		sink.mu.Lock()
		sink.results[cid] = res
		sink.mu.Unlock()
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return sink, &client{base: srv.URL, http: srv.Client(), token: func(context.Context, string) (string, error) { return "t", nil }}
}

func (s *resultSink) result(cid string) (wire.CommandResult, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.results[cid]
	return r, ok
}

func TestACommandRunsAtMostOnce(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	a.local.set(appSlug, todo("t1", "mine"))
	a.sync()
	r := Repo{Name: "app", Path: a.app, Slug: appSlug}
	machine := a.machine(t)
	sink, c := newResultSink(t)
	cmd := wire.Command{ID: "c1", Kind: wire.KindTodo, TargetID: "t1", Action: wire.ActionTodoUpdate, Args: json.RawMessage(`{"done":true}`)}

	// The marker is down before the command runs.
	a.local.result = func(wire.Command) (string, error) {
		if started, _ := a.st.CloudStarted("c1"); !started {
			t.Error("the command runs before it is marked started")
		}
		return "", nil
	}
	if err := a.answer(context.Background(), c, machine, r, cmd); err != nil {
		t.Fatal(err)
	}
	if res, ok := sink.result("c1"); !ok || res.Status != wire.StatusDone || len(a.local.ran()) != 1 {
		t.Fatalf("result %+v %v, ran %d", res, ok, len(a.local.ran()))
	}
	if started, _ := a.st.CloudStarted("c1"); started {
		t.Error("the marker outlives the delivered result")
	}

	// The Mac stopped mid-run: the marker is there, the result is not. The replay does not run it.
	if err := a.st.MarkCloudStarted("c2"); err != nil {
		t.Fatal(err)
	}
	cmd.ID = "c2"
	if err := a.answer(context.Background(), c, machine, r, cmd); err != nil {
		t.Fatal(err)
	}
	if n := len(a.local.ran()); n != 1 {
		t.Errorf("the interrupted command ran again: %d runs", n)
	}
	res, ok := sink.result("c2")
	if !ok || res.Status != wire.StatusFailed || res.Message != interruptedRun {
		t.Errorf("the interrupted command reported %+v %v", res, ok)
	}
	if _, kept, _ := a.st.CloudResult("c2"); kept {
		t.Error("the delivered result is still kept")
	}
}
