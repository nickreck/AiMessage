//go:build integration

package daemon

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/cloudtest"
	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/cloudsync"
	"github.com/nickreck/guild/internal/cloudsync/cloudsynctest"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/store"
	"github.com/nickreck/guild/internal/work"
)

// cloudWorld is an in-process Guild cloud and GitHub's OAuth, for daemons to sync through.
type cloudWorld struct {
	t     *testing.T
	cloud *cloudsynctest.Cloud
	oauth *cloudsynctest.OAuth
}

var cloudLogins = map[string]int64{"alice": 1, "bob": 2}

func newCloudWorld(t *testing.T) *cloudWorld {
	t.Helper()
	// The repos name github.com origins, but git may use nothing but local files: a fetch goes to
	// the bare repo the origin is rewritten to, never to the network.
	t.Setenv("GIT_ALLOW_PROTOCOL", "file")
	w := &cloudWorld{t: t, cloud: cloudsynctest.NewCloud(t, 100*time.Millisecond)}
	w.oauth = cloudsynctest.NewOAuth(t, 8*3600, func(access, login string) { w.user(access, login) })
	return w
}

// user makes token login's, with write access to acme/app and acme/site.
func (w *cloudWorld) user(token, login string) {
	w.cloud.User(token, login, cloudLogins[login], cloudtest.Write, "acme/app", "acme/site")
}

// cloudDaemon is a daemon in its own GUILD_HOME with the repos app (origin acme/app, synced) and
// site (origin acme/site, not synced), running its cloud agent.
type cloudDaemon struct {
	*harness
	login string
	app   string       // the app repo's folder
	ahead atomic.Int64 // how far the agent's clock runs ahead of the real one
}

// newCloudDaemon starts a daemon signed in as login ("" for signed out); tune changes its agent's
// options.
func (w *cloudWorld) newCloudDaemon(login string, tune ...func(*cloudsync.Options)) *cloudDaemon {
	t := w.t
	t.Helper()
	h := newHarness(t)
	d := &cloudDaemon{harness: h, login: login, app: gitRepo(t)}
	site := gitRepo(t)
	githubOrigin(t, d.app, "https://github.com/Acme/App.git")
	githubOrigin(t, site, "git@github.com:acme/site.git")
	cfg, _ := h.srv.store.LoadConfig()
	cfg.Repos = []config.Repo{{Name: "app", Path: d.app}, {Name: "site", Path: site}}
	cfg.CloudRepos = []string{"app"}
	if err := h.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	tokens := &cloudsync.MemTokens{}
	if login != "" {
		tok := "tok-" + login
		w.user(tok, login)
		_ = tokens.Save(cloudsync.Token{AccessToken: tok})
	}
	o := cloudsync.Options{URL: w.cloud.URL, Tokens: tokens, GitHubURL: w.oauth.URL, MachineName: login + "-mac",
		GuildHome: h.home, Home: h.home, Now: func() time.Time { return time.Now().Add(time.Duration(d.ahead.Load())) },
		ReconcileEvery: 100 * time.Millisecond, RetryEvery: 20 * time.Millisecond, FeedIdle: 5 * time.Second,
		OSVersion: func() string { return "15.2" }}
	for _, f := range tune {
		f(&o)
	}
	h.srv.cloud = h.srv.newCloudAgent(o)
	h.srv.cloud.Start()
	t.Cleanup(h.srv.cloud.Stop) // before the harness closes the store
	return d
}

// gitRemote gives the repo at dir the origin.
func gitRemote(t *testing.T, dir, origin string) {
	t.Helper()
	git(t, dir, "remote", "add", "origin", origin)
}

// githubOrigin gives the repo at dir a github.com origin that git fetches from a local bare copy
// of it (url.<bare>.insteadOf), so the repo syncs as that GitHub repo and nothing reaches the
// network.
func githubOrigin(t *testing.T, dir, origin string) {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "origin.git")
	git(t, dir, "clone", "-q", "--bare", dir, bare)
	gitRemote(t, dir, origin)
	git(t, dir, "config", "url.file://"+bare+".insteadOf", origin)
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %v: %s", args, out)
	}
}

// records is GET /v1/cloud/records of the repo and kind.
func (d *cloudDaemon) records(repo, kind string) []cloudsync.MirroredRecord {
	d.t.Helper()
	var out CloudRecords
	d.want(http.StatusOK, "GET", "/v1/cloud/records?repo="+repo+"&kind="+kind, nil, &out)
	return out.Records
}

// command sends a command through d and waits until it has its result.
func (d *cloudDaemon) command(req CloudCommandRequest) wire.Command {
	d.t.Helper()
	var cmd wire.Command
	d.want(http.StatusOK, "POST", "/v1/cloud/commands", req, &cmd)
	waitFor(d.t, "the command's result", func() bool {
		d.want(http.StatusOK, "GET", "/v1/cloud/commands/"+req.Repo+"/"+cmd.ID, nil, &cmd)
		return cmd.Status != wire.StatusPending
	})
	return cmd
}

func (d *cloudDaemon) status() cloudsync.Status {
	d.t.Helper()
	var st cloudsync.Status
	d.want(http.StatusOK, "GET", "/v1/cloud", nil, &st)
	return st
}

// seedQuestion gives d a commission in repo with an open question, and returns the two.
func (d *cloudDaemon) seedQuestion(repo string) (store.Work, store.WorkEntry) {
	d.t.Helper()
	now := time.Now().UTC()
	wk := store.Work{ID: id.New(), Title: "Pick a store", Repo: repo, Objective: "Build it in " + d.app + "/internal", Autonomy: 5,
		Phase: work.PhasePlanning, CreatedAt: now, UpdatedAt: now}
	if err := d.srv.store.SaveWork(wk); err != nil {
		d.t.Fatal(err)
	}
	q, _, err := d.srv.store.AppendEntry(store.WorkEntry{WorkID: wk.ID, At: now, Kind: work.KindOwnerQuestion, FromRole: work.RoleManager,
		ToRole: work.RoleOwner, Title: "Which store?", Body: "Which store? The notes are in " + d.app + "/docs", Class: "design",
		Data: map[string]any{"context": "See " + d.app + "/go.mod", "questions": []any{map[string]any{"question": "Which store?",
			"options": []any{map[string]any{"label": "SQLite"}, map[string]any{"label": "Postgres"}}}}}})
	if err != nil {
		d.t.Fatal(err)
	}
	return wk, q
}

func TestCloudSyncBetweenTwoDaemons(t *testing.T) {
	w := newCloudWorld(t)
	a := w.newCloudDaemon("alice")
	wk, q := a.seedQuestion("app")
	siteWork, _ := a.seedQuestion("site")
	if err := a.srv.store.SaveTodo(store.Todo{ID: "todo-a", Repo: "app", Title: "Write the docs", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	b := w.newCloudDaemon("bob")

	// A's work item and its open question appear on B.
	var body cloudsync.WorkBody
	waitFor(t, "alice's work item on bob's daemon", func() bool {
		for _, r := range b.records("acme/app", wire.KindWork) {
			if r.ID == wk.ID && !r.Mine && r.Login == "alice" {
				return json.Unmarshal(r.Body, &body) == nil
			}
		}
		return false
	})
	if len(body.Questions) != 1 || body.Questions[0].Entry != q.ID || body.Questions[0].Text != "Which store?" ||
		strings.Join(body.Questions[0].Options, ",") != "SQLite,Postgres" || body.RepoSlug != "acme/app" || body.Kind != "commission" {
		t.Fatalf("alice's work as bob sees it: %+v", body)
	}
	waitFor(t, "alice's todo on bob's daemon", func() bool { return len(b.records("acme/app", wire.KindTodo)) == 1 })

	// No body that reached the cloud names a folder of either Mac.
	for _, r := range w.cloud.Records("tok-bob", "acme/app") {
		for _, local := range []string{a.app, b.app, a.home, b.home} {
			if strings.Contains(string(r.Body), local) {
				t.Errorf("%s %s names %s: %s", r.Kind, r.ID, local, r.Body)
			}
		}
	}
	if !strings.Contains(body.Objective, "[repo]/internal") {
		t.Errorf("objective %q, want the repo folder replaced", body.Objective)
	}

	// The repo with sync off pushed nothing, and commands for it fail.
	for _, r := range w.cloud.Records("tok-alice", "acme/site") {
		t.Errorf("acme/site has a record %s %s, but its sync is off", r.Kind, r.ID)
	}
	if code := b.call("POST", "/v1/cloud/commands", CloudCommandRequest{Repo: "acme/site", CommandPost: wire.CommandPost{Kind: wire.KindWork,
		ID: siteWork.ID, Action: wire.ActionWorkMessage, Args: json.RawMessage(`{"text":"hi"}`)}}, nil); code != http.StatusConflict {
		t.Errorf("a command in a repo bob does not sync: %d %s", code, b.lastBody)
	}

	// B answers A's question: it runs on A, and the first answer wins.
	answer := CloudCommandRequest{Repo: "acme/app", CommandPost: wire.CommandPost{Kind: wire.KindWork, ID: wk.ID, Action: wire.ActionWorkAnswer,
		Args: json.RawMessage(fmt.Sprintf(`{"entry":%d,"answers":{"Which store?":"SQLite"}}`, q.ID))}}
	if cmd := b.command(answer); cmd.Status != wire.StatusDone || cmd.Login != "bob" {
		t.Fatalf("answer: %+v", cmd)
	}
	if e, err := a.srv.store.GetEntry(q.ID); err != nil || e.ResolvedAt == nil {
		t.Fatalf("the question on alice's daemon: %+v %v", e, err)
	}
	waitFor(t, "the answered question leaves bob's copy", func() bool {
		for _, r := range b.records("acme/app", wire.KindWork) {
			if r.ID == wk.ID {
				var now cloudsync.WorkBody
				return json.Unmarshal(r.Body, &now) == nil && len(now.Questions) == 0
			}
		}
		return false
	})
	again := answer
	again.Args = json.RawMessage(fmt.Sprintf(`{"entry":%d,"text":"Postgres"}`, q.ID))
	if cmd := b.command(again); cmd.Status != wire.StatusRejected || !strings.Contains(cmd.Message, "already answered") {
		t.Errorf("a second answer: %+v", cmd)
	}

	// todo.update changes A's todo.
	done := CloudCommandRequest{Repo: "acme/app", CommandPost: wire.CommandPost{Kind: wire.KindTodo, ID: "todo-a", Action: wire.ActionTodoUpdate,
		Args: json.RawMessage(`{"title":"Write the cloud docs","done":true}`)}}
	if cmd := b.command(done); cmd.Status != wire.StatusDone {
		t.Fatalf("todo.update: %+v", cmd)
	}
	todos, _ := a.srv.store.ListTodos("app")
	if len(todos) != 1 || todos[0].Title != "Write the cloud docs" || !todos[0].Done {
		t.Errorf("alice's todo: %+v", todos)
	}

	// work.create runs on B's own machine, and the cloud refuses it for A's.
	create := CloudCommandRequest{Repo: "acme/app", CommandPost: wire.CommandPost{Kind: wire.KindMachine, ID: b.status().MachineID,
		Action: wire.ActionWorkCreate, Args: json.RawMessage(`{"kind":"errand","objective":"Tidy the README","title":"Tidy"}`)}}
	cmd := b.command(create)
	if cmd.Status != wire.StatusDone || cmd.WorkID == "" {
		t.Fatalf("work.create on bob's machine: %+v", cmd)
	}
	if sess, err := b.srv.store.GetSession(cmd.WorkID); err != nil || sess.Repo != "app" || sess.Name != "Tidy" {
		t.Errorf("bob's errand: %+v %v", sess, err)
	}
	// Starting it fetched origin, from the local bare copy.
	if out, err := exec.Command("git", "-C", b.app, "rev-parse", "--verify", "refs/remotes/origin/main").CombinedOutput(); err != nil {
		t.Errorf("the errand's fetch did not reach the local origin: %s", out)
	}
	create.ID = a.status().MachineID
	var refused wire.Error
	if code := b.call("POST", "/v1/cloud/commands", create, &refused); code != http.StatusForbidden || refused.Code != wire.CodeMachine {
		t.Errorf("work.create on alice's machine from bob: %d %s", code, b.lastBody)
	}

	// A turns sync off: its records leave the cloud and commands to them fail.
	var st cloudsync.Status
	a.want(http.StatusOK, "POST", "/v1/cloud/repos", CloudRepoRequest{Repo: "app", On: false}, &st)
	waitFor(t, "alice's records to leave bob's daemon", func() bool {
		for _, r := range b.records("acme/app", "") {
			if !r.Mine {
				return false
			}
		}
		return true
	})
	msg := CloudCommandRequest{Repo: "acme/app", CommandPost: wire.CommandPost{Kind: wire.KindWork, ID: wk.ID, Action: wire.ActionWorkMessage,
		Args: json.RawMessage(`{"text":"still there?"}`)}}
	if code := b.call("POST", "/v1/cloud/commands", msg, &refused); code != http.StatusNotFound || refused.Code != wire.CodeNotFound {
		t.Errorf("a command to alice's retired work: %d %s", code, b.lastBody)
	}
}

func TestCloudReconcilePushesAChangeWithNoEvent(t *testing.T) {
	w := newCloudWorld(t)
	a := w.newCloudDaemon("alice")
	waitFor(t, "alice's feed to open", func() bool { return a.status().Repos[0].Connected })
	// Written to the store directly: no bus event announces it.
	if err := a.srv.store.SaveTodo(store.Todo{ID: "quiet", Repo: "app", Title: "Quietly added", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the todo to reach the cloud", func() bool {
		for _, r := range w.cloud.Records("tok-alice", "acme/app") {
			if r.Kind == wire.KindTodo && r.ID == "quiet" {
				return true
			}
		}
		return false
	})
}

func TestCloudRoutesWithNoAgent(t *testing.T) {
	h := newHarness(t)
	for _, route := range [][2]string{{"GET", "/v1/cloud"}, {"POST", "/v1/cloud/signin"}, {"GET", "/v1/cloud/records"}, {"GET", "/v1/cloud/presence"}} {
		if code := h.call(route[0], route[1], nil, nil); code != http.StatusServiceUnavailable {
			t.Errorf("%s %s with no agent: %d", route[0], route[1], code)
		}
	}
}

func TestCloudSignInThroughTheRoutes(t *testing.T) {
	w := newCloudWorld(t)
	d := w.newCloudDaemon("")
	st := d.status()
	if st.URL != w.cloud.URL || st.SignedIn || len(st.Repos) != 2 || !st.Repos[0].On || st.Repos[1].On || st.Repos[0].Slug != "acme/app" {
		t.Errorf("status %+v", st)
	}
	d.want(http.StatusConflict, "POST", "/v1/cloud/signin/poll", nil, nil)
	d.want(http.StatusUnauthorized, "POST", "/v1/cloud/commands", CloudCommandRequest{Repo: "acme/app"}, nil)

	var in cloudsync.SignIn
	d.want(http.StatusOK, "POST", "/v1/cloud/signin", nil, &in)
	if in.UserCode == "" || in.Interval != 5 {
		t.Fatalf("sign-in %+v", in)
	}
	w.oauth.Approve(in.UserCode, "alice")
	var p cloudsync.SignInPoll
	d.want(http.StatusOK, "POST", "/v1/cloud/signin/poll", nil, &p)
	if p.Status != cloudsync.SignInPending || w.oauth.Requests("poll") != 0 {
		t.Errorf("a poll before the interval: %+v", p) // the daemon waits for the interval GitHub gave
	}
	d.ahead.Add(int64(5 * time.Second))
	d.want(http.StatusOK, "POST", "/v1/cloud/signin/poll", nil, &p)
	if p.Status != cloudsync.SignInDone || p.Login != "alice" {
		t.Fatalf("the poll after the interval: %+v", p)
	}
	waitFor(t, "the feed to open", func() bool { return d.status().Repos[0].Connected })
	if st := d.status(); !st.SignedIn || st.Login != "alice" || st.MachineID == "" || st.MachineName != "-mac" {
		t.Errorf("status after signing in %+v", st)
	}

	d.want(http.StatusOK, "POST", "/v1/cloud/signout", nil, &st)
	if st.SignedIn || st.Login != "" || st.Repos[0].Connected {
		t.Errorf("status after signing out %+v", st)
	}
}

func TestCloudRepoSwitch(t *testing.T) {
	w := newCloudWorld(t)
	d := w.newCloudDaemon("alice")
	lab := gitRepo(t)
	gitRemote(t, lab, "https://gitlab.com/acme/lab.git")
	cfg, _ := d.srv.store.LoadConfig()
	cfg.Repos = append(cfg.Repos, config.Repo{Name: "lab", Path: lab})
	if err := d.srv.store.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	d.want(http.StatusNotFound, "POST", "/v1/cloud/repos", CloudRepoRequest{Repo: "nope", On: true}, nil)
	d.want(http.StatusBadRequest, "POST", "/v1/cloud/repos", CloudRepoRequest{Repo: "lab", On: true}, nil)
	var st cloudsync.Status
	d.want(http.StatusOK, "POST", "/v1/cloud/repos", CloudRepoRequest{Repo: "site", On: true}, &st)
	if !st.Repos[1].On || st.Repos[2].Syncable || st.Repos[2].Reason == "" {
		t.Errorf("status %+v", st.Repos)
	}
	if cfg := d.config(); fmt.Sprint(cfg["cloud_repos"]) != "[app site]" {
		t.Errorf("cloud_repos %v", cfg["cloud_repos"])
	}
	d.want(http.StatusBadRequest, "POST", "/v1/cloud/commands", CloudCommandRequest{Repo: "not-a-slug"}, nil)
}

func TestCloudSignInNeedsACloudURL(t *testing.T) {
	w := newCloudWorld(t)
	d := w.newCloudDaemon("", func(o *cloudsync.Options) { o.URL = "" })
	d.want(http.StatusConflict, "POST", "/v1/cloud/signin", nil, nil)
	if n := w.oauth.Requests("device_code"); n != 0 {
		t.Errorf("GitHub was asked %d times with no cloud address", n)
	}
}

// The cloud address is fixed when Guild is built: the old cloud_url setting is refused and the
// address stays the same.
func TestCloudAddressCannotBeSet(t *testing.T) {
	w := newCloudWorld(t)
	d := w.newCloudDaemon("")
	d.want(http.StatusBadRequest, "POST", "/v1/settings", SettingRequest{Key: "cloud_url", Value: "https://evil.example"}, nil)
	if st := d.status(); st.URL != w.cloud.URL {
		t.Errorf("status url %q after setting cloud_url, want %q", st.URL, w.cloud.URL)
	}
	if _, ok := d.config()["cloud_url"]; ok {
		t.Error("the settings have a cloud_url")
	}
}

// downCloud is a cloud that fails every request, counting them.
func downCloud(t *testing.T) (*httptest.Server, *atomic.Int64) {
	t.Helper()
	var attempts atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(srv.Close)
	return srv, &attempts
}

func TestCloudOwnerChangesCutTheBackoffShort(t *testing.T) {
	w := newCloudWorld(t)
	down, attempts := downCloud(t)
	// A failed pass waits an hour before the next: only the owner's change can start one sooner.
	d := w.newCloudDaemon("alice", func(o *cloudsync.Options) { o.URL, o.RetryEvery = down.URL, time.Hour })
	waitFor(t, "a pass to fail on the down cloud", func() bool { return attempts.Load() >= 1 })
	before := attempts.Load()

	d.want(http.StatusOK, "POST", "/v1/cloud/repos", CloudRepoRequest{Repo: "site", On: true}, nil)
	waitFor(t, "turning a repo on to start a pass", func() bool { return attempts.Load() > before })

	// A cloud setting saved through the settings starts one too.
	before = attempts.Load()
	d.want(http.StatusOK, "POST", "/v1/settings", SettingRequest{Key: "cloud_repos", Value: "app"}, nil)
	waitFor(t, "a new cloud_repos to start a pass", func() bool { return attempts.Load() > before })
}

// hasRecord reports whether d mirrors the record of kind and id in acme/app.
func (d *cloudDaemon) hasRecord(kind, recordID string) bool {
	d.t.Helper()
	return slices.ContainsFunc(d.records("acme/app", kind), func(r cloudsync.MirroredRecord) bool { return r.ID == recordID })
}

// A teammate's session.forget forgets the closed errand on its Mac, and its record is deleted
// from the cloud, so it leaves History on every device; an open errand is refused and stays.
func TestCloudForgetDeletesTheErrandsRecord(t *testing.T) {
	w := newCloudWorld(t)
	a := w.newCloudDaemon("alice")
	saveSession(t, a.harness, store.Session{ID: "done", Name: "Tidy", Repo: "app", Status: "exited", Closed: true})
	saveSession(t, a.harness, store.Session{ID: "going", Name: "Fix", Repo: "app", Status: "idle"})
	b := w.newCloudDaemon("bob")
	waitFor(t, "alice's errands on bob's daemon", func() bool {
		return b.hasRecord(wire.KindSession, "done") && b.hasRecord(wire.KindSession, "going")
	})

	forget := func(sessionID string) wire.Command {
		return b.command(CloudCommandRequest{Repo: "acme/app", CommandPost: wire.CommandPost{Kind: wire.KindSession, ID: sessionID,
			Action: wire.ActionSessionForget, Args: json.RawMessage(`{}`)}})
	}
	if cmd := forget("going"); cmd.Status != wire.StatusRejected {
		t.Errorf("session.forget of an open errand: %+v", cmd)
	}
	if cmd := forget("done"); cmd.Status != wire.StatusDone {
		t.Fatalf("session.forget: %+v", cmd)
	}
	waitFor(t, "the forgotten errand leaves bob's daemon", func() bool { return !b.hasRecord(wire.KindSession, "done") })
	if _, err := a.srv.store.GetSession("done"); err == nil {
		t.Error("the errand is still in alice's History")
	}
	if !b.hasRecord(wire.KindSession, "going") {
		t.Error("the open errand left the cloud")
	}
}
