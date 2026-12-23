//go:build integration

package cloud

import (
	"net/http"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/cloudtest"
	"github.com/nickreck/guild/internal/cloud/ghauth"
	"github.com/nickreck/guild/internal/cloud/wire"
)

func TestHealthzNeedsNoSignIn(t *testing.T) {
	e := newEnv(t)
	r := e.do(http.MethodGet, "/healthz", "", nil)
	if r.status != http.StatusOK || string(r.body) != "ok" {
		t.Fatalf("healthz: %d %q", r.status, r.body)
	}
	if n := e.gh.Requests(); n != 0 {
		t.Fatalf("healthz asked GitHub %d times", n)
	}
}

func TestMe(t *testing.T) {
	e := newEnv(t)
	var me wire.Me
	e.do(http.MethodGet, "/v1/me", alice, nil).ok(t, http.StatusOK, &me)
	if me != (wire.Me{Login: "Alice", ID: 1}) {
		t.Fatalf("me: %+v", me)
	}
}

func TestRejectedTokenIs401(t *testing.T) {
	e := newEnv(t)
	e.gh.SetStatus("tok-revoked", http.StatusUnauthorized)
	for _, tc := range []struct{ method, path, token string }{
		{http.MethodGet, "/v1/me", ""},
		{http.MethodGet, "/v1/me", "tok-unknown"},
		{http.MethodGet, "/v1/me", "tok-revoked"},
		{http.MethodGet, "/v1/machines", "tok-unknown"},
		{http.MethodGet, "/v1/repos/" + repo + "/records", "tok-unknown"},
		{http.MethodGet, "/v1/repos/" + repo + "/feed", "tok-unknown"},
	} {
		t.Run(tc.path+tc.token, func(t *testing.T) {
			e.do(tc.method, tc.path, tc.token, nil).refused(t, http.StatusUnauthorized, wire.CodeGitHub)
		})
	}
}

func TestMissingRepoAccessIs403(t *testing.T) {
	e := newEnv(t)
	e.bind(carol, "carol-mac", repo)
	records := "/v1/repos/" + repo + "/records"
	// No access at all: neither read nor write.
	e.do(http.MethodGet, records, dave, nil).refused(t, http.StatusForbidden, wire.CodeRepo)
	e.do(http.MethodGet, "/v1/repos/acme/hidden/records", alice, nil).refused(t, http.StatusForbidden, wire.CodeRepo)
	e.do(http.MethodGet, "/v1/repos/"+repo+"/commands/c1", dave, nil).refused(t, http.StatusForbidden, wire.CodeRepo)
	if f := e.openFeed(dave, "", ""); f.status != http.StatusForbidden {
		t.Fatalf("feed without pull: %d", f.status)
	}
	// Pull only: reading works, writing and commands do not.
	e.do(http.MethodGet, records, carol, nil).ok(t, http.StatusOK, nil)
	e.put(carol, "carol-mac", wire.KindWork, "w1", 1, `{}`).refused(t, http.StatusForbidden, wire.CodeRepo)
	e.send(carol, message("w1", "k1")).refused(t, http.StatusForbidden, wire.CodeRepo)
	e.result(carol, "c1", wire.CommandResult{Status: wire.StatusDone}).refused(t, http.StatusForbidden, wire.CodeRepo)
}

func TestGitHubDownFailsClosedUnlessCached(t *testing.T) {
	e := newEnv(t)
	e.gh.SetStatus("tok-new", http.StatusServiceUnavailable)
	records := "/v1/repos/" + repo + "/records"
	e.do(http.MethodGet, "/v1/me", "tok-new", nil).refused(t, http.StatusServiceUnavailable, wire.CodeGitHubUnreachable)
	e.do(http.MethodGet, records, "tok-new", nil).refused(t, http.StatusServiceUnavailable, wire.CodeGitHubUnreachable)

	e.do(http.MethodGet, records, alice, nil).ok(t, http.StatusOK, nil)
	e.gh.SetStatus(alice, http.StatusServiceUnavailable)
	e.do(http.MethodGet, records, alice, nil).ok(t, http.StatusOK, nil) // the cached answers stand in
	e.clock.Add(ghauth.CheckTTL)
	e.do(http.MethodGet, records, alice, nil).refused(t, http.StatusServiceUnavailable, wire.CodeGitHubUnreachable)
}

func TestGitHubUnreachableIs503(t *testing.T) {
	e := newEnv(t)
	e.gh.Close() // nothing listens there any more
	e.do(http.MethodGet, "/v1/me", alice, nil).refused(t, http.StatusServiceUnavailable, wire.CodeGitHubUnreachable)
}

func TestAccessIsCachedForFiveMinutes(t *testing.T) {
	e := newEnv(t)
	records := "/v1/repos/" + repo + "/records"
	e.do(http.MethodGet, records, carol, nil).ok(t, http.StatusOK, nil)
	if n := e.gh.Requests(); n != 2 {
		t.Fatalf("first request asked GitHub %d times, want /user and the repo", n)
	}
	e.gh.SetRepo(carol, repo, cloudtest.None)
	e.clock.Add(ghauth.CheckTTL - time.Second)
	e.do(http.MethodGet, records, carol, nil).ok(t, http.StatusOK, nil)
	if n := e.gh.Requests(); n != 2 {
		t.Fatalf("within five minutes GitHub was asked %d times", n)
	}
	e.clock.Add(time.Second)
	e.do(http.MethodGet, records, carol, nil).refused(t, http.StatusForbidden, wire.CodeRepo)
	if n := e.gh.Requests("/user"); n != 2 {
		t.Fatalf("/user asked %d times, want again after five minutes", n)
	}
	if n := e.gh.Requests("/repos/" + repo); n != 2 {
		t.Fatalf("repo asked %d times, want again after five minutes", n)
	}
}

func TestRepoPathIsCheckedAndLowercased(t *testing.T) {
	e := newEnv(t)
	e.do(http.MethodGet, "/v1/repos/Acme/App/records", alice, nil).ok(t, http.StatusOK, nil)
	if n := e.gh.Requests("/repos/acme/app"); n != 1 {
		t.Fatalf("GitHub was asked about acme/app %d times: the slug is not lowercased", n)
	}
	e.do(http.MethodGet, "/v1/repos/.acme/app/records", alice, nil).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
	e.do(http.MethodGet, "/v1/repos/acme/a$b/records", alice, nil).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
}

func TestMachines(t *testing.T) {
	e := newEnv(t)
	var m wire.Machine
	e.do(http.MethodPost, "/v1/machines", alice, wire.MachineBind{MachineID: "m1", Name: " Studio ", Repos: []string{"Acme/App", "acme/app", "acme/other"}}).
		ok(t, http.StatusOK, &m)
	if m.Name != "Studio" || len(m.Repos) != 2 || m.Repos[0] != repo || m.Repos[1] != "acme/other" || !m.LastSeenAt.Equal(e.clock.Now()) {
		t.Fatalf("bound machine: %+v", m)
	}
	// Binding again updates it.
	e.clock.Add(time.Minute)
	e.do(http.MethodPost, "/v1/machines", alice, wire.MachineBind{MachineID: "m1", Name: "Laptop", Repos: []string{repo}}).
		ok(t, http.StatusOK, nil)
	e.bind(alice, "m0")
	e.bind(bob, "m2", repo)

	var mine []wire.Machine
	e.do(http.MethodGet, "/v1/machines", alice, nil).ok(t, http.StatusOK, &mine)
	if len(mine) != 2 || mine[0].MachineID != "m1" || mine[0].Name != "Laptop" || len(mine[0].Repos) != 1 ||
		!mine[0].LastSeenAt.Equal(e.clock.Now()) || mine[1].MachineID != "m0" || mine[1].Repos == nil {
		t.Fatalf("alice's machines: %+v", mine)
	}
	var bobs []wire.Machine
	e.do(http.MethodGet, "/v1/machines", bob, nil).ok(t, http.StatusOK, &bobs)
	if len(bobs) != 1 || bobs[0].MachineID != "m2" {
		t.Fatalf("bob's machines: %+v", bobs)
	}
	r := e.do(http.MethodGet, "/v1/machines", carol, nil)
	if r.status != http.StatusOK || string(r.body) != "[]\n" {
		t.Fatalf("carol's machines: %d %s", r.status, r.body)
	}
}

func TestMachineBoundToAnotherAccountIs409(t *testing.T) {
	e := newEnv(t)
	e.bind(alice, "m1", repo)
	e.do(http.MethodPost, "/v1/machines", bob, wire.MachineBind{MachineID: "m1", Name: "mine now"}).
		refused(t, http.StatusConflict, wire.CodeMachine)
	var mine []wire.Machine
	e.do(http.MethodGet, "/v1/machines", alice, nil).ok(t, http.StatusOK, &mine)
	if len(mine) != 1 || mine[0].Name != "m1" {
		t.Fatalf("the refused bind changed the machine: %+v", mine)
	}
}

func TestBadMachineBinds(t *testing.T) {
	e := newEnv(t)
	long := make([]byte, maxNameLen+1)
	for i := range long {
		long[i] = 'x'
	}
	for name, b := range map[string]wire.MachineBind{
		"no id":     {Name: "x"},
		"bad id":    {MachineID: "a b"},
		"bad repo":  {MachineID: "m1", Repos: []string{"no-slash"}},
		"long name": {MachineID: "m1", Name: string(long)},
	} {
		t.Run(name, func(t *testing.T) {
			e.do(http.MethodPost, "/v1/machines", alice, b).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
		})
	}
	e.do(http.MethodPost, "/v1/machines", alice, []byte(`{"machine_id":`)).refused(t, http.StatusBadRequest, wire.CodeBadRequest)
}
