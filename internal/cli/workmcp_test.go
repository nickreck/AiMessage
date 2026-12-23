package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/client"
)

type fakeDaemon struct {
	mu    sync.Mutex
	calls []map[string]any
	fail  int // transport failures before answering
	reply any
	err   error
}

func (f *fakeDaemon) do(method, path string, in, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	raw, _ := json.Marshal(in)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	m["_path"] = path
	f.calls = append(f.calls, m)
	if f.fail > 0 {
		f.fail--
		return errors.New("connection refused")
	}
	if f.err != nil {
		return f.err
	}
	raw, _ = json.Marshal(map[string]any{"result": f.reply})
	return json.Unmarshal(raw, out)
}

func serve(t *testing.T, f *fakeDaemon, attempts int, lines ...string) []map[string]any {
	t.Helper()
	srv := workMCPServer("manager", workForward("S1", "tok", f.do, attempts, time.Millisecond), nil)
	var out bytes.Buffer
	if err := srv.Serve(strings.NewReader(strings.Join(lines, "\n")+"\n"), &out); err != nil {
		t.Fatal(err)
	}
	var rs []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatal(err)
		}
		rs = append(rs, m)
	}
	return rs
}

func resultText(r map[string]any) (string, bool) {
	res := r["result"].(map[string]any)
	isErr, _ := res["isError"].(bool)
	return res["content"].([]any)[0].(map[string]any)["text"].(string), isErr
}

func TestWorkMCPListsTheManagerToolsAndForwardsWithTheToken(t *testing.T) {
	f := &fakeDaemon{reply: map[string]any{"status": "asked"}}
	rs := serve(t, f, 3,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"ask_owner","arguments":{"questions":["q?"],"context":"c"}}}`)
	if rs[0]["result"].(map[string]any)["serverInfo"].(map[string]any)["name"] != "guild-work" {
		t.Fatalf("%v", rs[0])
	}
	var names []string
	for _, tl := range rs[1]["result"].(map[string]any)["tools"].([]any) {
		names = append(names, tl.(map[string]any)["name"].(string))
	}
	if strings.Join(names, ",") != "get_work_state,related_work,post_checkpoint,ask_owner,request_errand,reply_owner,update_plan,submit_plan_graph,submit_plan,answer_worker,instruct_worker,accept_piece,message_reviewer,manage_session,retry_piece,refresh_workspace,complete_work" {
		t.Fatalf("%v", names)
	}
	if len(f.calls) != 1 {
		t.Fatalf("%v", f.calls)
	}
	c := f.calls[0]
	if c["_path"] != "/v1/work/call" || c["session"] != "S1" || c["token"] != "tok" || c["name"] != "ask_owner" || c["idem_key"] == "" {
		t.Fatalf("%v", c)
	}
	if c["arguments"].(map[string]any)["context"] != "c" {
		t.Fatalf("%v", c)
	}
	if txt, isErr := resultText(rs[2]); isErr || !strings.Contains(txt, "asked") {
		t.Fatalf("%q", txt)
	}
}

func TestWorkMCPReusesTheIdempotencyKeyWhenItRetries(t *testing.T) {
	f := &fakeDaemon{fail: 2, reply: "done"}
	rs := serve(t, f, 3, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"submit_plan"}}`)
	if len(f.calls) != 3 || f.calls[0]["idem_key"] != f.calls[2]["idem_key"] {
		t.Fatalf("three attempts, one key: %v", f.calls)
	}
	if txt, isErr := resultText(rs[0]); isErr || txt != "done" {
		t.Fatalf("%q", txt)
	}
}

func TestWorkMCPSaysPendingWhenTheDaemonIsDown(t *testing.T) {
	f := &fakeDaemon{fail: 99}
	rs := serve(t, f, 2, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"submit_plan"}}`)
	txt, isErr := resultText(rs[0])
	if isErr || !strings.HasPrefix(txt, "pending, retry") {
		t.Fatalf("an unreachable daemon is a pending result, not an error: %q err=%v", txt, isErr)
	}
}

func TestWorkMCPPassesARefusalThrough(t *testing.T) {
	f := &fakeDaemon{err: &client.StatusError{Code: 403, Message: "bad token"}}
	rs := serve(t, f, 3, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"submit_plan"}}`)
	txt, isErr := resultText(rs[0])
	if !isErr || txt != "bad token" || len(f.calls) != 1 {
		t.Fatalf("%q %v calls=%d", txt, isErr, len(f.calls))
	}
}
