//go:build integration

package cloud

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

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

func TestAdminSignInRelaysTheDeviceFlow(t *testing.T) {
	e := newEnv(t)
	e.oauth.Answer(cloudtest.DeviceCodePath, http.StatusOK, `{"device_code":"dev-1","user_code":"ABCD-1234",
		"verification_uri":"https://github.com/login/device","expires_in":900,"interval":5}`)
	var started wire.AdminSignIn
	e.do(http.MethodPost, "/v1/admin/signin", "", []byte(`{"client_id":"Iv1.other"}`)).ok(t, http.StatusOK, &started)
	want := wire.AdminSignIn{DeviceCode: "dev-1", UserCode: "ABCD-1234",
		VerificationURI: "https://github.com/login/device", ExpiresIn: 900, Interval: 5}
	if started != want {
		t.Fatalf("signin %+v, want %+v", started, want)
	}
	if forms := e.oauth.Forms(cloudtest.DeviceCodePath); len(forms) != 1 || forms[0].Get("client_id") != clientID {
		t.Fatalf("device code forms %v", forms)
	}

	for _, tc := range []struct {
		github string
		want   wire.AdminSignInState
	}{
		{`{"error":"authorization_pending"}`, wire.AdminSignInState{Status: wire.SignInPending}},
		{`{"error":"slow_down","interval":10}`, wire.AdminSignInState{Status: wire.SignInSlowDown, Interval: 10}},
		{`{"error":"expired_token"}`, wire.AdminSignInState{Status: wire.SignInExpired}},
		{`{"error":"access_denied"}`, wire.AdminSignInState{Status: wire.SignInDenied}},
		{`{"access_token":"gho_x","token_type":"bearer"}`, wire.AdminSignInState{Status: wire.SignInDone, AccessToken: "gho_x"}},
	} {
		e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusOK, tc.github)
		var got wire.AdminSignInState
		e.do(http.MethodPost, "/v1/admin/signin/poll", "",
			[]byte(`{"device_code":"dev-1","client_id":"Iv1.other","grant_type":"refresh_token"}`)).ok(t, http.StatusOK, &got)
		if got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.github, got, tc.want)
		}
	}
	want2 := url.Values{"client_id": {clientID}, "device_code": {"dev-1"},
		"grant_type": {"urn:ietf:params:oauth:grant-type:device_code"}}.Encode()
	for _, f := range e.oauth.Forms(cloudtest.AccessTokenPath) {
		if f.Encode() != want2 {
			t.Errorf("poll form %v, want %s", f, want2)
		}
	}
}

// The token goes only to the one who polled: the pending answers carry no access_token key.
func TestAdminSignInPollSendsNoTokenUntilSignedIn(t *testing.T) {
	e := newEnv(t)
	e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusOK, `{"error":"authorization_pending","access_token":"x"}`)
	r := e.do(http.MethodPost, "/v1/admin/signin/poll", "", wire.AdminSignInPoll{DeviceCode: "dev-1"})
	var raw map[string]json.RawMessage
	r.ok(t, http.StatusOK, &raw)
	if _, ok := raw["access_token"]; ok {
		t.Fatalf("pending poll answered %s", r.body)
	}
}

func TestAdminSignInPollRefusals(t *testing.T) {
	e := newEnv(t)
	e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusOK, `{"error":"authorization_pending"}`)
	big := []byte(`{"device_code":"` + strings.Repeat("d", maxSignInPoll) + `"}`)
	e.do(http.MethodPost, "/v1/admin/signin/poll", "", big).refused(t, http.StatusRequestEntityTooLarge, wire.CodeTooLarge)
	e.do(http.MethodPost, "/v1/admin/signin/poll", "", wire.AdminSignInPoll{}).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusOK, `{"error":"incorrect_device_code","error_description":"not valid"}`)
	e.do(http.MethodPost, "/v1/admin/signin/poll", "", wire.AdminSignInPoll{DeviceCode: "dev-x"}).
		refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	if n := len(e.oauth.Forms(cloudtest.AccessTokenPath)); n != 1 {
		t.Fatalf("GitHub was asked %d times, want only for the good body", n)
	}
}

func TestAdminSignInWithGitHubDown(t *testing.T) {
	e := newEnv(t)
	e.oauth.Answer(cloudtest.DeviceCodePath, http.StatusBadGateway, ``)
	e.oauth.Answer(cloudtest.AccessTokenPath, http.StatusServiceUnavailable, ``)
	e.do(http.MethodPost, "/v1/admin/signin", "", nil).refused(t, http.StatusServiceUnavailable, wire.CodeGitHubUnreachable)
	e.do(http.MethodPost, "/v1/admin/signin/poll", "", wire.AdminSignInPoll{DeviceCode: "dev-1"}).
		refused(t, http.StatusServiceUnavailable, wire.CodeGitHubUnreachable)
	e.oauth.Close() // nothing listens there any more
	e.do(http.MethodPost, "/v1/admin/signin", "", nil).refused(t, http.StatusServiceUnavailable, wire.CodeGitHubUnreachable)
}
