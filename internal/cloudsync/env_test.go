//go:build integration

package cloudsync

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/cloudtest"
	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/cloudsync/cloudsynctest"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/store"
)

const (
	appSlug  = "acme/app"
	siteSlug = "acme/site"
	// testOSVersion is the macOS version every test Mac reports; no test runs sw_vers.
	testOSVersion = "15.2"
)

// fakeLocal is the daemon side of an agent: snapshots set by the test, and commands recorded and
// answered by result, or by reply for those that ask for a reply.
type fakeLocal struct {
	mu     sync.Mutex
	snaps  map[string][]Snapshot // slug → records
	runs   []wire.Command
	result func(wire.Command) (string, error)
	reply  func(wire.Command) (json.RawMessage, error)
	shown  map[string][]wire.PresenceItem // slug → what is on screen
	counts UsageCounts
}

func (f *fakeLocal) Snapshots(r Repo) ([]Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Snapshot(nil), f.snaps[r.Slug]...), nil
}

func (f *fakeLocal) Run(r Repo, c wire.Command) (string, error) {
	f.mu.Lock()
	f.runs = append(f.runs, c)
	result := f.result
	f.mu.Unlock()
	if result == nil {
		return "", nil
	}
	return result(c)
}

func (f *fakeLocal) Reply(r Repo, c wire.Command) (json.RawMessage, error) {
	f.mu.Lock()
	f.runs = append(f.runs, c)
	reply := f.reply
	f.mu.Unlock()
	if reply == nil {
		return json.RawMessage(`{}`), nil
	}
	return reply(c)
}

func (f *fakeLocal) Presence(r Repo) []wire.PresenceItem {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]wire.PresenceItem(nil), f.shown[r.Slug]...)
}

func (f *fakeLocal) UsageCounts(time.Time) (UsageCounts, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.counts, nil
}

// show sets what is on screen of the repo.
func (f *fakeLocal) show(slug string, items ...wire.PresenceItem) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.shown == nil {
		f.shown = map[string][]wire.PresenceItem{}
	}
	f.shown[slug] = items
}

func (f *fakeLocal) set(slug string, snaps ...Snapshot) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.snaps[slug] = snaps
}

func (f *fakeLocal) ran() []wire.Command {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]wire.Command(nil), f.runs...)
}

// world is a cloud, GitHub's OAuth and the Macs signed in to it.
type world struct {
	t     *testing.T
	cloud *cloudsynctest.Cloud
	oauth *cloudsynctest.OAuth
	ids   map[string]int64
}

func newWorld(t *testing.T) *world {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GUILD_HOME", filepath.Join(home, ".guild"))
	t.Setenv("GIT_ALLOW_PROTOCOL", "file") // the repos name github.com origins; git must never fetch them
	w := &world{t: t, cloud: cloudsynctest.NewCloud(t, 100*time.Millisecond), ids: map[string]int64{"alice": 1, "bob": 2}}
	w.oauth = cloudsynctest.NewOAuth(t, 8*3600, func(access, login string) { w.user(access, login) })
	return w
}

// user makes token a valid token of login, with write access to acme/app and acme/site.
func (w *world) user(token, login string) {
	w.cloud.User(token, login, w.ids[login], cloudtest.Write, appSlug, siteSlug)
}

// mac is one daemon's agent and what it runs on.
type mac struct {
	*Agent
	t      *testing.T
	st     *store.Store
	local  *fakeLocal
	tokens *MemTokens
	bus    *events.Bus
	clock  atomic.Int64 // how far the agent's clock is ahead of the real one
	app    string       // the folder of the repo "app" (origin acme/app)
}

// newMac makes a Mac with the repos app (acme/app, synced) and site (acme/site, not synced),
// signed in as login when login is set. It is not started.
func (w *world) newMac(login string) *mac {
	t := w.t
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "guild.db"))
	if err != nil {
		t.Fatal(err)
	}
	m := &mac{t: t, st: st, local: &fakeLocal{snaps: map[string][]Snapshot{}}, tokens: &MemTokens{}, bus: events.New()}
	m.app = gitInit(t, "https://github.com/Acme/App.git")
	cfg := config.Default()
	cfg.CloudURL = w.cloud.URL
	cfg.Repos = []config.Repo{{Name: "app", Path: m.app}, {Name: "site", Path: gitInit(t, "git@github.com:acme/site.git")}}
	cfg.CloudRepos = []string{"app"}
	if err := st.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	if login != "" {
		tok := "tok-" + login + "-" + t.Name()
		w.user(tok, login)
		if err := m.tokens.Save(Token{AccessToken: tok}); err != nil {
			t.Fatal(err)
		}
	}
	m.Agent = New(Options{Store: st, Bus: m.bus, Tokens: m.tokens, Local: m.local, GitHubURL: w.oauth.URL, MachineName: login + "-mac",
		GuildHome: filepath.Join(t.TempDir(), ".guild"), Home: t.TempDir(),
		Now:            func() time.Time { return time.Now().Add(time.Duration(m.clock.Load())) },
		ReconcileEvery: 100 * time.Millisecond, RetryEvery: 20 * time.Millisecond, FeedIdle: 5 * time.Second,
		OSVersion: func() string { return testOSVersion }})
	t.Cleanup(func() {
		m.Stop()
		_ = st.Close()
	})
	return m
}

// advance moves the agent's clock forward.
func (m *mac) advance(d time.Duration) { m.clock.Add(int64(d)) }

func (m *mac) config(change func(*config.Config)) {
	m.t.Helper()
	cfg, err := m.st.LoadConfig()
	if err != nil {
		m.t.Fatal(err)
	}
	change(&cfg)
	if err := m.st.SaveConfig(cfg); err != nil {
		m.t.Fatal(err)
	}
}

// sync runs one pass and fails the test on an error.
func (m *mac) sync() {
	m.t.Helper()
	if err := m.Sync(context.Background()); err != nil {
		m.t.Fatalf("sync: %v", err)
	}
}

// token is the access token the Mac holds.
func (m *mac) token() string {
	m.t.Helper()
	tok, ok, err := m.tokens.Load()
	if err != nil || !ok {
		m.t.Fatalf("no token: %v", err)
	}
	return tok.AccessToken
}

// cloudRecord is the record the cloud holds of kind and id in acme/app, as m sees it.
func (w *world) cloudRecord(m *mac, kind, id string) (wire.Record, bool) {
	for _, r := range w.cloud.Records(m.token(), appSlug) {
		if r.Kind == kind && r.ID == id {
			return r, true
		}
	}
	return wire.Record{}, false
}

// title reads the title of a record's body.
func title(r wire.Record) string {
	var b struct {
		Title string `json:"title"`
	}
	_ = json.Unmarshal(r.Body, &b)
	return b.Title
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	cloudtest.WaitUntil(t, what, ok)
}
