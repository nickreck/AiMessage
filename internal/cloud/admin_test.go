//go:build integration

package cloud

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/admin"
	"github.com/nickreck/guild/internal/cloud/cloudtest"
	"github.com/nickreck/guild/internal/cloud/ghauth"
	"github.com/nickreck/guild/internal/cloud/wire"
)

// fixtureReport is one stored report: who sent it, how long before the clock's time, and what
// it said.
type fixtureReport struct {
	user ghauth.User
	ago  time.Duration
	t    wire.Telemetry
}

var (
	userAlice = ghauth.User{Login: "Alice", ID: 1}
	userBob   = ghauth.User{Login: "bob", ID: 2}
	userCarol = ghauth.User{Login: "carol", ID: 3}
	userDave  = ghauth.User{Login: "dave", ID: 4}
	userErin  = ghauth.User{Login: "erin", ID: 5}
)

// seed stores the reports straight in the store, each at its own time before the clock's.
func (e *testEnv) seed(reports ...fixtureReport) {
	e.t.Helper()
	for _, r := range reports {
		if err := e.srv.store.putTelemetry(context.Background(), r.user, r.t, e.clock.Now().Add(-r.ago)); err != nil {
			e.t.Fatal(err)
		}
	}
}

// tel is a report; the clock's month is 2023-11.
func tel(machineID, version, audience string, projects, synced int, month string, byTool map[string]int64, agents ...string) wire.Telemetry {
	var cost int64
	for _, c := range byTool {
		cost += c
	}
	return wire.Telemetry{MachineID: machineID, AppVersion: version, Audience: audience, Agents: agents,
		Projects: projects, SyncedProjects: synced, Month: month, CostMicros: cost, CostByTool: byTool}
}

const day = 24 * time.Hour

// The fixture, with the clock at 2023-11-14 22:13:20 UTC: Alice is live on one machine and just
// missed it on the other; Bob reported an hour ago and 6 days ago (last month's costs); Carol 7
// days ago, Dave 29 and Erin a little over 30.
func fixture() []fixtureReport {
	return []fixtureReport{
		{userAlice, 9*time.Minute + 59*time.Second, tel("m-a1", "3.12.0", "engineer", 3, 1, "2023-11",
			map[string]int64{"claude": 600_000, "codex": 400_000}, "claude", "codex")},
		{userAlice, 10*time.Minute + time.Second, tel("m-a2", "3.11.0", "engineer", 2, 0, "2023-11",
			map[string]int64{"claude": 500_000}, "claude")},
		{userBob, 6 * day, tel("m-b1", "3.11.0", "engineer", 1, 0, "2023-10",
			map[string]int64{"claude": 9_000_000}, "claude")},
		{userBob, time.Hour, tel("m-b2", "3.12.0", "engineer", 4, 2, "2023-11", nil, "codex")},
		{userCarol, 7 * day, tel("m-c1", "3.11.0", "domain_expert", 1, 1, "2023-11",
			map[string]int64{"grok": 100}, "grok")},
		{userDave, 29 * day, tel("m-d1", "3.10.0", "engineer", 6, 0, "2023-11", nil, "claude")},
		{userErin, 30*day + time.Hour, tel("m-e1", "3.9.0", "engineer", 50, 50, "2023-11",
			map[string]int64{"claude": 7}, "claude")},
	}
}

func TestAdminSummary(t *testing.T) {
	e := newEnv(t)
	e.seed(fixture()...)
	var got wire.AdminSummary
	e.do(http.MethodGet, "/v1/admin/summary", erin, nil).ok(t, http.StatusOK, &got)

	daily := make([]wire.DayCount, 30)
	for i := range daily {
		daily[i] = wire.DayCount{Day: e.clock.Now().AddDate(0, 0, i-29).Format("2006-01-02")}
	}
	daily[29].Users = 2 // Alice and Bob today
	daily[23].Users = 1 // Bob 6 days ago
	daily[22].Users = 1 // Carol 7 days ago
	daily[0].Users = 1  // Dave 29 days ago
	want := wire.AdminSummary{
		AsOf:         e.clock.Now(),
		Users:        5,
		Machines:     7,
		LiveUsers:    1, // m-a1 at 9:59; m-a2 at 10:01 is out
		LiveMachines: 1,
		Active7d:     2, // Alice and Bob; Carol is 7 days ago
		Active30d:    4, // Dave at 29 days is in, Erin out
		// Machines first, then version: 3.11.0 is not first by name.
		Versions: []wire.VersionCount{
			{Version: "3.11.0", Machines: 3}, {Version: "3.12.0", Machines: 2}, {Version: "3.10.0", Machines: 1}},
		Agents: []wire.AgentCount{
			{Agent: "claude", Machines: 4}, {Agent: "codex", Machines: 2}, {Agent: "grok", Machines: 1}},
		Audiences:      []wire.AudienceCount{{Audience: "engineer", Machines: 5}, {Audience: "domain_expert", Machines: 1}},
		Projects:       17,
		SyncedProjects: 4,
		// Bob's 2023-10 costs are not this month's; Erin's are, though she is not recent.
		CostMonth: wire.CostMonth{Month: "2023-11", Micros: 1_500_107,
			ByTool: map[string]int64{"claude": 1_100_007, "codex": 400_000, "grok": 100}},
		DailyActive: daily,
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("summary\n got %+v\nwant %+v", got, want)
	}
}

// With nothing reported, every list is empty rather than null and the days are all zero.
func TestAdminSummaryEmpty(t *testing.T) {
	e := newEnv(t)
	r := e.do(http.MethodGet, "/v1/admin/summary", erin, nil)
	var got wire.AdminSummary
	r.ok(t, http.StatusOK, &got)
	for _, key := range []string{`"versions":[]`, `"agents":[]`, `"audiences":[]`, `"by_tool":{}`} {
		if !strings.Contains(string(r.body), key) {
			t.Errorf("summary has no %s: %s", key, r.body)
		}
	}
	if len(got.DailyActive) != 30 || got.Users != 0 || got.CostMonth.Month != "2023-11" {
		t.Fatalf("empty summary %+v", got)
	}
	for _, d := range got.DailyActive {
		if d.Users != 0 {
			t.Fatalf("empty summary has %+v", d)
		}
	}
}

func TestAdminUsers(t *testing.T) {
	e := newEnv(t)
	e.seed(fixture()...)
	var got []wire.AdminUser
	e.do(http.MethodGet, "/v1/admin/users", erin, nil).ok(t, http.StatusOK, &got)
	now := e.clock.Now()
	want := []wire.AdminUser{
		// Alice's latest report is m-a1's, so its version is hers.
		{Login: "Alice", Machines: 2, AppVersion: "3.12.0", LastSeen: now.Add(-9*time.Minute - 59*time.Second),
			Projects: 5, CostMonthMicros: 1_500_000},
		{Login: "bob", Machines: 2, AppVersion: "3.12.0", LastSeen: now.Add(-time.Hour), Projects: 5},
		{Login: "carol", Machines: 1, AppVersion: "3.11.0", LastSeen: now.Add(-7 * day), Projects: 1, CostMonthMicros: 100},
		{Login: "dave", Machines: 1, AppVersion: "3.10.0", LastSeen: now.Add(-29 * day), Projects: 6},
		{Login: "erin", Machines: 1, AppVersion: "3.9.0", LastSeen: now.Add(-30*day - time.Hour), Projects: 50, CostMonthMicros: 7},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("users\n got %+v\nwant %+v", got, want)
	}
}

func TestAdminUsersAreCapped(t *testing.T) {
	e := newEnv(t)
	_, err := e.srv.store.db.Exec(`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n WHERE i < ?)
		INSERT INTO telemetry SELECT 'm' || i, i, 'user' || i, i, '3.12.0', '', '', '', '[]', 0, 0, 0, 0, '2023-11', 0, '{}'
		FROM n`, maxAdminUsers+1)
	if err != nil {
		t.Fatal(err)
	}
	var got []wire.AdminUser
	e.do(http.MethodGet, "/v1/admin/users", erin, nil).ok(t, http.StatusOK, &got)
	if len(got) != maxAdminUsers || got[0].Login != "user501" || got[len(got)-1].Login != "user2" {
		t.Fatalf("%d users, from %+v", len(got), got[0])
	}
}

// The dashboard fragment shows an admin the seeded reports, rendered as HTML under the page's
// policy.
func TestAdminDashboardRendersTheReports(t *testing.T) {
	e := newEnv(t)
	e.seed(fixture()...)
	r := e.fromPage(http.MethodGet, "/admin/dashboard", erin, nil)
	if r.status != http.StatusOK || r.header.Get("Content-Type") != "text/html; charset=utf-8" ||
		r.header.Get("Content-Security-Policy") != admin.ContentSecurityPolicy || r.header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("dashboard %d %v: %s", r.status, r.header, r.body)
	}
	page := string(r.body)
	for _, want := range []string{
		`<div class="tile-label">Users (ever)</div><div class="tile-value">5</div>`,
		`<div class="tile-label">Machines (ever)</div><div class="tile-value">7</div>`,
		`<div class="tile-label">Active 30 days</div><div class="tile-value">4</div>`,
		`<div class="tile-value">$1.50</div><div class="tile-note">estimated, November 2023 (UTC)</div>`,
		"<title>3.11.0: 3 machines</title>",
		"<td>Alice</td>", "<td>bob</td>", "<td>erin</td>", "<td>Domain expert</td>",
		"Updated Nov 14, 22:13 UTC",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the dashboard has no %s", want)
		}
	}
}

// The dashboard fragment is an admin route like the JSON ones, and answers only the page.
func TestAdminDashboardRefusals(t *testing.T) {
	e := newEnv(t)
	e.fromPage(http.MethodGet, "/admin/dashboard", "", nil).refused(t, http.StatusUnauthorized, wire.CodeGitHub)
	e.fromPage(http.MethodGet, "/admin/dashboard", "tok-unknown", nil).refused(t, http.StatusUnauthorized, wire.CodeGitHub)
	e.fromPage(http.MethodGet, "/admin/dashboard", alice, nil).refused(t, http.StatusForbidden, wire.CodeAdmin)
	e.do(http.MethodGet, "/admin/dashboard", erin, nil).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
}

// startSignIn starts a sign-in from the page, GitHub answering with dev-1 every interval
// seconds, and returns the code card.
func (e *testEnv) startSignIn(interval int) string {
	e.t.Helper()
	e.oauth.Answer(cloudtest.DeviceCodePath, http.StatusOK, fmt.Sprintf(`{"device_code":"dev-1","user_code":"ABCD-1234",
		"verification_uri":"https://github.com/login/device","expires_in":900,"interval":%d}`, interval))
	r := e.fromPage(http.MethodPost, "/admin/signin", "", url.Values{"client_id": {"Iv1.other"}})
	if r.status != http.StatusOK || r.header.Get("Content-Security-Policy") != admin.ContentSecurityPolicy {
		e.t.Fatalf("signin %d %v: %s", r.status, r.header, r.body)
	}
	return string(r.body)
}

// poller is the form that polls for dev-1 after seconds.
func poller(seconds int) string {
	return fmt.Sprintf(`<form hx-post="/admin/signin/poll" hx-trigger="load delay:%ds" hx-swap="outerHTML">`, seconds)
}

func TestAdminSignInRelaysTheDeviceFlow(t *testing.T) {
	e := newEnv(t)
	card := e.startSignIn(5)
	for _, want := range []string{`<p class="user-code">ABCD-1234</p>`, `<a href="https://github.com/login/device"`,
		poller(5), `name="device_code" value="dev-1"`} {
		if !strings.Contains(card, want) {
			t.Errorf("the code card has no %s:\n%s", want, card)
		}
	}
	if forms := e.oauth.Forms(cloudtest.DeviceCodePath); len(forms) != 1 || forms[0].Get("client_id") != clientID {
		t.Fatalf("device code forms %v", forms)
	}

	for _, tc := range []struct {
		github, interval string
		want             string // in the body
		retarget         bool
	}{
		{`{"error":"authorization_pending"}`, "5", poller(5), false},
		{`{"error":"authorization_pending"}`, "10", poller(10), false}, // after a slow_down, stays slow
		{`{"error":"authorization_pending"}`, "1", poller(5), false},   // never faster than GitHub's 5s
		{`{"error":"authorization_pending"}`, "x", poller(5), false},
		{`{"error":"slow_down","interval":10}`, "5", poller(10), false},
		{`{"error":"slow_down"}`, "10", poller(15), false},
		{`{"error":"slow_down","interval":3600}`, "5", poller(60), false},
		{`{"error":"expired_token"}`, "5", "<p>" + admin.SignInExpired + "</p>", true},
		{`{"error":"access_denied"}`, "5", "<p>" + admin.SignInDenied + "</p>", true},
	} {
		e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusOK, tc.github)
		r := e.fromPage(http.MethodPost, "/admin/signin/poll", "", url.Values{"device_code": {"dev-1"},
			"interval": {tc.interval}, "client_id": {"Iv1.other"}, "grant_type": {"refresh_token"}})
		body := string(r.body)
		if r.status != http.StatusOK || !strings.Contains(body, tc.want) {
			t.Errorf("%s at %ss: %d %s, want %s", tc.github, tc.interval, r.status, body, tc.want)
		}
		if retargeted := r.header.Get("HX-Retarget") == "#signin-body"; retargeted != tc.retarget {
			t.Errorf("%s: retargeted %v", tc.github, retargeted)
		}
		if strings.Contains(body, "Start again") != tc.retarget {
			t.Errorf("%s: Start again shown is not %v: %s", tc.github, tc.retarget, body)
		}
	}

	e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusOK, `{"access_token":"gho_x","token_type":"bearer"}`)
	r := e.fromPage(http.MethodPost, "/admin/signin/poll", "", url.Values{"device_code": {"dev-1"}})
	var trigger map[string]struct{ Token string }
	if err := json.Unmarshal([]byte(r.header.Get("HX-Trigger")), &trigger); err != nil || r.status != http.StatusOK {
		t.Fatalf("signed in %d %v: %v", r.status, r.header, err)
	}
	if trigger["guild:signed-in"].Token != "gho_x" || len(r.body) != 0 {
		t.Errorf("signed in: trigger %v, body %q", trigger, r.body)
	}

	want := url.Values{"client_id": {clientID}, "device_code": {"dev-1"},
		"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}}.Encode()
	for _, f := range e.oauth.Forms(cloudtest.AccessTokenPath) {
		if f.Encode() != want {
			t.Errorf("poll form %v, want %s", f, want)
		}
	}
}

// The token goes only to the one who polled, and only once signed in: a pending answer carries
// it nowhere, even when GitHub's pending reply has one.
func TestAdminSignInPollSendsNoTokenUntilSignedIn(t *testing.T) {
	e := newEnv(t)
	e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusOK, `{"error":"authorization_pending","access_token":"gho_secret"}`)
	r := e.fromPage(http.MethodPost, "/admin/signin/poll", "", url.Values{"device_code": {"dev-1"}})
	if r.status != http.StatusOK || strings.Contains(string(r.body), "gho_secret") {
		t.Fatalf("pending poll answered %d %s", r.status, r.body)
	}
	for name, values := range r.header {
		if strings.Contains(strings.Join(values, " "), "gho_secret") {
			t.Errorf("pending poll sent the token in %s", name)
		}
	}
}

func TestAdminSignInPollRefusals(t *testing.T) {
	e := newEnv(t)
	e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusOK, `{"error":"authorization_pending"}`)
	big := url.Values{"device_code": {strings.Repeat("d", maxSignInPoll)}}
	e.fromPage(http.MethodPost, "/admin/signin/poll", "", big).refused(t, http.StatusRequestEntityTooLarge, wire.CodeTooLarge)
	e.fromPage(http.MethodPost, "/admin/signin/poll", "", url.Values{}).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	e.fromPage(http.MethodPost, "/admin/signin/poll", "", url.Values{"device_code": {"  "}}).
		refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusOK, `{"error":"incorrect_device_code","error_description":"not valid"}`)
	e.fromPage(http.MethodPost, "/admin/signin/poll", "", url.Values{"device_code": {"dev-x"}}).
		refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	if n := len(e.oauth.Forms(cloudtest.AccessTokenPath)); n != 1 {
		t.Fatalf("GitHub was asked %d times, want only for the good body", n)
	}
}

// A request that is not the page's htmx (no HX-Request header, as a form another site posts
// would be) is refused before GitHub is asked anything.
func TestAdminSignInNeedsThePage(t *testing.T) {
	e := newEnv(t)
	e.oauth.Answer(cloudtest.DeviceCodePath, http.StatusOK, `{"device_code":"dev-1","user_code":"U","interval":5}`)
	e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusOK, `{"access_token":"gho_x"}`)
	e.do(http.MethodPost, "/admin/signin", "", nil).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	e.do(http.MethodPost, "/admin/signin/poll", "", []byte("device_code=dev-1")).
		refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	if n := len(e.oauth.Forms(cloudtest.DeviceCodePath)) + len(e.oauth.Forms(cloudtest.AccessTokenPath)); n != 0 {
		t.Fatalf("GitHub was asked %d times", n)
	}
}

func TestAdminSignInWithGitHubDown(t *testing.T) {
	e := newEnv(t)
	e.oauth.Answer(cloudtest.DeviceCodePath, http.StatusBadGateway, ``)
	e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusServiceUnavailable, ``)
	e.fromPage(http.MethodPost, "/admin/signin", "", nil).refused(t, http.StatusServiceUnavailable, wire.CodeGitHubUnreachable)
	e.fromPage(http.MethodPost, "/admin/signin/poll", "", url.Values{"device_code": {"dev-1"}}).
		refused(t, http.StatusServiceUnavailable, wire.CodeGitHubUnreachable)
	e.oauth.Answer(cloudtest.DeviceCodePath, http.StatusOK, `{"error":"unauthorized_client","error_description":"no app"}`)
	e.fromPage(http.MethodPost, "/admin/signin", "", nil).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	e.oauth.Close() // nothing listens there any more
	e.fromPage(http.MethodPost, "/admin/signin", "", nil).refused(t, http.StatusServiceUnavailable, wire.CodeGitHubUnreachable)
}

// The JSON sign-in relays the htmx page replaced are gone.
func TestAdminJSONSignInRelaysAreGone(t *testing.T) {
	e := newEnv(t)
	for _, path := range []string{"/v1/admin/signin", "/v1/admin/signin/poll"} {
		if r := e.do(http.MethodPost, path, "", []byte(`{}`)); r.status != http.StatusNotFound && r.status != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: %d %s", path, r.status, r.body)
		}
	}
}
