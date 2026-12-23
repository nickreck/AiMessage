package ghauth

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

// GitHubURL is where GitHub's OAuth endpoints are by default.
const GitHubURL = "https://github.com"

// maxOAuthReply is the most of an OAuth reply that is read.
const maxOAuthReply = 64 << 10

var (
	// ErrRefused means GitHub refused a sign-in request for a reason of its own, which the error
	// carries (an unknown device code, the device flow switched off for the app).
	ErrRefused = errors.New("GitHub refused the request")
	// ErrRefreshRefused means GitHub no longer accepts the refresh token.
	ErrRefreshRefused = errors.New("GitHub no longer accepts this refresh token")
)

// DeviceFlow signs in with GitHub's OAuth device flow, which needs no client secret, and renews
// the tokens it gives. It keeps nothing: every code and token goes back to its caller, and none
// is put in an error.
type DeviceFlow struct {
	base     string
	clientID string
	client   *http.Client
	now      func() time.Time
}

// NewDeviceFlow returns a device flow for the OAuth app clientID at the GitHub base URL
// (GitHubURL in production), sending its requests with client and reading the time from now.
func NewDeviceFlow(base, clientID string, client *http.Client, now func() time.Time) *DeviceFlow {
	return &DeviceFlow{base: strings.TrimSuffix(base, "/"), clientID: clientID, client: client, now: now}
}

// DeviceCode is a started device flow: the code the user enters at VerificationURI, and the
// device code to poll with, which only the one polling should see.
type DeviceCode struct {
	DeviceCode      string
	UserCode        string
	VerificationURI string
	ExpiresIn       time.Duration
	// Interval is how long to wait between polls.
	Interval time.Duration
}

// DeviceStatus is where a device flow stands after one poll.
type DeviceStatus int

const (
	// DevicePending: the user has not entered the code yet.
	DevicePending DeviceStatus = iota
	// DeviceSlowDown: polling too often; wait the poll's Interval from now on.
	DeviceSlowDown
	// DeviceSignedIn: the user entered the code; the poll carries the token.
	DeviceSignedIn
	// DeviceExpired: the code expired before it was entered.
	DeviceExpired
	// DeviceDenied: the user refused the sign-in on GitHub.
	DeviceDenied
)

// deviceErrors are the OAuth error codes a poll answers with while the flow is not signed in.
var deviceErrors = map[string]DeviceStatus{
	"authorization_pending": DevicePending,
	"slow_down":             DeviceSlowDown,
	"expired_token":         DeviceExpired,
	"access_denied":         DeviceDenied,
}

// refreshRefusals are the OAuth error codes that mean a refresh token is no longer accepted.
var refreshRefusals = map[string]bool{
	"bad_refresh_token":            true,
	"unauthorized_client":          true,
	"incorrect_client_credentials": true,
}

// DevicePoll is the answer to one poll. Interval is GitHub's new interval, zero when it gave
// none; Token is set when Status is DeviceSignedIn.
type DevicePoll struct {
	Status   DeviceStatus
	Interval time.Duration
	Token    Token
}

// Token is a GitHub user token. An OAuth app's token never expires and has no refresh token, so
// its times are zero; a GitHub App's has both.
type Token struct {
	AccessToken      string
	RefreshToken     string
	ExpiresAt        time.Time
	RefreshExpiresAt time.Time
}

// oauthReply is what both OAuth endpoints answer: the device code, a token, or an error.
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

// reason is GitHub's words for a refusal.
func (r oauthReply) reason() string {
	switch {
	case r.ErrorDescription != "":
		return r.ErrorDescription
	case r.Error != "":
		return r.Error
	}
	return "no reason given"
}

// Start begins a device flow.
func (d *DeviceFlow) Start(ctx context.Context) (DeviceCode, error) {
	r, err := d.post(ctx, "/login/device/code", url.Values{"client_id": {d.clientID}})
	if err != nil {
		return DeviceCode{}, err
	}
	if r.Error != "" || r.DeviceCode == "" || r.UserCode == "" {
		return DeviceCode{}, fmt.Errorf("%w to start the sign-in: %s", ErrRefused, r.reason())
	}
	return DeviceCode{DeviceCode: r.DeviceCode, UserCode: r.UserCode, VerificationURI: r.VerificationURI,
		ExpiresIn: seconds(r.ExpiresIn), Interval: seconds(r.Interval)}, nil
}

// Poll asks once whether the user entered the code of deviceCode.
func (d *DeviceFlow) Poll(ctx context.Context, deviceCode string) (DevicePoll, error) {
	r, err := d.post(ctx, "/login/oauth/access_token", url.Values{
		"client_id": {d.clientID}, "device_code": {deviceCode}, "grant_type": {"urn:ietf:params:oauth:grant-type:device_code"},
	})
	if err != nil {
		return DevicePoll{}, err
	}
	if r.Error == "" {
		t, err := d.token(r)
		return DevicePoll{Status: DeviceSignedIn, Token: t}, err
	}
	status, ok := deviceErrors[r.Error]
	if !ok {
		return DevicePoll{}, fmt.Errorf("%w: %s", ErrRefused, r.reason())
	}
	return DevicePoll{Status: status, Interval: seconds(r.Interval)}, nil
}

// Refresh trades refreshToken for a new token. A refresh token GitHub no longer accepts is
// ErrRefreshRefused.
func (d *DeviceFlow) Refresh(ctx context.Context, refreshToken string) (Token, error) {
	r, err := d.post(ctx, "/login/oauth/access_token", url.Values{
		"client_id": {d.clientID}, "refresh_token": {refreshToken}, "grant_type": {"refresh_token"},
	})
	switch {
	case err != nil:
		return Token{}, err
	case refreshRefusals[r.Error]:
		return Token{}, fmt.Errorf("%w: %s", ErrRefreshRefused, r.reason())
	case r.Error != "":
		return Token{}, fmt.Errorf("%w to renew the sign-in: %s", ErrRefused, r.reason())
	}
	return d.token(r)
}

// token reads a token reply, which must carry the access token.
func (d *DeviceFlow) token(r oauthReply) (Token, error) {
	if r.AccessToken == "" {
		return Token{}, fmt.Errorf("%w: GitHub answered with no token", ErrRefused)
	}
	now := d.now()
	t := Token{AccessToken: r.AccessToken, RefreshToken: r.RefreshToken}
	if r.ExpiresIn > 0 {
		t.ExpiresAt = now.Add(seconds(r.ExpiresIn))
	}
	if r.RefreshTokenExpiresIn > 0 {
		t.RefreshExpiresAt = now.Add(seconds(r.RefreshTokenExpiresIn))
	}
	return t, nil
}

// post sends a form to an OAuth endpoint and decodes the JSON reply. No answer, a 5xx, or an
// answer that is not an OAuth reply is ErrUnreachable.
func (d *DeviceFlow) post(ctx context.Context, path string, form url.Values) (oauthReply, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.base+path, strings.NewReader(form.Encode()))
	if err != nil {
		return oauthReply{}, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := d.client.Do(req)
	if err != nil {
		return oauthReply{}, fmt.Errorf("%w: %v", ErrUnreachable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 500 {
		return oauthReply{}, fmt.Errorf("%w: GitHub answered %s", ErrUnreachable, resp.Status)
	}
	var r oauthReply
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxOAuthReply)).Decode(&r); err != nil {
		return oauthReply{}, fmt.Errorf("%w: GitHub answered %s with no readable reply", ErrUnreachable, resp.Status)
	}
	if resp.StatusCode != http.StatusOK && r.Error == "" {
		return oauthReply{}, fmt.Errorf("%w: GitHub answered %s", ErrUnreachable, resp.Status)
	}
	return r, nil
}

func seconds(n int64) time.Duration { return time.Duration(n) * time.Second }
