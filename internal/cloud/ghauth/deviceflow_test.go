package ghauth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/cloudtest"
)

const testClientID = "Iv1.test"

func newTestFlow(t *testing.T) (*DeviceFlow, *cloudtest.OAuth, *cloudtest.Clock) {
	t.Helper()
	gh := cloudtest.NewOAuth(t)
	clock := cloudtest.NewClock()
	return NewDeviceFlow(gh.URL+"/", testClientID, gh.Client(), clock.Now), gh, clock
}

func TestDeviceFlowStart(t *testing.T) {
	d, gh, _ := newTestFlow(t)
	gh.Answer(cloudtest.DeviceCodePath, http.StatusOK, `{"device_code":"dev-1","user_code":"ABCD-1234",
		"verification_uri":"https://github.com/login/device","expires_in":900,"interval":5}`)
	dc, err := d.Start(context.Background())
	want := DeviceCode{DeviceCode: "dev-1", UserCode: "ABCD-1234", VerificationURI: "https://github.com/login/device",
		ExpiresIn: 15 * time.Minute, Interval: 5 * time.Second}
	if err != nil || dc != want {
		t.Fatalf("Start: %+v, %v; want %+v", dc, err, want)
	}
	forms := gh.Forms(cloudtest.DeviceCodePath)
	if len(forms) != 1 || forms[0].Encode() != (url.Values{"client_id": {testClientID}}).Encode() {
		t.Fatalf("forms %v", forms)
	}
}

func TestDeviceFlowStartRefused(t *testing.T) {
	for _, body := range []string{
		`{"error":"device_flow_disabled","error_description":"Device Flow must be enabled"}`,
		`{"user_code":"ABCD-1234"}`, // no device code
	} {
		d, gh, _ := newTestFlow(t)
		gh.Answer(cloudtest.DeviceCodePath, http.StatusOK, body)
		if _, err := d.Start(context.Background()); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v, want ErrRefused", body, err)
		}
	}
}

func TestDeviceFlowPoll(t *testing.T) {
	for _, tc := range []struct {
		body string
		want DevicePoll
	}{
		{`{"error":"authorization_pending"}`, DevicePoll{Status: DevicePending}},
		{`{"error":"slow_down","interval":10}`, DevicePoll{Status: DeviceSlowDown, Interval: 10 * time.Second}},
		{`{"error":"expired_token"}`, DevicePoll{Status: DeviceExpired}},
		{`{"error":"access_denied"}`, DevicePoll{Status: DeviceDenied}},
		{`{"access_token":"gho_x","token_type":"bearer"}`, DevicePoll{Status: DeviceSignedIn, Token: Token{AccessToken: "gho_x"}}},
	} {
		d, gh, _ := newTestFlow(t)
		gh.Answer(cloudtest.AccessTokenPath, http.StatusOK, tc.body)
		p, err := d.Poll(context.Background(), "dev-1")
		if err != nil || p != tc.want {
			t.Errorf("%s: %+v, %v; want %+v", tc.body, p, err, tc.want)
		}
		want := url.Values{"client_id": {testClientID}, "device_code": {"dev-1"},
			"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}}
		if forms := gh.Forms(cloudtest.AccessTokenPath); len(forms) != 1 || forms[0].Encode() != want.Encode() {
			t.Errorf("%s: forms %v", tc.body, forms)
		}
	}
}

// A GitHub App's token expires and comes with a refresh token; their times are read from the
// clock the flow was given.
func TestDeviceFlowPollExpiringToken(t *testing.T) {
	d, gh, clock := newTestFlow(t)
	gh.Answer(cloudtest.AccessTokenPath, http.StatusOK,
		`{"access_token":"ghu_x","expires_in":28800,"refresh_token":"ghr_y","refresh_token_expires_in":15811200}`)
	p, err := d.Poll(context.Background(), "dev-1")
	want := Token{AccessToken: "ghu_x", RefreshToken: "ghr_y",
		ExpiresAt: clock.Now().Add(8 * time.Hour), RefreshExpiresAt: clock.Now().Add(15811200 * time.Second)}
	if err != nil || p.Status != DeviceSignedIn || p.Token != want {
		t.Fatalf("Poll: %+v, %v; want %+v", p, err, want)
	}
}

func TestDeviceFlowPollRefused(t *testing.T) {
	for _, body := range []string{
		`{"error":"incorrect_device_code","error_description":"The device_code provided is not valid."}`,
		`{"token_type":"bearer"}`, // no token and no error
	} {
		d, gh, _ := newTestFlow(t)
		gh.Answer(cloudtest.AccessTokenPath, http.StatusOK, body)
		if _, err := d.Poll(context.Background(), "dev-1"); !errors.Is(err, ErrRefused) {
			t.Errorf("%s: %v, want ErrRefused", body, err)
		}
	}
}

func TestDeviceFlowRefresh(t *testing.T) {
	d, gh, clock := newTestFlow(t)
	gh.Answer(cloudtest.AccessTokenPath, http.StatusOK,
		`{"access_token":"ghu_2","expires_in":3600,"refresh_token":"ghr_2","refresh_token_expires_in":7200}`)
	tok, err := d.Refresh(context.Background(), "ghr_1")
	want := Token{AccessToken: "ghu_2", RefreshToken: "ghr_2",
		ExpiresAt: clock.Now().Add(time.Hour), RefreshExpiresAt: clock.Now().Add(2 * time.Hour)}
	if err != nil || tok != want {
		t.Fatalf("Refresh: %+v, %v; want %+v", tok, err, want)
	}
	wantForm := url.Values{"client_id": {testClientID}, "refresh_token": {"ghr_1"}, "grant_type": {"refresh_token"}}
	if forms := gh.Forms(cloudtest.AccessTokenPath); len(forms) != 1 || forms[0].Encode() != wantForm.Encode() {
		t.Fatalf("forms %v", forms)
	}
}

func TestDeviceFlowRefreshRefused(t *testing.T) {
	for _, tc := range []struct {
		code string
		want error
	}{
		{"bad_refresh_token", ErrRefreshRefused},
		{"unauthorized_client", ErrRefreshRefused},
		{"incorrect_client_credentials", ErrRefreshRefused},
		{"unsupported_grant_type", ErrRefused},
	} {
		d, gh, _ := newTestFlow(t)
		gh.Answer(cloudtest.AccessTokenPath, http.StatusOK, `{"error":"`+tc.code+`"}`)
		_, err := d.Refresh(context.Background(), "ghr_1")
		if !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.code, err, tc.want)
		}
		if tc.want == ErrRefused && errors.Is(err, ErrRefreshRefused) {
			t.Errorf("%s: %v is not a refused refresh token", tc.code, err)
		}
	}
}

// GitHub down, a 5xx, a reply that is not JSON, and a 4xx with no OAuth error are all
// ErrUnreachable, for every call.
func TestDeviceFlowUnreachable(t *testing.T) {
	calls := map[string]func(*DeviceFlow) error{
		"start":   func(d *DeviceFlow) error { _, err := d.Start(context.Background()); return err },
		"poll":    func(d *DeviceFlow) error { _, err := d.Poll(context.Background(), "dev-1"); return err },
		"refresh": func(d *DeviceFlow) error { _, err := d.Refresh(context.Background(), "ghr_1"); return err },
	}
	for name, call := range calls {
		for _, tc := range []struct {
			status int
			body   string
		}{
			{http.StatusBadGateway, `{"error":"authorization_pending"}`},
			{http.StatusServiceUnavailable, ``},
			{http.StatusOK, `<html>`},
			{http.StatusNotFound, `{}`},
		} {
			d, gh, _ := newTestFlow(t)
			gh.Answer(cloudtest.DeviceCodePath, tc.status, tc.body)
			gh.Answer(cloudtest.AccessTokenPath, tc.status, tc.body)
			if err := call(d); !errors.Is(err, ErrUnreachable) {
				t.Errorf("%s with %d %q: %v, want ErrUnreachable", name, tc.status, tc.body, err)
			}
		}
		d, gh, _ := newTestFlow(t)
		gh.Close() // nothing listens there any more
		if err := call(d); !errors.Is(err, ErrUnreachable) {
			t.Errorf("%s with GitHub down: %v, want ErrUnreachable", name, err)
		}
	}
}

// No device code or token ends up in an error, where it could be logged.
func TestDeviceFlowErrorsCarryNoSecrets(t *testing.T) {
	d, gh, _ := newTestFlow(t)
	gh.Answer(cloudtest.AccessTokenPath, http.StatusBadRequest, `{"error":"incorrect_device_code"}`)
	_, err := d.Poll(context.Background(), "dev-secret")
	if err == nil || strings.Contains(err.Error(), "dev-secret") {
		t.Fatalf("poll error %v", err)
	}
	_, err = d.Refresh(context.Background(), "ghr-secret")
	if err == nil || strings.Contains(err.Error(), "ghr-secret") {
		t.Fatalf("refresh error %v", err)
	}
}
