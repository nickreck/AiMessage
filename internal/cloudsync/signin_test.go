//go:build integration

package cloudsync

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/wire"
	"github.com/nickreck/guild/internal/config"
)

func TestNothingConnectsWithoutACloudURL(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("alice")
	m.config(func(c *config.Config) { c.CloudURL = "" })
	m.local.set(appSlug, Snapshot{Kind: wire.KindTodo, ID: "t1", Body: TodoBody{ID: "t1", Title: "x"}})
	ctx := context.Background()

	m.sync()
	if _, err := m.StartSignIn(ctx); !errors.Is(err, ErrNoURL) {
		t.Errorf("sign-in without a cloud_url: %v", err)
	}
	if _, err := m.SendCommand(ctx, appSlug, wire.CommandPost{Kind: wire.KindTodo, ID: "t1", Action: wire.ActionTodoUpdate}); !errors.Is(err, ErrNoURL) {
		t.Errorf("a command without a cloud_url: %v", err)
	}
	if _, err := m.Command(ctx, appSlug, "c1"); !errors.Is(err, ErrNoURL) {
		t.Errorf("a command read without a cloud_url: %v", err)
	}
	m.Start()
	m.Wake()
	m.sync() // a pass of its own, after the loop's first
	if n := w.cloud.GitHub.Requests(); n != 0 {
		t.Errorf("the cloud was called %d times", n)
	}
	if n := w.oauth.Requests("device_code") + w.oauth.Requests("poll") + w.oauth.Requests("refresh"); n != 0 {
		t.Errorf("GitHub's OAuth was called %d times", n)
	}
	st, err := m.Status()
	if err != nil || st.URL != "" || st.Repos[0].Connected {
		t.Errorf("status %+v %v", st, err)
	}
}

func TestNothingConnectsWhenSignedOut(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("")
	m.sync()
	if n := w.cloud.GitHub.Requests(); n != 0 {
		t.Errorf("the cloud was called %d times with no sign-in", n)
	}
	if _, err := m.SendCommand(context.Background(), appSlug, wire.CommandPost{}); !errors.Is(err, ErrSignedOut) {
		t.Errorf("a command with no sign-in: %v", err)
	}
}

func TestDeviceFlowSignIn(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("")
	ctx := context.Background()
	if _, err := m.PollSignIn(ctx); !errors.Is(err, ErrNoSignIn) {
		t.Fatalf("a poll with no sign-in: %v", err)
	}
	in, err := m.StartSignIn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if in.UserCode == "" || in.VerificationURI != "https://github.com/login/device" || in.Interval != 5 {
		t.Fatalf("sign-in %+v", in)
	}
	if st, _ := m.Status(); st.SignIn == nil || st.SignIn.UserCode != in.UserCode || st.SignedIn {
		t.Errorf("status during the sign-in: %+v", st)
	}

	// Polled sooner than GitHub allows: answered without asking.
	if p, err := m.PollSignIn(ctx); err != nil || p.Status != SignInPending || w.oauth.Requests("poll") != 0 {
		t.Fatalf("an early poll: %+v %v, %d polls", p, err, w.oauth.Requests("poll"))
	}
	m.advance(5 * time.Second)
	if p, err := m.PollSignIn(ctx); err != nil || p.Status != SignInPending || w.oauth.Requests("poll") != 1 {
		t.Fatalf("a poll before the code is entered: %+v %v", p, err)
	}
	w.oauth.SlowDown(in.UserCode)
	m.advance(5 * time.Second)
	if p, err := m.PollSignIn(ctx); err != nil || p.Status != SignInPending || p.Interval != 10 {
		t.Fatalf("slow_down: %+v %v", p, err)
	}
	w.oauth.Approve(in.UserCode, "alice")
	m.advance(5 * time.Second) // GitHub asked for 10
	if p, _ := m.PollSignIn(ctx); p.Status != SignInPending || w.oauth.Requests("poll") != 2 {
		t.Fatalf("a poll inside the longer interval asked GitHub: %+v, %d polls", p, w.oauth.Requests("poll"))
	}
	m.advance(5 * time.Second)
	p, err := m.PollSignIn(ctx)
	if err != nil || p.Status != SignInDone || p.Login != "alice" {
		t.Fatalf("the poll after the code was entered: %+v %v", p, err)
	}
	tok, ok, _ := m.tokens.Load()
	if !ok || tok.AccessToken == "" || tok.RefreshToken == "" || tok.ExpiresAt.IsZero() || tok.RefreshExpiresAt.IsZero() {
		t.Fatalf("token saved %+v", tok)
	}
	st, _ := m.Status()
	if !st.SignedIn || st.Login != "alice" || st.SignIn != nil {
		t.Errorf("status after signing in: %+v", st)
	}
	if _, err := m.PollSignIn(ctx); !errors.Is(err, ErrNoSignIn) {
		t.Errorf("a poll after the sign-in finished: %v", err)
	}
}

func TestDeviceFlowDeniedAndExpired(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("")
	ctx := context.Background()
	for _, c := range []struct {
		end  func(code string)
		want string
	}{{w.oauth.Deny, SignInDenied}, {w.oauth.Expire, SignInExpired}} {
		in, err := m.StartSignIn(ctx)
		if err != nil {
			t.Fatal(err)
		}
		c.end(in.UserCode)
		m.advance(5 * time.Second)
		if p, err := m.PollSignIn(ctx); err != nil || p.Status != c.want {
			t.Errorf("poll %+v %v, want %s", p, err, c.want)
		}
		if _, ok, _ := m.tokens.Load(); ok {
			t.Errorf("%s saved a token", c.want)
		}
	}
	// A code left too long expires here too, without asking GitHub.
	if _, err := m.StartSignIn(ctx); err != nil {
		t.Fatal(err)
	}
	polls := w.oauth.Requests("poll")
	m.advance(16 * time.Minute)
	if p, _ := m.PollSignIn(ctx); p.Status != SignInExpired || w.oauth.Requests("poll") != polls {
		t.Errorf("an expired code: %+v", p)
	}
}

// signIn signs m in as login through the device flow.
func (w *world) signIn(m *mac, login string) {
	w.t.Helper()
	ctx := context.Background()
	in, err := m.StartSignIn(ctx)
	if err != nil {
		w.t.Fatal(err)
	}
	w.oauth.Approve(in.UserCode, login)
	m.advance(5 * time.Second)
	if p, err := m.PollSignIn(ctx); err != nil || p.Status != SignInDone {
		w.t.Fatalf("sign in: %+v %v", p, err)
	}
}

func TestExpiredTokenIsRefreshedBeforeUse(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("")
	w.signIn(m, "alice")
	old := m.token()
	oldTok, _, _ := m.tokens.Load()
	w.cloud.GitHub.SetStatus(old, http.StatusUnauthorized) // the expired token no longer works anywhere
	m.advance(8 * time.Hour)

	m.sync()
	if n := w.oauth.Requests("refresh"); n != 1 {
		t.Fatalf("%d refreshes, want 1", n)
	}
	tok, _, _ := m.tokens.Load()
	if tok.AccessToken == old || tok.RefreshToken == oldTok.RefreshToken || !tok.ExpiresAt.After(oldTok.ExpiresAt) {
		t.Errorf("token after the refresh %+v (was %+v)", tok, oldTok)
	}
	m.sync()
	if n := w.oauth.Requests("refresh"); n != 1 {
		t.Errorf("a fresh token was refreshed again: %d refreshes", n)
	}
}

func TestARefreshGitHubRefusesSignsOut(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("")
	w.signIn(m, "alice")
	tok, _, _ := m.tokens.Load()
	tok.RefreshToken = "ghr_unknown"
	_ = m.tokens.Save(tok)
	m.advance(9 * time.Hour)
	if err := m.Sync(context.Background()); !errors.Is(err, ErrSignedOut) {
		t.Fatalf("sync with a dead refresh token: %v", err)
	}
	if st, _ := m.Status(); st.Error == "" {
		t.Error("the status does not say why sync stopped")
	}
	// Past the refresh token's own expiry, GitHub is not even asked.
	tok.RefreshExpiresAt = time.Now()
	_ = m.tokens.Save(tok)
	refreshes := w.oauth.Requests("refresh")
	if err := m.Sync(context.Background()); !errors.Is(err, ErrSignedOut) || w.oauth.Requests("refresh") != refreshes {
		t.Errorf("sync past the refresh token's expiry: %v", err)
	}
}

func TestSignOutRemovesTheTokens(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("")
	w.signIn(m, "alice")
	m.local.set(appSlug, Snapshot{Kind: wire.KindTodo, ID: "t1", Body: TodoBody{ID: "t1", Title: "x"}})
	m.sync()
	waitUntil(t, "the mirror has the todo", func() bool {
		recs, _ := m.Records(appSlug, "")
		return len(recs) == 1
	})
	machine := m.machine(t)

	if err := m.SignOut(); err != nil {
		t.Fatal(err)
	}
	if tok, ok, _ := m.tokens.Load(); ok {
		t.Fatalf("a token is left: %+v", tok)
	}
	if recs, _ := m.Records("", ""); len(recs) != 0 {
		t.Errorf("the mirror is left: %+v", recs)
	}
	st, _ := m.Status()
	if st.SignedIn || st.Login != "" || st.Repos[0].Connected {
		t.Errorf("status after signing out: %+v", st)
	}
	if m.machine(t) != machine {
		t.Error("signing out changed the machine id")
	}
	requests := w.cloud.GitHub.Requests()
	m.sync()
	if w.cloud.GitHub.Requests() != requests {
		t.Error("a pass after signing out called the cloud")
	}
}

func (m *mac) machine(t *testing.T) string {
	t.Helper()
	st, err := m.Status()
	if err != nil || st.MachineID == "" {
		t.Fatalf("no machine id: %+v %v", st, err)
	}
	return st.MachineID
}

func TestSignInErrorsSayWhoFailed(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("")
	ctx := context.Background()
	m.config(func(c *config.Config) { c.CloudGitHubClientID = "Iv23someoneelse" })
	if _, err := m.StartSignIn(ctx); !errors.Is(err, ErrGitHubRefused) {
		t.Errorf("a client id GitHub does not know: %v", err)
	}
	m.config(func(c *config.Config) { c.CloudGitHubClientID = "" }) // the default again
	w.oauth.Close()
	if _, err := m.StartSignIn(ctx); !errors.Is(err, ErrUnreachable) {
		t.Errorf("GitHub down: %v", err)
	}
}

func TestTheLoginIsLearntWhenSignInCouldNotAsk(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("alice")
	if err := m.st.KVSet(loginKey, ""); err != nil { // what a sign-in leaves when /v1/me failed
		t.Fatal(err)
	}
	m.sync()
	if st, _ := m.Status(); st.Login != "alice" {
		t.Errorf("login %q after a pass, want alice", st.Login)
	}
}

// The address shipped with Guild is used when cloud_url is empty, so nobody types it; a cloud_url
// overrides it. Before the person signs in it connects to nothing.
func TestShippedAddressIsUsedWhenCloudURLIsEmpty(t *testing.T) {
	w := newWorld(t)
	m := w.newMac("") // not signed in
	m.config(func(c *config.Config) { c.CloudURL = "" })
	ctx := context.Background()

	if _, err := m.StartSignIn(ctx); !errors.Is(err, ErrNoURL) {
		t.Fatalf("with no cloud_url and nothing shipped: %v", err)
	}
	m.o.DefaultURL = w.cloud.URL // what config.DefaultCloudURL is once the first deploy has set it
	st, err := m.Status()
	if err != nil || st.URL != w.cloud.URL || st.Custom {
		t.Fatalf("status with a shipped address: %+v %v", st, err)
	}
	if _, err := m.StartSignIn(ctx); err != nil {
		t.Errorf("sign-in with a shipped address: %v", err)
	}
	m.sync() // not signed in: no call to the cloud, shipped address or not
	if n := w.cloud.GitHub.Requests(); n != 0 {
		t.Errorf("the cloud was called %d times before sign-in", n)
	}

	// A cloud_url wins over the shipped address.
	m.o.DefaultURL = "https://shipped.example.test"
	m.config(func(c *config.Config) { c.CloudURL = w.cloud.URL })
	if st, err := m.Status(); err != nil || st.URL != w.cloud.URL || !st.Custom {
		t.Errorf("status with cloud_url set: %+v %v", st, err)
	}
}
