package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func feed(c *convo, lines ...string) []Event {
	var out []Event
	for _, l := range lines {
		out = append(out, c.apply([]byte(l))...)
	}
	return out
}

func TestStreamedTextBuildsOneAssistantMessage(t *testing.T) {
	c := newConvo()
	c.userSent("hi")
	feed(c,
		`{"type":"system","subtype":"init","model":"claude-haiku-5-5"}`,
		`{"type":"system","subtype":"status","status":"requesting"}`,
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_1","role":"assistant","content":[]}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Hi "}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"there"}}}`,
	)
	s := c.snapshot()
	if s.Status != StatusWorking || s.Model != "claude-haiku-5-5" || len(s.Messages) != 2 {
		t.Fatalf("%+v", s)
	}
	if !s.Messages[0].Delivered {
		t.Error("the user's message should be delivered once the agent answers")
	}
	a := s.Messages[1]
	if a.ID != "msg_1" || !a.Streaming || a.Parts[0].Text != "Hi there" {
		t.Fatalf("%+v", a)
	}
	// the authoritative message arrives, then the stream ends and the turn is over
	feed(c,
		`{"type":"assistant","message":{"id":"msg_1","role":"assistant","content":[{"type":"text","text":"Hi there!"}]}}`,
		`{"type":"stream_event","event":{"type":"message_stop"}}`,
		`{"type":"result","subtype":"success","is_error":false,"total_cost_usd":0.5,"duration_ms":10}`,
	)
	s = c.snapshot()
	if s.Status != StatusIdle || s.CostUSD != 0.5 || len(s.Messages) != 2 {
		t.Fatalf("%+v", s)
	}
	if got := s.Messages[1]; got.Streaming || got.Parts[0].Text != "Hi there!" {
		t.Errorf("%+v", got)
	}
}

func TestToolCallGetsItsResult(t *testing.T) {
	c := newConvo()
	feed(c,
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_2","role":"assistant"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"toolu_1","name":"Bash","input":{}}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"command\":\"ls "}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"-la\"}"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_stop","index":0}}`,
	)
	p := c.snapshot().Messages[0].Parts[0]
	if p.Type != PartTool || p.Tool != "Bash" || p.Summary != "ls -la" || p.Done {
		t.Fatalf("%+v", p)
	}
	// a later full copy of the message must not lose a result that already came
	feed(c, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_1","content":"total 0"}]}}`)
	feed(c, `{"type":"assistant","message":{"id":"msg_2","content":[{"type":"tool_use","id":"toolu_1","name":"Bash","input":{"command":"ls -la"}}]}}`)
	p = c.snapshot().Messages[0].Parts[0]
	if !p.Done || p.Result != "total 0" || p.IsError {
		t.Fatalf("%+v", p)
	}
}

func TestOneLinePerBlockDoesNotOverwriteEarlierBlocks(t *testing.T) {
	c := newConvo()
	// what Claude really sends: each finished block arrives alone, after the stream built it
	feed(c,
		`{"type":"stream_event","event":{"type":"message_start","message":{"id":"m","role":"assistant"}}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}}`,
		`{"type":"assistant","message":{"id":"m","content":[{"type":"thinking","thinking":""}]}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}}`,
		`{"type":"stream_event","event":{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Do"}}}`,
		`{"type":"assistant","message":{"id":"m","content":[{"type":"text","text":"Done."}]}}`,
		`{"type":"stream_event","event":{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"t","name":"Bash","input":{}}}}`,
		`{"type":"assistant","message":{"id":"m","content":[{"type":"tool_use","id":"t","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","content":"ok"}]}}`,
		`{"type":"stream_event","event":{"type":"message_stop"}}`)
	parts := c.snapshot().Messages[0].Parts
	if len(parts) != 3 || parts[0].Type != PartThinking || parts[1].Text != "Done." || parts[2].Tool != "Bash" || !parts[2].Done || parts[2].Summary != "ls" {
		t.Fatalf("%+v", parts)
	}
}

func TestWithoutPartialMessagesBlocksAppendInOrder(t *testing.T) {
	c := newConvo()
	feed(c,
		`{"type":"assistant","message":{"id":"m","content":[{"type":"thinking","thinking":"hm"}]}}`,
		`{"type":"assistant","message":{"id":"m","content":[{"type":"tool_use","id":"t","name":"Read","input":{"file_path":"a"}}]}}`,
		`{"type":"assistant","message":{"id":"m","content":[{"type":"text","text":"x"}]}}`)
	parts := c.snapshot().Messages[0].Parts
	if len(parts) != 3 || parts[0].Text != "hm" || parts[1].Tool != "Read" || parts[2].Text != "x" {
		t.Fatalf("%+v", parts)
	}
}

func TestToolResultAsBlocksAndErrors(t *testing.T) {
	c := newConvo()
	feed(c, `{"type":"assistant","message":{"id":"m","content":[{"type":"tool_use","id":"t","name":"Read","input":{"file_path":"/a/b.go"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","is_error":true,"content":[{"type":"text","text":"no such file"},{"type":"image"}]}]}}`)
	p := c.snapshot().Messages[0].Parts[0]
	if p.Summary != "/a/b.go" || p.Result != "no such file" || !p.IsError {
		t.Fatalf("%+v", p)
	}
}

func TestHookFeedbackAndNoiseStayOutOfTheThread(t *testing.T) {
	c := newConvo()
	evs := feed(c,
		`{"type":"user","message":{"role":"user","content":[{"type":"text","text":"Stop hook feedback: ..."}]}}`,
		`{"type":"rate_limit_event"}`, `not json`, `{"type":"system","subtype":"hook_started"}`, `{}`)
	if len(evs) != 0 || len(c.snapshot().Messages) != 0 {
		t.Fatalf("%+v", evs)
	}
}

func TestErrorResultBecomesASystemNotice(t *testing.T) {
	c := newConvo()
	feed(c, `{"type":"system","subtype":"status","status":"requesting"}`, `{"type":"result","is_error":true,"result":"Credit balance is too low"}`)
	s := c.snapshot()
	if s.Status != StatusIdle || len(s.Messages) != 1 || s.Messages[0].Role != RoleSystem || s.Messages[0].Parts[0].Text != "Credit balance is too low" {
		t.Fatalf("%+v", s)
	}
}

func TestPermissionRequestsAreTrackedAndWithdrawn(t *testing.T) {
	c := newConvo()
	evs := feed(c, `{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"rm -rf x"}}}`)
	if len(evs) != 1 || evs[0].Type != EventPermission || evs[0].Permission.Summary != "rm -rf x" {
		t.Fatalf("%+v", evs)
	}
	if got := c.snapshot().Permissions; len(got) != 1 || got[0].ID != "r1" {
		t.Fatalf("%+v", got)
	}
	evs = feed(c, `{"type":"control_cancel_request","request_id":"r1"}`)
	if len(evs) != 1 || evs[0].Type != EventResolved || len(c.snapshot().Permissions) != 0 {
		t.Fatalf("%+v", evs)
	}
	if feed(c, `{"type":"control_request","request_id":"r2","request":{"subtype":"something_else"}}`) != nil {
		t.Error("other control requests are not permissions")
	}
}

func TestHugeResultsAndInputsAreClipped(t *testing.T) {
	c := newConvo()
	big := strings.Repeat("é", maxResultBytes)
	feed(c, `{"type":"assistant","message":{"id":"m","content":[{"type":"tool_use","id":"t","name":"Bash","input":{"command":"x"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t","content":"`+big+`"}]}}`)
	r := c.snapshot().Messages[0].Parts[0].Result
	if len(r) > maxResultBytes+4 || !strings.HasSuffix(r, "…") {
		t.Fatalf("%d bytes", len(r))
	}
	if strings.ContainsRune(strings.TrimSuffix(r, "…"), '�') {
		t.Error("clipped inside a character")
	}
}

// fakeAgent writes a shell script that behaves like `claude -p` in stream-json mode:
// for each line on stdin it prints a canned turn.
func fakeAgent(t *testing.T, body string) []string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "agent.sh")
	if err := os.WriteFile(path, []byte("#!/bin/bash\n"+body), 0o755); err != nil {
		t.Fatal(err)
	}
	return []string{path}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func start(t *testing.T, argv []string, o Options) *Chat {
	t.Helper()
	ch, err := Start(argv, t.TempDir(), os.Environ(), o)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = ch.Kill()
		<-ch.Done()
	})
	return ch
}

const echoAgent = `
while IFS= read -r line; do
  case "$line" in *'"type":"user"'*) ;; *) continue;; esac
  echo '{"type":"system","subtype":"status","status":"requesting"}'
  echo '{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_'$RANDOM'","role":"assistant"}}}'
  echo '{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}'
  echo '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong"}}}'
  echo '{"type":"stream_event","event":{"type":"message_stop"}}'
  echo '{"type":"result","is_error":false,"total_cost_usd":0.25}'
done
`

func TestSendRoundTripAndHistoryPersists(t *testing.T) {
	hist := filepath.Join(t.TempDir(), "chat.json")
	ch := start(t, fakeAgent(t, echoAgent), Options{HistoryPath: hist})
	snap, events, unsub := ch.Attach()
	defer unsub()
	if len(snap.Messages) != 0 || snap.Status != StatusIdle {
		t.Fatalf("%+v", snap)
	}
	for _, text := range []string{"ping", "ping again"} {
		if err := ch.Send(text); err != nil {
			t.Fatal(err)
		}
		deadline := time.After(20 * time.Second)
		for done := false; !done; {
			select {
			case e := <-events:
				done = e.Type == EventStatus && e.Status == StatusIdle
			case <-deadline:
				t.Fatal("no reply")
			}
		}
	}
	s := ch.Snapshot()
	if len(s.Messages) != 4 || s.CostUSD != 0.5 {
		t.Fatalf("%+v", s)
	}
	if s.Messages[0].Role != RoleUser || s.Messages[0].Parts[0].Text != "ping" || !s.Messages[0].Delivered ||
		s.Messages[1].Role != RoleAssistant || s.Messages[1].Parts[0].Text != "pong" || s.Messages[1].Streaming {
		t.Fatalf("%+v", s.Messages)
	}
	// a new conversation on the same history file starts with the old thread
	waitFor(t, "history on disk", func() bool { m, _ := loadHistory(hist); return len(m) == 4 })
	again := start(t, fakeAgent(t, echoAgent), Options{HistoryPath: hist})
	if got := again.Snapshot(); len(got.Messages) != 4 || got.CostUSD != 0.5 {
		t.Fatalf("%+v", got)
	}
}

func TestPermissionAllowAndDenyReachTheAgent(t *testing.T) {
	// The agent asks, waits for the answer, and reports it back as text.
	agent := fakeAgent(t, `
read -r first
echo '{"type":"control_request","request_id":"r1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"}}}'
read -r answer
case "$answer" in
  *'"behavior":"allow"'*'"command":"ls"'*) word=allowed;;
  *'"behavior":"deny"'*) word=denied;;
  *) word=garbled;;
esac
echo '{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"'$word'"}]}}'
echo '{"type":"result","is_error":false}'
read -r again
echo '{"type":"control_request","request_id":"r2","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"}}}'
read -r answer
case "$answer" in *'"behavior":"deny"'*"nope"*) word=denied;; *) word=garbled;; esac
echo '{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"'$word'"}]}}'
echo '{"type":"result","is_error":false}'
`)
	ch := start(t, agent, Options{})
	if err := ch.Send("go"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "permission", ch.Waiting)
	if p := ch.Snapshot().Permissions[0]; p.ID != "r1" || p.Tool != "Bash" || p.Summary != "ls" {
		t.Fatalf("%+v", p)
	}
	if err := ch.Respond("nope", true, ""); err == nil {
		t.Error("answering an unknown request must fail")
	}
	if err := ch.Respond("r1", true, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "allowed", func() bool { return lastText(ch) == "allowed" })
	if ch.Waiting() {
		t.Error("the request is answered")
	}
	if err := ch.Send("again"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second permission", ch.Waiting)
	if err := ch.Respond("r2", false, "nope"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "denied", func() bool { return lastText(ch) == "denied" })
}

func lastText(ch *Chat) string {
	s := ch.Snapshot()
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if s.Messages[i].Role == RoleAssistant && len(s.Messages[i].Parts) > 0 {
			return s.Messages[i].Parts[0].Text
		}
	}
	return ""
}

func TestInterruptIsSentAsAControlRequest(t *testing.T) {
	agent := fakeAgent(t, `
while IFS= read -r line; do
  case "$line" in
    *'"subtype":"interrupt"'*)
      echo '{"type":"assistant","message":{"id":"i1","content":[{"type":"text","text":"interrupted"}]}}'
      echo '{"type":"result","is_error":false}';;
  esac
done
`)
	ch := start(t, agent, Options{})
	if err := ch.Interrupt(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "interrupt", func() bool { return lastText(ch) == "interrupted" })
}

func TestExitIsReportedAndSendFailsAfterwards(t *testing.T) {
	ch := start(t, fakeAgent(t, "echo 'bad flag' >&2\nexit 3\n"), Options{})
	snap, events, unsub := ch.Attach()
	defer unsub()
	_ = snap
	deadline := time.After(20 * time.Second)
	var code = -1
	for code < 0 {
		select {
		case e, ok := <-events:
			if !ok {
				code = 3 // closed after the exit event; Exited() has the details
				break
			}
			if e.Type == EventExit {
				code = e.Code
			}
		case <-deadline:
			t.Fatal("no exit")
		}
	}
	<-ch.Done()
	if ex, c := ch.Exited(); !ex || c != 3 {
		t.Fatalf("%v %d", ex, c)
	}
	// the reason it died is in the thread, where the user will look
	s := ch.Snapshot()
	if !s.Exited || s.Code != 3 || len(s.Messages) != 1 || s.Messages[0].Role != RoleSystem || !strings.Contains(s.Messages[0].Parts[0].Text, "bad flag") {
		t.Fatalf("%+v", s)
	}
	if err := ch.Send("hello"); err != ErrExited {
		t.Errorf("got %v", err)
	}
	if _, ev, _ := ch.Attach(); func() bool { _, ok := <-ev; return ok }() {
		t.Error("attaching to an exited chat must give a closed stream")
	}
}

func TestSlowSubscriberIsDroppedNotBlocking(t *testing.T) {
	ch := start(t, fakeAgent(t, echoAgent), Options{})
	_, events, unsub := ch.Attach()
	defer unsub()
	for i := 0; i < 400; i++ { // never read: the buffer overflows
		_ = ch.Send("x")
	}
	waitFor(t, "subscriber dropped", func() bool {
		for {
			select {
			case _, ok := <-events:
				if !ok {
					return true
				}
			default:
				return false
			}
		}
	})
}

func TestEventsAreNumberedAndTheSnapshotSaysWhereItIs(t *testing.T) {
	ch := start(t, fakeAgent(t, echoAgent), Options{})
	snap, events, unsub := ch.Attach()
	defer unsub()
	if snap.Seq != 0 {
		t.Fatalf("%+v", snap)
	}
	if err := ch.Send("a"); err != nil {
		t.Fatal(err)
	}
	last := 0
	deadline := time.After(20 * time.Second)
	for done := false; !done; {
		select {
		case e := <-events:
			if e.Epoch != snap.Epoch {
				t.Fatalf("event epoch %q, snapshot %q", e.Epoch, snap.Epoch)
			}
			if e.Seq != last+1 {
				t.Fatalf("event %s has seq %d after %d", e.Type, e.Seq, last)
			}
			last = e.Seq
			done = e.Type == EventStatus && e.Status == StatusIdle
		case <-deadline:
			t.Fatal("no reply")
		}
	}
	// a snapshot taken now is exactly as far along as the last event seen
	if got := ch.Snapshot().Seq; got != last {
		t.Errorf("snapshot seq %d, last event %d", got, last)
	}
	// every event and the snapshot name the same conversation; another one has another name
	if snap.Epoch == "" || ch.Snapshot().Epoch != snap.Epoch {
		t.Errorf("epoch %q then %q", snap.Epoch, ch.Snapshot().Epoch)
	}
	if other := start(t, fakeAgent(t, echoAgent), Options{}); other.Snapshot().Epoch == snap.Epoch {
		t.Error("a second conversation must not share an epoch")
	}
}
