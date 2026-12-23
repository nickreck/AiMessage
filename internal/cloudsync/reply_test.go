//go:build integration

package cloudsync

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/nickreck/guild/internal/cloud/wire"
)

// replyOf reads the reply to the command as token's account sees it, and the status of the read.
func (w *world) replyOf(token, cid string) (wire.StoredReply, int) {
	w.t.Helper()
	req, err := http.NewRequest(http.MethodGet, w.cloud.URL+"/v1/me/records/reply/"+cid, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		w.t.Fatal(err)
	}
	defer resp.Body.Close()
	var got wire.StoredReply
	if resp.StatusCode == http.StatusOK {
		if err := json.NewDecoder(resp.Body).Decode(&got); err != nil {
			w.t.Fatal(err)
		}
	}
	return got, resp.StatusCode
}

// sameJSON reports whether two JSON texts hold the same value.
func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("%s: %v", a, err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return reflect.DeepEqual(x, y)
}

// A teammate's ship_text runs on the session's Mac, and the answer, cleaned as a record body is,
// goes to the teammate who asked, not to the session's owner.
func TestAReplyGoesToItsSenderCleaned(t *testing.T) {
	w := newWorld(t)
	a, b := w.newMac("alice"), w.newMac("bob")
	a.local.set(appSlug, Snapshot{Kind: wire.KindSession, ID: "s1", Body: SessionBody{ID: "s1", Name: "Alice's errand"}})
	answer := `{"title":"Fix the totals","body":"Changed ` + filepath.Join(a.app, "totals.go") + `, see ghp_` + strings.Repeat("a", 36) + `"}`
	a.local.reply = func(wire.Command) (json.RawMessage, error) { return json.RawMessage(answer), nil }
	a.Start()
	b.Start()
	waitUntil(t, "bob mirrors alice's errand", func() bool {
		recs, _ := b.Records(appSlug, wire.KindSession)
		return len(recs) == 1
	})

	cmd := send(t, b, wire.CommandPost{Kind: wire.KindSession, ID: "s1", Action: wire.ActionSessionShipText})
	if cmd.Status != wire.StatusDone {
		t.Fatalf("ship_text: %+v", cmd)
	}
	got, code := w.replyOf(b.token(), cmd.ID)
	if code != http.StatusOK || got.Kind != wire.ReplyShipText || got.Status != wire.ReplyOK || got.MachineID != a.machine(t) {
		t.Fatalf("bob's reply: %d %+v", code, got)
	}
	var text struct{ Title, Body string }
	if err := json.Unmarshal(got.Body, &text); err != nil {
		t.Fatal(err)
	}
	if text.Title != "Fix the totals" || text.Body != "Changed [repo]/totals.go, see [REDACTED:github_token]" {
		t.Errorf("the reply is not the cleaned answer: %+v", text)
	}
	if _, code := w.replyOf(a.token(), cmd.ID); code != http.StatusNotFound {
		t.Errorf("alice read bob's reply: %d", code)
	}
}

// An analytics.report on the person's own Mac replies with the route's answer, cleaned as a
// record body is: its numbers exactly as they were, no folder of this Mac and no secret.
func TestAnAnalyticsReportRepliesWithTheAnswer(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	answer := func(repo, note string) string {
		return `{"period":"week","total_usd":12.5,"micros":9007199254740993,"rows":[{"repo":"` + repo + `","hours":3,"note":"` + note + `"}]}`
	}
	key := "ghp_" + strings.Repeat("a", 36)
	a.local.reply = func(c wire.Command) (json.RawMessage, error) {
		if c.Action != wire.ActionAnalyticsReport || string(c.Args) != `{"view":"overview","period":"week"}` {
			t.Errorf("asked %s %s", c.Action, c.Args)
		}
		return json.RawMessage(answer(filepath.Join(a.app, "web"), "token "+key)), nil
	}
	a.sync()
	a.Start()
	cmd := send(t, a, wire.CommandPost{Kind: wire.KindMachine, ID: a.machine(t), Action: wire.ActionAnalyticsReport,
		Args: json.RawMessage(`{"view":"overview","period":"week"}`)})
	if cmd.Status != wire.StatusDone {
		t.Fatalf("analytics.report: %+v", cmd)
	}
	got, code := w.replyOf(a.token(), cmd.ID)
	want := answer("[repo]/web", "token [REDACTED:github_token]")
	if code != http.StatusOK || got.Kind != wire.ReplyAnalytics || got.Status != wire.ReplyOK || !sameJSON(t, got.Body, []byte(want)) {
		t.Errorf("the reply: %d %+v, want the body %s", code, got, want)
	}
	if !strings.Contains(string(got.Body), "9007199254740993") {
		t.Errorf("a number changed on the way: %s", got.Body)
	}
	if n := len(a.local.ran()); n != 1 {
		t.Errorf("the report ran %d times", n)
	}
}

// A failed or refused answer is an error reply, its reason cleaned, and the command fails or is
// rejected. An answer the cloud would refuse for its size is an error reply too.
func TestAnAnswerThatFailsIsAnErrorReply(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	a.sync()
	a.Start()
	report := func() (wire.Command, wire.StoredReply) {
		t.Helper()
		cmd := send(t, a, wire.CommandPost{Kind: wire.KindMachine, ID: a.machine(t), Action: wire.ActionAnalyticsReport,
			Args: json.RawMessage(`{"view":"schema"}`)})
		got, code := w.replyOf(a.token(), cmd.ID)
		if code != http.StatusOK {
			t.Fatalf("no reply to %+v: %d", cmd, code)
		}
		return cmd, got
	}
	for _, c := range []struct {
		name   string
		answer func(wire.Command) (json.RawMessage, error)
		status string
		want   string
	}{
		{"failed", func(wire.Command) (json.RawMessage, error) {
			return nil, errors.New("cannot read " + filepath.Join(a.app, "guild.db"))
		}, wire.StatusFailed, "cannot read [repo]/guild.db"},
		{"refused", func(wire.Command) (json.RawMessage, error) { return nil, Reject(errors.New("not now")) }, wire.StatusRejected, "not now"},
		{"too large", func(wire.Command) (json.RawMessage, error) {
			return json.RawMessage(`"` + strings.Repeat("x", wire.MaxBody) + `"`), nil
		}, wire.StatusFailed, errReplyTooLarge.Error()},
	} {
		a.local.mu.Lock()
		a.local.reply = c.answer
		a.local.mu.Unlock()
		cmd, got := report()
		if cmd.Status != c.status {
			t.Errorf("%s: the command %+v, want %s", c.name, cmd, c.status)
		}
		if got.Status != wire.ReplyError || got.Error != c.want || len(got.Body) != 0 {
			t.Errorf("%s: the reply %+v, want an error %q", c.name, got, c.want)
		}
	}
}

// replyCloud is a cloud that takes replies (or refuses them with refuse) and results, and keeps
// what it was sent in order.
type replyCloud struct {
	mu      sync.Mutex
	calls   []string
	replies map[string]wire.ReplyPut
	results map[string]wire.CommandResult
}

func newReplyCloud(t *testing.T, refuse int) (*replyCloud, *client) {
	t.Helper()
	rc := &replyCloud{replies: map[string]wire.ReplyPut{}, results: map[string]wire.CommandResult{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rc.mu.Lock()
		defer rc.mu.Unlock()
		rc.calls = append(rc.calls, r.Method+" "+r.URL.Path)
		switch cid, isResult := strings.CutSuffix(strings.TrimPrefix(r.URL.Path, "/v1/repos/acme/app/commands/"), "/result"); {
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/v1/me/records/reply/") && refuse != 0:
			w.WriteHeader(refuse)
			_, _ = w.Write([]byte(`{"error":"refused","code":"bad_request"}`))
			return
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/v1/me/records/reply/"):
			var put wire.ReplyPut
			if err := json.NewDecoder(r.Body).Decode(&put); err != nil {
				t.Error(err)
			}
			rc.replies[strings.TrimPrefix(r.URL.Path, "/v1/me/records/reply/")] = put
		case r.Method == http.MethodPost && isResult:
			var res wire.CommandResult
			if err := json.NewDecoder(r.Body).Decode(&res); err != nil {
				t.Error(err)
			}
			rc.results[cid] = res
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	}))
	t.Cleanup(srv.Close)
	return rc, &client{base: srv.URL, http: srv.Client(), token: func(context.Context, string) (string, error) { return "t", nil }}
}

// The reply is sent before the result, as the cloud takes it only while the command is pending;
// a reply the cloud refuses fails the command.
func TestTheReplyGoesBeforeTheResult(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	a.sync()
	r := Repo{Name: "app", Path: a.app, Slug: appSlug}
	machine := a.machine(t)
	cmd := wire.Command{ID: "c1", Kind: wire.KindMachine, TargetID: machine, Action: wire.ActionAnalyticsReport,
		Args: json.RawMessage(`{"view":"questions"}`)}
	a.local.reply = func(wire.Command) (json.RawMessage, error) { return json.RawMessage(`{"questions":[]}`), nil }

	rc, c := newReplyCloud(t, 0)
	if err := a.answer(context.Background(), c, machine, r, cmd); err != nil {
		t.Fatal(err)
	}
	want := []string{"PUT /v1/me/records/reply/c1", "POST /v1/repos/acme/app/commands/c1/result"}
	if !reflect.DeepEqual(rc.calls, want) {
		t.Errorf("the cloud was sent %v, want %v", rc.calls, want)
	}
	put := rc.replies["c1"]
	if put.MachineID != machine || put.Body.CommandID != "c1" || put.Body.Kind != wire.ReplyAnalytics || string(put.Body.Body) != `{"questions":[]}` {
		t.Errorf("the reply %+v", put)
	}
	if res := rc.results["c1"]; res.Status != wire.StatusDone {
		t.Errorf("the result %+v", res)
	}

	refusing, c := newReplyCloud(t, http.StatusBadRequest)
	cmd.ID = "c2"
	if err := a.answer(context.Background(), c, machine, r, cmd); err != nil {
		t.Fatal(err)
	}
	if res := refusing.results["c2"]; res.Status != wire.StatusFailed || !strings.Contains(res.Message, "sending the reply to the cloud") {
		t.Errorf("the result of a refused reply %+v", res)
	}
}

// A command that asks for no reply sends none.
func TestACommandWithoutAReplySendsNone(t *testing.T) {
	w := newWorld(t)
	a := w.newMac("alice")
	a.local.set(appSlug, todo("t1", "mine"))
	a.sync()
	r := Repo{Name: "app", Path: a.app, Slug: appSlug}
	rc, c := newReplyCloud(t, 0)
	cmd := wire.Command{ID: "c1", Kind: wire.KindTodo, TargetID: "t1", Action: wire.ActionTodoUpdate, Args: json.RawMessage(`{"done":true}`)}
	if err := a.answer(context.Background(), c, a.machine(t), r, cmd); err != nil {
		t.Fatal(err)
	}
	if want := []string{"POST /v1/repos/acme/app/commands/c1/result"}; !reflect.DeepEqual(rc.calls, want) {
		t.Errorf("the cloud was sent %v, want %v", rc.calls, want)
	}
}
