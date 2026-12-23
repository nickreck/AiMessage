//go:build integration

package cloud

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/cloud/cloudtest"
	"github.com/nickreck/guild/internal/cloud/wire"
)

// The accounts every test has. Alice and Bob may write acme/app, Carol only read it, and Dave
// cannot see it. Erin is an admin of the admin repo, where Alice may only write.
const (
	alice     = "tok-alice"
	bob       = "tok-bob"
	carol     = "tok-carol"
	dave      = "tok-dave"
	erin      = "tok-erin"
	repo      = "acme/app"
	adminRepo = "acme/guild"
	clientID  = "Iv1.cloud"
)

// testEnv is a cloud service backed by a fake GitHub and a hand-moved clock.
type testEnv struct {
	t      *testing.T
	gh     *cloudtest.GitHub
	oauth  *cloudtest.OAuth
	clock  *cloudtest.Clock
	srv    *Server
	url    string
	dbPath string
}

// newEnv starts the service. Feeds ping every hour unless ping is given, so pings only show up
// in the tests that ask for them.
func newEnv(t *testing.T, ping ...time.Duration) *testEnv {
	t.Helper()
	return newEnvWith(t, func(o *Options) {
		if len(ping) > 0 {
			o.PingInterval = ping[0]
		}
	})
}

// newEnvWith starts the service with the options set changes.
func newEnvWith(t *testing.T, set func(*Options)) *testEnv {
	t.Helper()
	gh := cloudtest.NewGitHub(t)
	for _, u := range []struct {
		token, login string
		id           int64
		perm, admin  cloudtest.Perm
	}{
		{alice, "Alice", 1, cloudtest.Write, cloudtest.Write},
		{bob, "bob", 2, cloudtest.Write, cloudtest.None},
		{carol, "carol", 3, cloudtest.Read, cloudtest.None},
		{dave, "dave", 4, cloudtest.None, cloudtest.None},
		{erin, "erin", 5, cloudtest.None, cloudtest.Admin},
	} {
		gh.SetUser(u.token, u.login, u.id)
		gh.SetRepo(u.token, repo, u.perm)
		gh.SetRepo(u.token, "acme/other", cloudtest.Write)
		gh.SetRepo(u.token, adminRepo, u.admin)
	}
	oauth := cloudtest.NewOAuth(t)
	clock := cloudtest.NewClock()
	o := Options{DB: filepath.Join(t.TempDir(), "cloud.db"), GitHubAPI: gh.URL, GitHubURL: oauth.URL,
		GitHubClientID: clientID, AdminRepo: adminRepo, Now: clock.Now, PingInterval: time.Hour}
	set(&o)
	srv, err := New(o)
	if err != nil {
		t.Fatal(err)
	}
	hs := httptest.NewServer(srv)
	t.Cleanup(func() {
		hs.CloseClientConnections()
		hs.Close()
		if err := srv.Close(); err != nil {
			t.Error(err)
		}
	})
	return &testEnv{t: t, gh: gh, oauth: oauth, clock: clock, srv: srv, url: hs.URL, dbPath: o.DB}
}

// response is a status, headers and body the service answered.
type response struct {
	status int
	header http.Header
	body   []byte
}

// do sends a request with token (none when empty) and a JSON body (none when nil; a []byte is
// sent as it is).
func (e *testEnv) do(method, path, token string, body any) response {
	e.t.Helper()
	var r io.Reader
	switch b := body.(type) {
	case nil:
	case []byte:
		r = bytes.NewReader(b)
	default:
		data, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, e.url+path, r)
	if err != nil {
		e.t.Fatal(err)
	}
	return e.roundTrip(req, token)
}

// fromPage sends a request the way the admin page's htmx does: with HX-Request, the token (none
// when empty) and a form body (none when nil).
func (e *testEnv) fromPage(method, path, token string, form url.Values) response {
	e.t.Helper()
	var r io.Reader
	if form != nil {
		r = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequest(method, e.url+path, r)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("HX-Request", "true")
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return e.roundTrip(req, token)
}

// roundTrip sends req with token (none when empty) and reads the whole answer.
func (e *testEnv) roundTrip(req *http.Request, token string) response {
	e.t.Helper()
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		e.t.Fatal(err)
	}
	return response{resp.StatusCode, resp.Header, data}
}

// ok checks the response has the status and decodes its body into v (when not nil).
func (r response) ok(t *testing.T, status int, v any) {
	t.Helper()
	if r.status != status {
		t.Fatalf("status %d, want %d: %s", r.status, status, r.body)
	}
	if v != nil {
		if err := json.Unmarshal(r.body, v); err != nil {
			t.Fatalf("decode %s: %v", r.body, err)
		}
	}
}

// refused checks the response is an error with the status and code.
func (r response) refused(t *testing.T, status int, code string) {
	t.Helper()
	var e wire.Error
	r.ok(t, status, &e)
	if e.Code != code || e.Error == "" {
		t.Fatalf("error %+v, want code %q and a message", e, code)
	}
}

// bind binds a machine to the token's account, syncing the repos.
func (e *testEnv) bind(token, machineID string, repos ...string) {
	e.t.Helper()
	e.do(http.MethodPost, "/v1/machines", token, wire.MachineBind{MachineID: machineID, Name: machineID, Repos: repos}).
		ok(e.t, http.StatusOK, nil)
}

func recordPath(slug, kind, id string) string {
	return "/v1/repos/" + slug + "/records/" + kind + "/" + id
}

// put writes a record of repo and returns the response.
func (e *testEnv) put(token, machineID, kind, id string, version int64, body string) response {
	e.t.Helper()
	return e.do(http.MethodPut, recordPath(repo, kind, id), token,
		wire.RecordPut{MachineID: machineID, Version: version, Body: json.RawMessage(body)})
}

// mustPut writes a record of repo and returns what the service stored.
func (e *testEnv) mustPut(token, machineID, kind, id string, version int64, body string) wire.Record {
	e.t.Helper()
	var rec wire.Record
	e.put(token, machineID, kind, id, version, body).ok(e.t, http.StatusOK, &rec)
	return rec
}

// send posts a command to repo.
func (e *testEnv) send(token string, c wire.CommandPost) response {
	e.t.Helper()
	return e.do(http.MethodPost, "/v1/repos/"+repo+"/commands", token, c)
}

// mustSend posts a new command to repo and returns it.
func (e *testEnv) mustSend(token string, c wire.CommandPost) wire.Command {
	e.t.Helper()
	var cmd wire.Command
	e.send(token, c).ok(e.t, http.StatusCreated, &cmd)
	return cmd
}

// result posts a command's result.
func (e *testEnv) result(token, cid string, res wire.CommandResult) response {
	e.t.Helper()
	return e.do(http.MethodPost, "/v1/repos/"+repo+"/commands/"+cid+"/result", token, res)
}

func message(workID, idem string) wire.CommandPost {
	return wire.CommandPost{Kind: wire.KindWork, ID: workID, Action: wire.ActionWorkMessage,
		Args: json.RawMessage(`{"text":"hello"}`), IdemKey: idem}
}

// event is one server-sent event, or a comment (name ":", data the comment text).
type event struct {
	name, id, data string
}

// feed is an open feed stream read in the background.
type feed struct {
	t      *testing.T
	status int
	// start is the presence the feed sent first.
	start  wire.Presence
	events chan event
	closed chan struct{}
}

// openFeed opens the repo's feed as token, with the query (say "machine_id=m1") and the
// Last-Event-ID header when they are not empty, and reads the presence it sends first into
// start. It is closed when the test ends.
func (e *testEnv) openFeed(token, query, lastEventID string) *feed {
	e.t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	path := e.url + "/v1/repos/" + repo + "/feed"
	if query != "" {
		path += "?" + query
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	if err != nil {
		cancel()
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		cancel()
		e.t.Fatal(err)
	}
	f := &feed{t: e.t, status: resp.StatusCode, events: make(chan event, 100), closed: make(chan struct{})}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		cancel()
		close(f.closed)
		return f
	}
	if ct := resp.Header.Get("Content-Type"); ct != "text/event-stream" {
		e.t.Errorf("feed Content-Type %q", ct)
	}
	go func() {
		defer close(f.closed)
		emit := func(ev event) bool {
			select {
			case f.events <- ev:
				return true
			case <-ctx.Done():
				return false
			}
		}
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 0, 64*1024), 2*wire.MaxBody)
		var ev event
		for sc.Scan() {
			line := sc.Text()
			switch {
			case line == "" && ev == event{}: // the end of a comment
			case line == "":
				if !emit(ev) {
					return
				}
				ev = event{}
			case strings.HasPrefix(line, ":"):
				if !emit(event{name: ":", data: strings.TrimSpace(line[1:])}) {
					return
				}
			default:
				field, value, _ := strings.Cut(line, ": ")
				switch field {
				case "event":
					ev.name = value
				case "id":
					ev.id = value
				case "data":
					ev.data = value
				}
			}
		}
	}()
	e.t.Cleanup(func() {
		cancel()
		resp.Body.Close()
		<-f.closed
	})
	f.start = f.nextPresence()
	return f
}

// next returns the next event, failing the test after 15 seconds.
func (f *feed) next() event {
	f.t.Helper()
	select {
	case ev := <-f.events:
		return ev
	case <-f.closed:
		select {
		case ev := <-f.events:
			return ev
		default:
		}
		f.t.Fatal("the feed ended")
	case <-time.After(15 * time.Second):
		f.t.Fatal("timed out waiting for a feed event")
	}
	return event{}
}

// nextRecord returns the next event, which must be a record.
func (f *feed) nextRecord() wire.Record {
	f.t.Helper()
	var rec wire.Record
	f.decode(wire.EventRecord, &rec)
	return rec
}

// nextCommand returns the next event, which must be name and carry a command.
func (f *feed) nextCommand(name string) wire.Command {
	f.t.Helper()
	var c wire.Command
	f.decode(name, &c)
	return c
}

// nextPresence returns the next event, which must be a presence.
func (f *feed) nextPresence() wire.Presence {
	f.t.Helper()
	var p wire.Presence
	f.decode(wire.EventPresence, &p)
	return p
}

func (f *feed) decode(name string, v any) event {
	f.t.Helper()
	ev := f.next()
	if ev.name != name {
		f.t.Fatalf("event %q (%s), want %q", ev.name, ev.data, name)
	}
	if err := json.Unmarshal([]byte(ev.data), v); err != nil {
		f.t.Fatalf("decode %s: %v", ev.data, err)
	}
	return ev
}
