// Package conformance is the contract of the Guild cloud service: the routes, answers, feed events
// and access refusals the Guild client relies on, checked from outside over HTTP. Both the real
// service and the fake cloud Guild's client tests run against must pass Run, so a behaviour the
// client depends on cannot drift between them unnoticed. It uses only net/http, wire and
// cloudtest, so any implementation in any repo can run it.
package conformance

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/cloudapi/cloudtest"
	"github.com/nickreck/guild/cloudapi/wire"
)

// Start starts a cloud service for one test that checks tokens with gh and whose idle feeds ping
// every ping, and returns its base URL. It stops the service in t.Cleanup.
type Start func(t *testing.T, gh *cloudtest.GitHub, ping time.Duration) string

// Run checks the cloud service that start starts against the contract, one fresh service per
// subtest.
func Run(t *testing.T, start Start) {
	t.Run("SignIn", func(t *testing.T) { testSignIn(t, start) })
	t.Run("Machines", func(t *testing.T) { testMachines(t, start) })
	t.Run("RepoAccess", func(t *testing.T) { testRepoAccess(t, start) })
	t.Run("Records", func(t *testing.T) { testRecords(t, start) })
	t.Run("Feed", func(t *testing.T) { testFeed(t, start) })
	t.Run("FeedPing", func(t *testing.T) { testFeedPing(t, start) })
	t.Run("Presence", func(t *testing.T) { testPresence(t, start) })
	t.Run("Commands", func(t *testing.T) { testCommands(t, start) })
	t.Run("MachineCommands", func(t *testing.T) { testMachineCommands(t, start) })
	t.Run("Push", func(t *testing.T) { testPush(t, start) })
	t.Run("Replies", func(t *testing.T) { testReplies(t, start) })
	t.Run("Telemetry", func(t *testing.T) { testTelemetry(t, start) })
	t.Run("Estimates", func(t *testing.T) { testEstimates(t, start) })
	t.Run("Routes", func(t *testing.T) { testRoutes(t, start) })
}

// The accounts of every test. Alice and Bob may write acme/app, Carol may only read it, and
// Dave sees it but may not read it.
const (
	alice = "tok-alice"
	bob   = "tok-bob"
	carol = "tok-carol"
	dave  = "tok-dave"
	repo  = "acme/app"
	// noToken sends a request with no Authorization header.
	noToken = ""
)

// idleFeed is the ping interval of the tests that do not look for pings: long enough that none
// arrives while they run.
const idleFeed = time.Hour

// requests sends every request but the feed's, which lasts until its test ends. A service that
// never answers fails the test at the same deadline a missing feed event does.
var requests = &http.Client{Timeout: eventWait}

// cloud is a started service and the accounts it knows.
type cloud struct {
	t   *testing.T
	url string
}

// newCloud starts a service whose feeds ping every ping, with the four accounts set up.
func newCloud(t *testing.T, start Start, ping time.Duration) *cloud {
	t.Helper()
	gh := cloudtest.NewGitHub(t)
	for _, u := range []struct {
		token, login string
		id           int64
		perm         cloudtest.Perm
	}{
		{alice, "alice", 1, cloudtest.Write},
		{bob, "bob", 2, cloudtest.Write},
		{carol, "carol", 3, cloudtest.Read},
		{dave, "dave", 4, cloudtest.None},
	} {
		gh.SetUser(u.token, u.login, u.id)
		gh.SetRepo(u.token, repo, u.perm)
	}
	return &cloud{t: t, url: start(t, gh, ping)}
}

// request is one request to the service: who sends it, and its body (nil for none, a string or
// []byte as is, anything else as JSON).
type request struct {
	token        string
	method, path string
	body         any
	header       http.Header
}

// do sends r and returns the status and the body of the answer.
func (c *cloud) do(r request) (int, []byte) {
	c.t.Helper()
	resp := c.send(r)
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		c.t.Fatalf("%s %s: reading the answer: %v", r.method, r.path, err)
	}
	return resp.StatusCode, raw
}

// send sends r and returns the response, whose body the caller closes.
func (c *cloud) send(r request) *http.Response {
	c.t.Helper()
	req, err := http.NewRequest(r.method, c.url+r.path, bodyReader(c.t, r.body))
	if err != nil {
		c.t.Fatal(err)
	}
	for k, v := range r.header {
		req.Header[k] = v
	}
	if r.token != noToken {
		req.Header.Set("Authorization", "Bearer "+r.token)
	}
	if r.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := requests.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", r.method, r.path, err)
	}
	return resp
}

func bodyReader(t *testing.T, body any) io.Reader {
	t.Helper()
	switch b := body.(type) {
	case nil:
		return nil
	case string:
		return strings.NewReader(b)
	case []byte:
		return bytes.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		return bytes.NewReader(raw)
	}
}

// want sends r, fails the test unless the answer has the status, and decodes its body into out
// (nil to skip it).
func (c *cloud) want(status int, r request, out any) {
	c.t.Helper()
	got, raw := c.do(r)
	if got != status {
		c.t.Fatalf("%s %s: %d %s, want %d", r.method, r.path, got, raw, status)
	}
	if out == nil {
		return
	}
	if err := json.Unmarshal(raw, out); err != nil {
		c.t.Fatalf("%s %s: %v in %s", r.method, r.path, err, raw)
	}
}

// refused sends r and fails the test unless the service refuses it with the status and the wire
// error code.
func (c *cloud) refused(status int, code string, r request) {
	c.t.Helper()
	var e wire.Error
	c.want(status, r, &e)
	if e.Code != code || e.Error == "" {
		c.t.Errorf("%s %s: error %+v, want code %q and a message", r.method, r.path, e, code)
	}
}

// bind binds the machine to the account of token, syncing repos.
func (c *cloud) bind(token, machineID string, repos ...string) wire.Machine {
	c.t.Helper()
	var m wire.Machine
	c.want(http.StatusOK, request{token: token, method: http.MethodPost, path: "/v1/machines",
		body: wire.MachineBind{MachineID: machineID, Name: machineID, Repos: repos}}, &m)
	return m
}

// put writes a record of acme/app from the machine and returns what the service stored.
func (c *cloud) put(token, machineID, kind, id string, version int64, body string) wire.Record {
	c.t.Helper()
	var rec wire.Record
	c.want(http.StatusOK, putRecord(token, kind, id, wire.RecordPut{MachineID: machineID, Version: version, Body: json.RawMessage(body)}), &rec)
	return rec
}

// putRecord is the request that writes a record of acme/app.
func putRecord(token, kind, id string, put wire.RecordPut) request {
	return request{token: token, method: http.MethodPut, path: repoPath("records", kind, id), body: put}
}

// repoPath is the path of an acme/app route.
func repoPath(rest ...string) string {
	return "/v1/repos/" + repo + "/" + strings.Join(rest, "/")
}

// sendCommand posts a command to acme/app and returns the status and the command.
func (c *cloud) sendCommand(token string, post wire.CommandPost) (int, wire.Command) {
	c.t.Helper()
	got, raw := c.do(request{token: token, method: http.MethodPost, path: repoPath("commands"), body: post})
	var cmd wire.Command
	if got/100 == 2 {
		if err := json.Unmarshal(raw, &cmd); err != nil {
			c.t.Fatalf("POST commands: %v in %s", err, raw)
		}
	}
	return got, cmd
}

// newCommand posts a command the service must take as new.
func (c *cloud) newCommand(token string, post wire.CommandPost) wire.Command {
	c.t.Helper()
	got, cmd := c.sendCommand(token, post)
	if got != http.StatusCreated || cmd.ID == "" || cmd.Status != wire.StatusPending {
		c.t.Fatalf("POST commands %+v: %d %+v, want a new pending command", post, got, cmd)
	}
	return cmd
}

// result posts the result of a command of acme/app.
func result(token, cid string, res wire.CommandResult) request {
	return request{token: token, method: http.MethodPost, path: repoPath("commands", cid, "result"), body: res}
}

// message is a work.message command on the work item id.
func message(id, idemKey string) wire.CommandPost {
	return wire.CommandPost{Kind: wire.KindWork, ID: id, Action: wire.ActionWorkMessage,
		Args: json.RawMessage(`{"text":"hello"}`), IdemKey: idemKey}
}
