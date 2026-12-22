package cloudsync

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// GitHubURL is where the device flow and the token refresh go.
const GitHubURL = "https://github.com"

// Device flow outcomes of one poll.
var (
	// ErrPending: the owner has not entered the code yet.
	ErrPending = errors.New("waiting for the code to be entered on GitHub")
	// ErrExpired: the code expired before it was entered; start again.
	ErrExpired = errors.New("the sign-in code expired; start again")
	// ErrDenied: the owner refused the sign-in on GitHub.
	ErrDenied = errors.New("the sign-in was refused on GitHub")
	// ErrSignedOut: there is no usable token; sign in again.
	ErrSignedOut = errors.New("not signed in to the cloud")
	// ErrUnreachable: the cloud or GitHub could not be reached, or gave no readable answer.
	ErrUnreachable = errors.New("could not be reached")
	// ErrGitHubRefused: GitHub refused a sign-in request for a reason of its own.
	ErrGitHubRefused = errors.New("GitHub refused the request")
)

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

// gitHub signs in with GitHub's OAuth device flow and refreshes the token it gives. The device flow
// needs no client secret. An OAuth app's token does not expire and has no refresh token.
type gitHub struct {
	base     string
	clientID string
	http     *http.Client
	now      func() time.Time
}

// oauthReply is what both OAuth endpoints answer: the device code, the token, or an error.
type oauthReply struct {
	DeviceCode            string `json:"device_code"`
	UserCode              string `json:"user_code"`
	VerificationURI       string `json:"verification_uri"`
	ExpiresIn             int64  `json:"expires_in"`
	Interval              int64  `json:"interval"`
	AccessToken           string `json:"access_token"`
	RefreshToken          string `json:"refresh_token"`
	RefreshTokenExpiresIn int64  `json:"refresh_token_expires_in"`
	Error                 string `json:"error"`
	ErrorDescription      string `json:"error_description"`
}

// post sends a form to an OAuth endpoint and decodes the JSON reply.
func (g gitHub) post(ctx context.Context, path string, form url.Values) (oauthReply, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.base+path, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthReply{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := g.http.Do(req)
	if err != nil {
		return oauthReply{}, fmt.Errorf("GitHub %w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	var out oauthReply
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil {
		return oauthReply{}, fmt.Errorf("GitHub %w: it answered %s with no readable reply", ErrUnreachable, resp.Status)
	}
	if resp.StatusCode != http.StatusOK && out.Error == "" {
		return oauthReply{}, fmt.Errorf("GitHub %w: it answered %s", ErrUnreachable, resp.Status)
	}
	return out, nil
}

// start begins a device flow.
func (g gitHub) start(ctx context.Context) (DeviceCode, error) {
	r, err := g.post(ctx, "/login/device/code", url.Values{"client_id": {g.clientID}})
	if err != nil {
		return DeviceCode{}, err
	}
	if r.Error != "" || r.DeviceCode == "" || r.UserCode == "" {
		return DeviceCode{}, fmt.Errorf("%w to start the sign-in: %s", ErrGitHubRefused, describe(r))
	}
	interval := time.Duration(max(r.Interval, 5)) * time.Second
	return DeviceCode{DeviceCode: r.DeviceCode, UserCode: r.UserCode, VerificationURI: r.VerificationURI,
		ExpiresAt: g.now().Add(time.Duration(r.ExpiresIn) * time.Second), Interval: interval}, nil
}

// errSlowDown is GitHub asking for a longer interval between polls.
type errSlowDown struct{ interval time.Duration }

func (e errSlowDown) Error() string { return "polling too often" }

// poll asks once whether the owner entered the code. It returns the token, or ErrPending,
// errSlowDown, ErrExpired, ErrDenied or another error.
func (g gitHub) poll(ctx context.Context, deviceCode string) (Token, error) {
	r, err := g.post(ctx, "/login/oauth/access_token", url.Values{
		"client_id": {g.clientID}, "device_code": {deviceCode}, "grant_type": {"urn:ietf:params:oauth:grant-type:device_code"},
	})
	if err != nil {
		return Token{}, err
	}
	switch r.Error {
	case "":
		return g.token(r)
	case "authorization_pending":
		return Token{}, ErrPending
	case "slow_down":
		return Token{}, errSlowDown{time.Duration(max(r.Interval, 5)) * time.Second}
	case "expired_token":
		return Token{}, ErrExpired
	case "access_denied":
		return Token{}, ErrDenied
	}
	return Token{}, fmt.Errorf("%w: %s", ErrGitHubRefused, describe(r))
}

// refresh trades the refresh token for a new token. A refresh token GitHub no longer accepts is
// ErrSignedOut.
func (g gitHub) refresh(ctx context.Context, refreshToken string) (Token, error) {
	r, err := g.post(ctx, "/login/oauth/access_token", url.Values{
		"client_id": {g.clientID}, "refresh_token": {refreshToken}, "grant_type": {"refresh_token"},
	})
	if err != nil {
		return Token{}, err
	}
	switch r.Error {
	case "":
		return g.token(r)
	case "bad_refresh_token", "unauthorized_client", "incorrect_client_credentials":
		return Token{}, fmt.Errorf("%w: GitHub refused to renew the sign-in (%s)", ErrSignedOut, describe(r))
	}
	return Token{}, fmt.Errorf("%w to renew the sign-in: %s", ErrGitHubRefused, describe(r))
}

// token reads a token reply. GitHub App tokens expire; a reply without expires_in is a token that
// does not.
func (g gitHub) token(r oauthReply) (Token, error) {
	if r.AccessToken == "" {
		return Token{}, errors.New("GitHub answered with no token")
	}
	now := g.now()
	t := Token{AccessToken: r.AccessToken, RefreshToken: r.RefreshToken}
	if r.ExpiresIn > 0 {
		t.ExpiresAt = now.Add(time.Duration(r.ExpiresIn) * time.Second)
	}
	if r.RefreshTokenExpiresIn > 0 {
		t.RefreshExpiresAt = now.Add(time.Duration(r.RefreshTokenExpiresIn) * time.Second)
	}
	return t, nil
}

func describe(r oauthReply) string {
	switch {
	case r.ErrorDescription != "":
		return r.ErrorDescription
	case r.Error != "":
		return r.Error
	}
	return "no reason given"
}
