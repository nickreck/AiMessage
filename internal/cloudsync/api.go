package cloudsync

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nickreck/guild/internal/cloud/ghauth"
	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/id"
	"github.com/nickreck/guild/internal/store"
)

// ErrNoURL: there is no cloud address (cloud_url is empty and none ships with Guild yet), so there is
// nothing to connect to.
var ErrNoURL = errors.New("set the cloud address (cloud_url) first")

// ErrNoSignIn: a sign-in poll with no sign-in started.
var ErrNoSignIn = errors.New("no sign-in is in progress; start one")

// ErrNotSynced: a command or record for a repo this Mac does not sync.
var ErrNotSynced = errors.New("cloud sync is off for this repo on this Mac")

// ErrUnknownRepo: a repo name the settings do not have.
var ErrUnknownRepo = errors.New("no such repo")

// ErrCannotSync: a repo without a github.com origin, which sync cannot be turned on for, or a
// repo slug that is not one.
var ErrCannotSync = errors.New("this repo cannot sync")

// Status is the state of cloud sync, as GET /v1/cloud shows it.
type Status struct {
	// URL is the cloud this Mac uses: cloud_url, else the address shipped with Guild. Empty means
	// there is none and nothing connects.
	URL string `json:"url"`
	// Custom is true when cloud_url overrides the shipped address.
	Custom    bool   `json:"custom"`
	SignedIn  bool   `json:"signed_in"`
	Login     string `json:"login,omitempty"`
	MachineID string `json:"machine_id,omitempty"`
	// MachineName is how this Mac is listed to the signed-in account's other devices.
	MachineName string `json:"machine_name"`
	// SignIn is the device flow in progress, if any.
	SignIn *SignIn `json:"sign_in,omitempty"`
	// Error is why the last pass failed, if it did.
	Error string       `json:"error,omitempty"`
	Repos []RepoStatus `json:"repos"`
}

// RepoStatus is one local repo's sync.
type RepoStatus struct {
	Name string `json:"name"`
	// Slug is the GitHub repo it syncs as ("owner/repo"), empty when it cannot sync.
	Slug string `json:"slug,omitempty"`
	// Syncable is whether the repo has a github.com origin; Reason says why not.
	Syncable bool   `json:"syncable"`
	Reason   string `json:"reason,omitempty"`
	// On is whether sync is turned on for it (cloud_repos); Connected whether its feed is open.
	On        bool   `json:"on"`
	Connected bool   `json:"connected"`
	Error     string `json:"error,omitempty"`
}

// SignIn is a device flow in progress: the code to enter at the address.
type SignIn struct {
	UserCode        string    `json:"user_code"`
	VerificationURI string    `json:"verification_uri"`
	ExpiresAt       time.Time `json:"expires_at"`
	// Interval is how many seconds to wait between polls.
	Interval int `json:"interval"`
}

// Sign-in poll outcomes.
const (
	SignInPending  = "pending"
	SignInDone     = "signed_in"
	SignInExpired  = "expired"
	SignInDenied   = "denied"
	SignInNotFound = "none"
)

// SignInPoll is the answer to one poll of a sign-in.
type SignInPoll struct {
	Status string `json:"status"`
	Login  string `json:"login,omitempty"`
	// Interval is how many seconds to wait before polling again.
	Interval int `json:"interval,omitempty"`
}

// Status reports the sync state. It reads the repos' origins but calls nothing remote.
func (a *Agent) Status() (Status, error) {
	cfg, err := a.o.Store.LoadConfig()
	if err != nil {
		return Status{}, err
	}
	_, signedIn, err := a.o.Tokens.Load()
	if err != nil {
		return Status{}, err
	}
	st := Status{URL: a.address(cfg), Custom: cfg.CloudURL != "", SignedIn: signedIn, MachineName: a.o.MachineName, Repos: []RepoStatus{}}
	if signedIn {
		st.Login, _, _ = a.o.Store.KVGet(loginKey)
	}
	st.MachineID, _, _ = a.o.Store.KVGet(machineKey)
	a.feedsMu.Lock()
	feeds := map[string]*feed{}
	for slug, f := range a.feeds {
		feeds[slug] = f
	}
	a.feedsMu.Unlock()
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if a.signIn != nil {
		st.SignIn = signInOf(*a.signIn)
	}
	st.Error = a.lastErr
	for _, r := range cfg.Repos {
		rs := RepoStatus{Name: r.Name, On: a.syncs(cfg, r.Name)}
		if slug, err := RepoSlug(r.Path); err != nil {
			rs.Reason = err.Error()
		} else {
			rs.Slug, rs.Syncable = slug, true
			rs.Error = a.repoErr[slug]
			if f := feeds[slug]; f != nil && rs.On {
				rs.Connected = f.connected
			}
		}
		st.Repos = append(st.Repos, rs)
	}
	return st, nil
}

func signInOf(dc DeviceCode) *SignIn {
	return &SignIn{UserCode: dc.UserCode, VerificationURI: dc.VerificationURI, ExpiresAt: dc.ExpiresAt, Interval: int(dc.Interval / time.Second)}
}

// StartSignIn starts GitHub's device flow; the owner enters the code it returns on GitHub, and
// PollSignIn then finishes the sign-in. It needs a cloud_url: without one nothing connects.
func (a *Agent) StartSignIn(ctx context.Context) (SignIn, error) {
	cfg, err := a.o.Store.LoadConfig()
	if err != nil {
		return SignIn{}, err
	}
	if a.address(cfg) == "" {
		return SignIn{}, ErrNoURL
	}
	dc, err := a.gitHub(cfg).start(ctx)
	if err != nil {
		return SignIn{}, err
	}
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	a.signIn, a.nextPoll = &dc, a.o.Now().Add(dc.Interval)
	return *signInOf(dc), nil
}

// PollSignIn asks GitHub once whether the code was entered, no sooner than GitHub allows (an early
// poll is answered pending without asking). Once it was, the token is saved and syncing starts.
func (a *Agent) PollSignIn(ctx context.Context) (SignInPoll, error) {
	a.stateMu.Lock()
	cur, next := a.signIn, a.nextPoll
	var flow DeviceCode
	if cur != nil {
		flow = *cur // pollAgain changes the interval under the lock
	}
	a.stateMu.Unlock()
	if cur == nil {
		return SignInPoll{Status: SignInNotFound}, ErrNoSignIn
	}
	dc := &flow
	now := a.o.Now()
	interval := int(dc.Interval / time.Second)
	switch {
	case !now.Before(dc.ExpiresAt):
		a.endSignIn(cur)
		return SignInPoll{Status: SignInExpired}, nil
	case now.Before(next):
		return SignInPoll{Status: SignInPending, Interval: interval}, nil
	}
	cfg, err := a.o.Store.LoadConfig()
	if err != nil {
		return SignInPoll{}, err
	}
	p, err := a.gitHub(cfg).poll(ctx, dc.DeviceCode)
	if err != nil {
		return SignInPoll{}, err
	}
	switch p.Status {
	case ghauth.DevicePending:
		a.pollAgain(cur, dc.Interval)
		return SignInPoll{Status: SignInPending, Interval: interval}, nil
	case ghauth.DeviceSlowDown:
		slow := max(p.Interval, minPollInterval)
		a.pollAgain(cur, slow)
		return SignInPoll{Status: SignInPending, Interval: int(slow / time.Second)}, nil
	case ghauth.DeviceExpired:
		a.endSignIn(cur)
		return SignInPoll{Status: SignInExpired}, nil
	case ghauth.DeviceDenied:
		a.endSignIn(cur)
		return SignInPoll{Status: SignInDenied}, nil
	}
	if err := a.o.Tokens.Save(tokenOf(p.Token)); err != nil {
		return SignInPoll{}, err
	}
	a.endSignIn(cur)
	_ = a.o.Store.KVSet(loginKey, "") // learnt again from the cloud
	login := ""
	if a.address(cfg) != "" {
		if me, err := a.client(a.address(cfg)).me(ctx); err == nil {
			login = me.Login
			_ = a.o.Store.KVSet(loginKey, login)
		}
	}
	a.resetBinding()
	a.publish(map[string]string{"status": "changed"})
	a.Kick()
	return SignInPoll{Status: SignInDone, Login: login}, nil
}

// pollAgain records the device flow's interval and when it may be polled next.
func (a *Agent) pollAgain(dc *DeviceCode, interval time.Duration) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if a.signIn == dc {
		dc.Interval = interval
		a.nextPoll = a.o.Now().Add(interval)
	}
}

// endSignIn forgets the device flow dc, unless another sign-in has replaced it.
func (a *Agent) endSignIn(dc *DeviceCode) {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if a.signIn == dc {
		a.signIn = nil
	}
}

func (a *Agent) resetBinding() {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	a.bound = ""
}

// SignOut removes the tokens from the Keychain, closes the feeds and forgets the mirror; this
// Mac keeps its machine id, so signing in again with the same account keeps its records.
func (a *Agent) SignOut() error {
	a.passMu.Lock()
	defer a.passMu.Unlock()
	if err := a.o.Tokens.Clear(); err != nil {
		return err
	}
	a.stateMu.Lock()
	a.signIn, a.bound, a.lastErr = nil, "", ""
	a.repoErr = map[string]string{}
	a.stateMu.Unlock()
	if err := a.o.Store.KVSet(loginKey, ""); err != nil {
		return err
	}
	if err := a.forgetAll(); err != nil {
		return err
	}
	a.publish(map[string]string{"status": "changed"})
	a.Kick() // a pass with no sign-in connects to nothing and ends the backoff
	return nil
}

// SetRepo turns sync on or off for the repo named name. Only a repo with a github.com origin can
// sync. The next pass, which starts at once (even during a backoff), opens its feed and pushes its records, or deletes them
// from the cloud and forgets the mirror.
func (a *Agent) SetRepo(name string, on bool) error {
	cfg, err := a.o.Store.LoadConfig()
	if err != nil {
		return err
	}
	i := -1
	for j, r := range cfg.Repos {
		if r.Name == name {
			i = j
		}
	}
	if i < 0 {
		return fmt.Errorf("%w %q", ErrUnknownRepo, name)
	}
	if _, err := RepoSlug(cfg.Repos[i].Path); on && err != nil {
		return fmt.Errorf("%w: %v", ErrCannotSync, err)
	}
	repos := make([]string, 0, len(cfg.CloudRepos)+1)
	for _, n := range cfg.CloudRepos {
		if n != name {
			repos = append(repos, n)
		}
	}
	if on {
		repos = append(repos, name)
	}
	cfg.CloudRepos = repos
	if err := a.o.Store.SaveConfig(cfg); err != nil {
		return err
	}
	a.publish(map[string]string{"status": "changed"})
	a.Kick()
	return nil
}

// Records lists the mirrored records that are not deleted, of the repo slug and kind when set.
// Mine marks this Mac's own.
func (a *Agent) Records(slug, kind string) ([]MirroredRecord, error) {
	recs, err := a.o.Store.CloudRecords(slug, kind)
	if err != nil {
		return nil, err
	}
	machine, _, err := a.o.Store.KVGet(machineKey)
	if err != nil {
		return nil, err
	}
	out := make([]MirroredRecord, len(recs))
	for i, r := range recs {
		out[i] = MirroredRecord{CloudRecord: r, Mine: r.MachineID == machine}
	}
	return out, nil
}

// SendCommand sends a command to the machine that owns its target, in a repo this Mac syncs. An
// empty idempotency key gets a new one.
func (a *Agent) SendCommand(ctx context.Context, slug string, post wire.CommandPost) (wire.Command, error) {
	c, err := a.syncedClient(slug)
	if err != nil {
		return wire.Command{}, err
	}
	if post.IdemKey == "" {
		post.IdemKey = id.New()
	}
	return c.sendCommand(ctx, slug, post)
}

// Command reads a command and its result, in a repo this Mac syncs.
func (a *Agent) Command(ctx context.Context, slug, cid string) (wire.Command, error) {
	c, err := a.syncedClient(slug)
	if err != nil {
		return wire.Command{}, err
	}
	return c.command(ctx, slug, cid)
}

// syncedClient is the cloud client, when the slug is a repo this Mac syncs.
func (a *Agent) syncedClient(slug string) (*client, error) {
	slug, err := wire.ParseSlug(slug)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCannotSync, err)
	}
	cfg, err := a.o.Store.LoadConfig()
	if err != nil {
		return nil, err
	}
	if a.address(cfg) == "" {
		return nil, ErrNoURL
	}
	if !containsSlug(a.syncedRepos(cfg), slug) {
		return nil, fmt.Errorf("%w (%s)", ErrNotSynced, slug)
	}
	return a.client(a.address(cfg)), nil
}

// MirroredRecord is a record of the mirror, marked when it is this Mac's.
type MirroredRecord struct {
	store.CloudRecord
	Mine bool `json:"mine"`
}
