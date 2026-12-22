package cloudsync

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/nickreck/guild/internal/cloud/ghauth"
	"github.com/nickreck/guild/internal/config"
)

// GitHubURL is where the device flow and the token refresh go.
const GitHubURL = ghauth.GitHubURL

var (
	// ErrSignedOut: there is no usable token; sign in again.
	ErrSignedOut = errors.New("not signed in to the cloud")
	// ErrUnreachable: the cloud or GitHub could not be reached, or gave no readable answer.
	ErrUnreachable = errors.New("could not be reached")
	// ErrGitHubRefused: GitHub refused a sign-in request for a reason of its own.
	ErrGitHubRefused = ghauth.ErrRefused
)

// minPollInterval is the least wait between two polls of a device flow, GitHub's default.
const minPollInterval = 5 * time.Second

// DeviceCode is a started device flow: the code the owner enters at VerificationURI, and the
// device code the daemon polls with (never shown to anyone).
type DeviceCode struct {
	DeviceCode      string
	UserCode        string
	VerificationURI string
	ExpiresAt       time.Time
	// Interval is how long to wait between polls.
	Interval time.Duration
}

// gitHub is GitHub's OAuth device flow and token refresh in cloudsync's terms: expiries as times,
// cloudsync's Token, and cloudsync's errors.
type gitHub struct {
	flow *ghauth.DeviceFlow
	now  func() time.Time
}

func (a *Agent) gitHub(cfg config.Config) gitHub {
	return gitHub{flow: ghauth.NewDeviceFlow(a.o.GitHubURL, cfg.CloudClientID(), a.o.HTTP, a.o.Now), now: a.o.Now}
}

// start begins a device flow.
func (g gitHub) start(ctx context.Context) (DeviceCode, error) {
	dc, err := g.flow.Start(ctx)
	if err != nil {
		return DeviceCode{}, fromGitHub(err)
	}
	return DeviceCode{DeviceCode: dc.DeviceCode, UserCode: dc.UserCode, VerificationURI: dc.VerificationURI,
		ExpiresAt: g.now().Add(dc.ExpiresIn), Interval: max(dc.Interval, minPollInterval)}, nil
}

// poll asks once whether the owner entered the code.
func (g gitHub) poll(ctx context.Context, deviceCode string) (ghauth.DevicePoll, error) {
	p, err := g.flow.Poll(ctx, deviceCode)
	return p, fromGitHub(err)
}

// refresh trades the refresh token for a new token. A refresh token GitHub no longer accepts is
// ErrSignedOut.
func (g gitHub) refresh(ctx context.Context, refreshToken string) (Token, error) {
	t, err := g.flow.Refresh(ctx, refreshToken)
	switch {
	case errors.Is(err, ghauth.ErrRefreshRefused):
		return Token{}, fmt.Errorf("%w: %v", ErrSignedOut, err)
	case err != nil:
		return Token{}, fromGitHub(err)
	}
	return tokenOf(t), nil
}

func tokenOf(t ghauth.Token) Token {
	return Token{AccessToken: t.AccessToken, ExpiresAt: t.ExpiresAt, RefreshToken: t.RefreshToken, RefreshExpiresAt: t.RefreshExpiresAt}
}

// fromGitHub is a device flow error as cloudsync's: GitHub out of reach is ErrUnreachable. Its
// refusals are ErrGitHubRefused already.
func fromGitHub(err error) error {
	if errors.Is(err, ghauth.ErrUnreachable) {
		return fmt.Errorf("GitHub %w: %v", ErrUnreachable, err)
	}
	return err
}
