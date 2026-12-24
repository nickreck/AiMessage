// Package cloudsync is the daemon's side of Guild cloud sync. For each repo the owner turns sync
// on for, it pushes this Mac's records (commissions, sessions, todos) to the cloud service, mirrors
// every machine's records of the repo, and runs the commands teammates send to this Mac's items.
// It only ever calls cloud_url and GitHub; with no cloud_url it connects to nothing.
//
// The event bus loses events, so pushing never depends on them: each pass rebuilds the records'
// bodies from the store and pushes the ones whose hash differs from what was last pushed. Bus
// events and a timer only start a pass sooner.
package cloudsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/nickreck/guild/cloudapi/wire"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/store"
)

// EventType is the bus event the agent publishes when the mirror, a command, who is looking or the
// sign-in changes. Its data says what: {"repo","kind","id"} for a record, {"repo","command","status"}
// for a command result, {"repo","presence":"changed"} for who is looking at the repo's items (read
// it with Viewers), {"status":"changed"} for the sign-in and the repos synced.
const EventType = "cloud"

// Repo is a local repo that syncs: its name in the settings, its folder and its sync key.
type Repo struct {
	Name string
	Path string
	Slug string
}

// Snapshot is one record of this Mac as it is now: its kind, its id and its body (a WorkBody,
// SessionBody, TodoBody, ChatBody or MemoryBody), which the agent cleans before it is sent.
type Snapshot struct {
	Kind string
	ID   string
	Body any
	// Version is the version the record is written at; zero means the time it is pushed. A memory
	// record's is its updated_at, so of every machine's copy the cloud keeps the one edited last.
	Version int64
}

// Local is what the agent needs of the daemon.
type Local interface {
	// Snapshots returns the records of the repo this Mac syncs: its commissions and sessions (the
	// open ones, and the newest closed ones marked closed) and its todos.
	Snapshots(r Repo) ([]Snapshot, error)
	// Run carries out a command on one of this Mac's items in the repo, or a machine command
	// addressed to this Mac. It returns the id of the commission or session a work.create or a
	// todo.run started, and the ids a work.compare started, also when it failed after the first.
	// An error made by Reject is the item refusing (a question already answered); any other
	// error is a failure.
	Run(r Repo, c wire.Command) (workID string, err error)
	// Reply carries out a command that asks for a reply (wire.ReplyKind), as Run does, and returns
	// its answer: the JSON of the route that answers it. Its errors are Run's.
	Reply(r Repo, c wire.Command) (json.RawMessage, error)
	// Presence is what this Mac shows of the repo now: its own pushed items and teammates' items
	// on screen, each active when the owner typed or sent in it within the last minute. It is
	// sorted by kind and id, and holds at most wire.MaxPresenceItems.
	Presence(r Repo) []wire.PresenceItem
	UsageSource
}

// rejection is an item refusing a command.
type rejection struct{ err error }

func (r rejection) Error() string { return r.err.Error() }
func (r rejection) Unwrap() error { return r.err }

// Reject marks err as the item refusing a command, so its result is rejected, not failed.
func Reject(err error) error { return rejection{err} }

// IsRejected reports whether err is an item refusing a command, as Reject marks it.
func IsRejected(err error) bool { return errors.As(err, new(rejection)) }

// Options configures an Agent.
type Options struct {
	Store  store.API
	Bus    *events.Bus
	Tokens TokenStore
	Local  Local
	// Memory keeps the synced repos' project memory; nil syncs none.
	Memory Memory
	// HTTP sends every request; nil is a client with no overall timeout (each request but the
	// feed has its own).
	HTTP *http.Client
	// GitHubURL is where the device flow goes; empty means GitHubURL.
	GitHubURL string
	// DefaultURL is the cloud address that ships with Guild, used when cloud_url is empty; the
	// daemon passes config.DefaultCloudURL. Empty means none ships.
	DefaultURL string
	// MachineName is how this Mac is listed; empty means its host name.
	MachineName string
	// GuildHome and Home are folders no body may name; empty means paths.Home() and the user's
	// home folder.
	GuildHome, Home string
	// Now reads the time; nil means time.Now.
	Now func() time.Time
	// ReconcileEvery is how often a pass runs with nothing to wake it; zero means a minute.
	ReconcileEvery time.Duration
	// RetryEvery is the first wait before a lost feed reconnects (it doubles up to a minute), and
	// before a pass after a failed one (it doubles up to five minutes); zero means two seconds.
	RetryEvery time.Duration
	// FeedIdle is how long a feed may be silent (the cloud pings every 15s) before it is taken for
	// lost; zero means 45 seconds.
	FeedIdle time.Duration
	// PresenceEvery is how often a connected feed reads Local.Presence and tells the cloud when it
	// changed; zero means five seconds.
	PresenceEvery time.Duration
	// After is the timer of every wait between passes, before a feed reconnects and between
	// presence reads; nil means time.After.
	After func(time.Duration) <-chan time.Time
	// TelemetryEvery is how often a signed-in pass sends the usage report; zero means five
	// minutes.
	TelemetryEvery time.Duration
	// OSVersion reads the macOS version for the usage report; nil means sw_vers, run once.
	OSVersion func() string
	// Estimates builds the cost records sent with the usage report; nil sends none.
	Estimates EstimateSource
}

// Agent keeps this Mac's synced repos in step with the cloud. Start it once; Stop it before the
// store closes.
type Agent struct {
	o Options

	passMu sync.Mutex // one pass (push, bind, retire) at a time
	tokMu  sync.Mutex // one token renewal at a time
	idMu   sync.Mutex // one machine id made at a time

	feedsMu sync.Mutex
	feeds   map[string]*feed // slug → its running feed

	stateMu  sync.Mutex
	bound    string                   // the machine binding last sent, "" to send it again
	repoErr  map[string]string        // slug → why its last pass or feed failed
	lastErr  string                   // why the last pass failed as a whole
	signIn   *DeviceCode              // a device flow in progress
	nextPoll time.Time                // when GitHub may be asked about it again
	presence map[string][]wire.Viewer // slug → who else is looking at its items

	telemetry telemetryState // under stateMu
	estimates estimatesState // under stateMu

	wake      chan struct{} // Wake: a local change
	kick      chan struct{} // Kick: the owner's change
	quit      chan struct{}
	done      chan struct{}
	startOnce sync.Once
	stopOnce  sync.Once
}

// New returns an agent; it does nothing until Start.
func New(o Options) *Agent {
	if o.HTTP == nil {
		o.HTTP = &http.Client{}
	}
	if o.GitHubURL == "" {
		o.GitHubURL = GitHubURL
	}
	if o.MachineName == "" {
		o.MachineName, _ = os.Hostname()
	}
	if o.GuildHome == "" {
		o.GuildHome = paths.Home()
	}
	if o.Home == "" {
		o.Home, _ = os.UserHomeDir()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.ReconcileEvery <= 0 {
		o.ReconcileEvery = time.Minute
	}
	if o.RetryEvery <= 0 {
		o.RetryEvery = 2 * time.Second
	}
	if o.FeedIdle <= 0 {
		o.FeedIdle = 45 * time.Second
	}
	if o.PresenceEvery <= 0 {
		o.PresenceEvery = 5 * time.Second
	}
	if o.After == nil {
		o.After = time.After
	}
	if o.TelemetryEvery <= 0 {
		o.TelemetryEvery = 5 * time.Minute
	}
	if o.OSVersion == nil {
		o.OSVersion = sync.OnceValue(macOSVersion)
	}
	return &Agent{o: o, feeds: map[string]*feed{}, repoErr: map[string]string{}, presence: map[string][]wire.Viewer{},
		wake: make(chan struct{}, 1), kick: make(chan struct{}, 1), quit: make(chan struct{}), done: make(chan struct{})}
}

// Start runs passes until Stop: at once, after every bus event but its own, and every
// ReconcileEvery.
func (a *Agent) Start() {
	a.startOnce.Do(func() {
		if a.o.Bus != nil {
			ch, unsub := a.o.Bus.Subscribe()
			go func() {
				<-a.quit
				unsub()
			}()
			go func() {
				for ev := range ch {
					if ev.Type != EventType {
						a.Wake()
					}
				}
			}()
		}
		go a.loop()
	})
}

// Stop ends the passes and the feeds and waits for them.
func (a *Agent) Stop() {
	a.stopOnce.Do(func() { close(a.quit) })
	a.startOnce.Do(func() { close(a.done) }) // never started: there is no loop to wait for
	<-a.done
	a.stopFeeds(func(string) bool { return true })
}

// Wake asks for a pass soon: something local changed. A pass that failed is not retried sooner
// for it; the backoff runs out first.
func (a *Agent) Wake() {
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Kick asks for a pass now: the owner changed what to sync (signed in or out, a repo turned on or
// off, the cloud address). It cuts a backoff short and starts it afresh.
func (a *Agent) Kick() {
	select {
	case a.kick <- struct{}{}:
	default:
	}
}

// minGap is the least time between two passes, so a burst of events makes one pass.
const minGap = time.Second

// maxPassBackoff is the longest wait after failed passes before the next is tried.
const maxPassBackoff = 5 * time.Minute

func (a *Agent) loop() {
	defer close(a.done)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-a.quit
		cancel()
	}()
	tick := time.NewTicker(a.o.ReconcileEvery)
	defer tick.Stop()
	gap := min(minGap, a.o.ReconcileEvery)
	logged := ""              // the failure last logged: a cloud that stays down is logged once, not every pass
	var backoff time.Duration // the wait after the last failed pass; 0 after one that succeeded
	for {
		err := a.Sync(ctx)
		switch {
		case ctx.Err() != nil:
		case err != nil && err.Error() != logged:
			slog.Warn("cloud sync pass failed", "err", err)
			logged = err.Error()
		case err == nil && logged != "":
			slog.Info("cloud sync passes again")
			logged = ""
		}
		if err != nil {
			// A failing cloud is not asked again on every event: wakes and ticks wait out a
			// backoff that doubles while passes keep failing. Only a Kick cuts it short.
			backoff = min(max(2*backoff, a.o.RetryEvery), maxPassBackoff)
			select {
			case <-a.quit:
				return
			case <-a.kick:
				backoff = 0 // the owner changed what to sync: start afresh
			case <-a.o.After(backoff):
			}
			select { // the wakes that came during the backoff are this pass's
			case <-a.wake:
			default:
			}
			continue
		}
		backoff = 0
		select {
		case <-a.quit:
			return
		case <-a.kick:
			continue // the owner is waiting: no gap
		case <-a.wake:
		case <-tick.C:
		}
		if !a.wait(gap) { // let a burst of wakes settle into one pass
			return
		}
	}
}

// wait waits d on the agent's timer, and reports false when the agent stops first.
func (a *Agent) wait(d time.Duration) bool {
	select {
	case <-a.quit:
		return false
	case <-a.o.After(d):
		return true
	}
}

// Sync runs one pass: with a cloud_url and a sign-in, it binds this Mac to the repos it syncs,
// keeps a feed open for each, imports teammates' memory, pushes what changed and retires the repos
// turned off. Without a cloud_url or a sign-in it connects to nothing; it only keeps the shared
// memory rules to the repos that sync.
func (a *Agent) Sync(ctx context.Context) error {
	a.passMu.Lock()
	defer a.passMu.Unlock()
	cfg, err := a.o.Store.LoadConfig()
	if err != nil {
		return err
	}
	if _, signedIn, err := a.o.Tokens.Load(); a.address(cfg) == "" || !signedIn || err != nil {
		a.stopFeeds(func(string) bool { return true })
		// The shared memory rules follow cloud_repos, as every shared setting does (SharedFor).
		return errors.Join(err, a.applyMemoryRules(a.syncedRepos(cfg)))
	}
	c := a.client(a.address(cfg))
	machine, err := a.machineID()
	if err != nil {
		return err
	}
	repos := a.syncedRepos(cfg)
	if err := a.bind(ctx, c, machine, repos); err != nil {
		a.setErr(err)
		return err
	}
	a.setErr(nil)
	a.sendTelemetry(ctx, c, cfg, machine, len(repos))
	a.sendEstimates(ctx, c, machine)
	a.runFeeds(a.address(cfg), c, machine, repos)
	errs := []error{a.applyMemoryRules(repos)}
	for _, r := range repos {
		err := errors.Join(a.importMemory(r), a.push(ctx, c, machine, r))
		a.setRepoErr(r.Slug, err)
		errs = append(errs, err)
	}
	errs = append(errs, a.retireOthers(ctx, c, machine, repos))
	return errors.Join(errs...)
}

// syncedRepos are the repos of cloud_repos that exist and have a github.com origin, one per slug
// (the first listed wins). A repo that cannot sync is logged and noted in its status.
func (a *Agent) syncedRepos(cfg config.Config) []Repo {
	repos, skipped := a.resolveRepos(cfg)
	for _, s := range skipped {
		slog.Warn(s.why, s.attrs...)
	}
	return repos
}

// skippedRepo is a repo of cloud_repos that does not sync: the warning that says why, and its
// attributes.
type skippedRepo struct {
	why   string
	attrs []any
}

// resolveRepos is syncedRepos without the logging: the repos that sync, and those skipped.
func (a *Agent) resolveRepos(cfg config.Config) ([]Repo, []skippedRepo) {
	var out []Repo
	var skipped []skippedRepo
	seen := map[string]bool{}
	for _, r := range cfg.Repos {
		if !a.syncs(cfg, r.Name) {
			continue
		}
		slug, err := RepoSlug(r.Path)
		switch {
		case err != nil:
			skipped = append(skipped, skippedRepo{"cloud sync is on for a repo that cannot sync", []any{"repo", r.Name, "err", err}})
		case seen[slug]:
			skipped = append(skipped, skippedRepo{"two repos sync the same GitHub repo; only the first is synced", []any{"repo", r.Name, "slug", slug}})
		default:
			seen[slug] = true
			out = append(out, Repo{Name: r.Name, Path: r.Path, Slug: slug})
		}
	}
	return out, skipped
}

func slugsOf(repos []Repo) []string {
	out := make([]string, len(repos))
	for i, r := range repos {
		out[i] = r.Slug
	}
	return out
}

// client is the cloud client of base, signed in with the stored token.
func (a *Agent) client(base string) *client {
	return &client{base: base, http: a.o.HTTP, token: a.accessToken}
}

// accessToken returns the token to call the cloud with, renewed first when it has expired (or
// will within a minute) or when failed is the token the cloud just refused. A token another call
// renewed in the meantime is used as it is.
func (a *Agent) accessToken(ctx context.Context, failed string) (string, error) {
	a.tokMu.Lock()
	defer a.tokMu.Unlock()
	t, ok, err := a.o.Tokens.Load()
	switch {
	case err != nil:
		return "", err
	case !ok:
		return "", ErrSignedOut
	}
	now := a.o.Now()
	if !t.expired(now, time.Minute) && (failed == "" || failed != t.AccessToken) {
		return t.AccessToken, nil
	}
	if !t.canRefresh(now) {
		return "", fmt.Errorf("%w: the sign-in has expired", ErrSignedOut)
	}
	cfg, err := a.o.Store.LoadConfig()
	if err != nil {
		return "", err
	}
	nt, err := a.gitHub(cfg).refresh(ctx, t.RefreshToken)
	if err != nil {
		return "", err
	}
	if nt.RefreshToken == "" { // GitHub kept the refresh token as it was
		nt.RefreshToken, nt.RefreshExpiresAt = t.RefreshToken, t.RefreshExpiresAt
	}
	if err := a.o.Tokens.Save(nt); err != nil {
		return "", err
	}
	return nt.AccessToken, nil
}

// kv keys of the agent's own state.
const (
	machineKey = "cloud:machine_id"
	loginKey   = "cloud:login"
)

// machineID is this Mac's id in the cloud, made on first use.
func (a *Agent) machineID() (string, error) {
	a.idMu.Lock()
	defer a.idMu.Unlock()
	m, ok, err := a.o.Store.KVGet(machineKey)
	if err != nil || ok {
		return m, err
	}
	m = id.New()
	return m, a.o.Store.KVSet(machineKey, m)
}

// bind tells the cloud this Mac is the signed-in account's and which repos it syncs, when that
// changed since it last did. A machine id bound to another account (someone else signed in on this
// Mac) is replaced by a new one, and what was pushed under the old one is forgotten.
func (a *Agent) bind(ctx context.Context, c *client, machine string, repos []Repo) error {
	key := fmt.Sprint(c.base, "|", machine, "|", slugsOf(repos))
	a.stateMu.Lock()
	same := a.bound == key
	a.stateMu.Unlock()
	if same {
		return nil
	}
	err := c.bindMachine(ctx, wire.MachineBind{MachineID: machine, Name: a.o.MachineName, Repos: slugsOf(repos)})
	if isCode(err, wire.CodeMachine) {
		slog.Info("cloud machine id belongs to another account; taking a new one")
		if err := a.forgetAll(); err != nil {
			return err
		}
		if err := a.o.Store.KVSet(machineKey, id.New()); err != nil {
			return err
		}
		return fmt.Errorf("this Mac was signed in to the cloud with another account; it syncs afresh on the next pass")
	}
	if err != nil {
		return err
	}
	if login, _, _ := a.o.Store.KVGet(loginKey); login == "" {
		if me, err := c.me(ctx); err == nil {
			_ = a.o.Store.KVSet(loginKey, me.Login)
		}
	}
	a.stateMu.Lock()
	a.bound = key
	a.stateMu.Unlock()
	return nil
}

// forgetAll drops the mirror, the pushed versions and the cursors of every repo.
func (a *Agent) forgetAll() error {
	a.stopFeeds(func(string) bool { return true })
	slugs, err := a.o.Store.CloudRepos()
	if err != nil {
		return err
	}
	for _, slug := range slugs {
		if err := a.o.Store.ForgetCloudRepo(slug); err != nil {
			return err
		}
	}
	return nil
}

func (a *Agent) setErr(err error) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	a.lastErr = errText(err)
}

func (a *Agent) setRepoErr(slug string, err error) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if err == nil {
		delete(a.repoErr, slug)
		return
	}
	a.repoErr[slug] = err.Error()
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// publish tells the bus what changed.
func (a *Agent) publish(data map[string]string) {
	if a.o.Bus != nil {
		a.o.Bus.Publish(events.Event{Type: EventType, Data: data})
	}
}

// address is the cloud to use: cloud_url, else the address shipped with Guild. Empty means none.
func (a *Agent) address(cfg config.Config) string { return cfg.CloudAddressWith(a.o.DefaultURL) }

// syncs reports whether the repo named name is synced with the cloud.
func (a *Agent) syncs(cfg config.Config, name string) bool {
	return cfg.CloudSyncsWith(a.o.DefaultURL, name)
}
