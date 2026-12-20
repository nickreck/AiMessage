package chat

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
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
	c.userSent("hi", nil)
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
n=0
while IFS= read -r line; do
  case "$line" in *'"type":"user"'*) ;; *) continue;; esac
  echo '{"type":"system","subtype":"status","status":"requesting"}'
  echo '{"type":"stream_event","event":{"type":"message_start","message":{"id":"msg_'$RANDOM'","role":"assistant"}}}'
  echo '{"type":"stream_event","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}'
  echo '{"type":"stream_event","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"pong"}}}'
  echo '{"type":"stream_event","event":{"type":"message_stop"}}'
  n=$((n+1))
  echo '{"type":"result","is_error":false,"total_cost_usd":'$(printf '%d.%02d' $((n/4)) $(((n%4)*25)))'}'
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
	waitFor(t, "history on disk", func() bool { m, tot := loadHistory(hist); return len(m) == 4 && tot.CostUSD == 0.5 })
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
	// more events than the subscriber's buffer holds, none of them read
	burst := make([]Event, 600)
	for i := range burst {
		burst[i] = Event{Type: EventStatus, Status: StatusWorking}
	}
	done := make(chan struct{})
	go func() {
		ch.mu.Lock()
		ch.publishLocked(burst)
		ch.mu.Unlock()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("publishing blocked on a subscriber that does not read")
	}
	// it got what fit, then the stream ended, so it will reattach for a fresh snapshot
	got := 0
	for range events {
		got++
	}
	if got == 0 || got >= len(burst) {
		t.Errorf("a dropped subscriber keeps what fitted and no more: got %d of %d", got, len(burst))
	}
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

func TestAskUserQuestionBecomesQuestionsToAnswer(t *testing.T) {
	c := newConvo()
	evs := feed(c, `{"type":"control_request","request_id":"q1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","requires_user_interaction":true,"input":{"questions":[`+
		`{"question":"Which color?","header":"Color","multiSelect":false,"options":[{"label":"Red","description":"warm"},{"label":"Blue"}]},`+
		`{"question":"Toppings?","header":"Top","multiSelect":true,"options":[{"label":"Cheese"},{"label":""},{"label":"Olives"}]},`+
		`{"question":"  ","options":[{"label":"x"}]}]}}}`)
	if len(evs) != 1 || evs[0].Type != EventPermission {
		t.Fatalf("%+v", evs)
	}
	p := evs[0].Permission
	if p.Tool != "AskUserQuestion" || len(p.Questions) != 2 {
		t.Fatalf("%+v", p)
	}
	q := p.Questions[0]
	if q.Question != "Which color?" || q.Header != "Color" || q.MultiSelect || len(q.Options) != 2 || q.Options[0].Description != "warm" {
		t.Errorf("%+v", q)
	}
	if q2 := p.Questions[1]; !q2.MultiSelect || len(q2.Options) != 2 {
		t.Errorf("empty option labels are dropped: %+v", q2)
	}
	// an ordinary tool request carries no questions
	evs = feed(c, `{"type":"control_request","request_id":"p","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"}}}`)
	if len(evs[0].Permission.Questions) != 0 {
		t.Errorf("%+v", evs[0].Permission)
	}
}

func TestAnswerSendsTheAnswersBackInTheToolInput(t *testing.T) {
	// The agent asks, and reports what it was given.
	agent := fakeAgent(t, `
read -r first
echo '{"type":"control_request","request_id":"q1","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"Which color?","options":[{"label":"Red"},{"label":"Blue"}]},{"question":"Toppings?","multiSelect":true,"options":[{"label":"Cheese"},{"label":"Onion"}]}]}}}'
read -r answer
if [[ "$answer" == *'"behavior":"allow"'* && "$answer" == *'"Which color?":"Blue"'* && "$answer" == *'"Toppings?":"Cheese, Onion"'* && "$answer" == *'"questions":['* ]]; then
  word=got-answers
else
  word="garbled:$answer"
fi
echo '{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"'"$word"'"}]}}'
echo '{"type":"result","is_error":false}'
`)
	ch := start(t, agent, Options{})
	if err := ch.Send("ask me"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "question", ch.Waiting)
	if err := ch.Answer("nope", map[string]string{"a": "b"}); err == nil {
		t.Error("an unknown request must fail")
	}
	if err := ch.Answer("q1", nil); err == nil {
		t.Error("no answers must fail")
	}
	if err := ch.Answer("q1", map[string]string{"Which color?": "Blue"}); err == nil {
		t.Error("every question needs an answer")
	}
	if !ch.Waiting() {
		t.Fatal("a refused answer must leave the question open")
	}
	if err := ch.Answer("q1", map[string]string{"Which color?": "Blue", "Toppings?": "Cheese, Onion"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "agent saw the answers", func() bool { return lastText(ch) == "got-answers" })
	if ch.Waiting() {
		t.Error("answered")
	}
}

func TestAnswerRefusesAPlainToolRequest(t *testing.T) {
	ch := start(t, fakeAgent(t, `
read -r first
echo '{"type":"control_request","request_id":"p1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"}}}'
read -r never
`), Options{})
	_ = ch.Send("go")
	waitFor(t, "permission", ch.Waiting)
	if err := ch.Answer("p1", map[string]string{"x": "y"}); err == nil {
		t.Error("a tool request is not a question")
	}
}

func TestCostAndTokensAreRunningTotalsNotPerTurn(t *testing.T) {
	c := newConvo()
	init := `{"type":"system","subtype":"init","model":"claude-haiku-5-5","permissionMode":"default"}`
	evs := feed(c, init)
	if len(evs) != 1 || evs[0].Type != EventInfo || evs[0].Model != "claude-haiku-5-5" || evs[0].PermissionMode != "default" {
		t.Fatalf("%+v", evs)
	}
	turn := func(cost string, in, out, read, create, window int) []Event {
		return feed(c,
			`{"type":"assistant","message":{"id":"m`+cost+`","usage":{"input_tokens":2,"cache_read_input_tokens":`+itoa(read)+`,"cache_creation_input_tokens":`+itoa(create)+`},"content":[{"type":"text","text":"x"}]}}`,
			`{"type":"result","total_cost_usd":`+cost+`,"modelUsage":{"claude-haiku-5-5":{"inputTokens":`+itoa(in)+`,"outputTokens":`+itoa(out)+`,"cacheReadInputTokens":`+itoa(read)+`,"cacheCreationInputTokens":`+itoa(create)+`,"contextWindow":`+itoa(window)+`}}}`)
	}
	evs = turn("0.5", 4, 100, 1000, 200, 1000000)
	st := evs[len(evs)-1]
	if st.Type != EventStatus || st.Result.CostUSD != 0.5 || st.Totals == nil || st.Totals.CostUSD != 0.5 {
		t.Fatalf("%+v %+v", st, st.Totals)
	}
	// the second turn reports 0.75 for the whole run: the turn cost 0.25, not 0.75
	evs = turn("0.75", 6, 160, 2000, 300, 1000000)
	st = evs[len(evs)-1]
	if st.Result.CostUSD != 0.25 || st.Totals.CostUSD != 0.75 {
		t.Fatalf("turn %v total %v", st.Result.CostUSD, st.Totals.CostUSD)
	}
	s := c.snapshot()
	want := Usage{Input: 6, Output: 160, CacheRead: 2000, CacheCreate: 300}
	if s.CostUSD != 0.75 || s.Usage != want || s.Usage.Total() != 2466 {
		t.Errorf("%+v", s)
	}
	// the context is what the latest request carried, out of what the model can take
	if s.Context != 2302 || s.ContextWindow != 1000000 || s.PermissionMode != "default" {
		t.Errorf("context %d window %d mode %q", s.Context, s.ContextWindow, s.PermissionMode)
	}
	if st.Totals.Context != 2302 || st.Totals.ContextWindow != 1000000 || st.Totals.Usage != want {
		t.Errorf("%+v", st.Totals)
	}
}

func TestCostMovesWhileATurnRuns(t *testing.T) {
	c := newConvo()
	c.load(nil, Totals{CostUSD: 1})
	near := func(a, b float64) bool { return math.Abs(a-b) < 1e-9 }
	reply := func(id string, in, out int) []Event {
		return feed(c, `{"type":"assistant","message":{"id":"`+id+`","model":"claude-opus-5-5","usage":{"input_tokens":`+itoa(in)+`,"output_tokens":`+itoa(out)+`},"content":[{"type":"text","text":"x"}]}}`)
	}
	totals := func(evs []Event) *Totals {
		for _, e := range evs {
			if e.Type == EventTotals {
				return e.Totals
			}
		}
		return nil
	}
	// $4 a million in, $20 a million out: 1000 in and 500 out is $0.014
	if tot := totals(reply("a", 1000, 500)); tot == nil || !near(tot.CostUSD, 1.014) || tot.Usage.Output != 500 {
		t.Fatalf("%+v", tot)
	}
	// a later line of the same reply replaces its usage rather than adding to it
	if tot := totals(reply("a", 1000, 1000)); tot == nil || !near(tot.CostUSD, 1.024) || tot.Usage.Output != 1000 {
		t.Fatalf("%+v", tot)
	}
	// the same usage again is not news
	if tot := totals(reply("a", 1000, 1000)); tot != nil {
		t.Fatalf("%+v", tot)
	}
	if tot := totals(reply("b", 1000, 0)); tot == nil || !near(tot.CostUSD, 1.028) || tot.Usage.Input != 2000 {
		t.Fatalf("%+v", tot)
	}
	// the result's own figure replaces the estimate
	feed(c, `{"type":"result","total_cost_usd":0.03,"modelUsage":{"claude-opus-5-5":{"inputTokens":2000,"outputTokens":1000}}}`)
	if s := c.snapshot(); !near(s.CostUSD, 1.03) || s.Usage.Input != 2000 || s.Usage.Output != 1000 {
		t.Fatalf("%+v", s)
	}
}

func TestARestartedAgentAddsToWhatCameBefore(t *testing.T) {
	c := newConvo()
	c.load(nil, Totals{CostUSD: 1.0, Usage: Usage{Output: 500}, Context: 9000, ContextWindow: 200000})
	if s := c.snapshot(); s.CostUSD != 1.0 || s.Usage.Output != 500 || s.Context != 9000 || s.ContextWindow != 200000 {
		t.Fatalf("%+v", s)
	}
	// the new run starts its own totals from zero
	feed(c, `{"type":"result","total_cost_usd":0.2,"modelUsage":{"m":{"outputTokens":40,"contextWindow":200000}}}`)
	if s := c.snapshot(); s.CostUSD != 1.2 || s.Usage.Output != 540 {
		t.Fatalf("%+v", s)
	}
}

func TestOldHistoryFilesWithOnlyACostStillLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "chat.json")
	if err := os.WriteFile(path, []byte(`{"messages":[{"id":"u","role":"user","parts":[{"type":"text","text":"hi"}],"at":"2026-12-15T10:00:00Z"}],"cost_usd":0.4}`), 0o600); err != nil {
		t.Fatal(err)
	}
	msgs, tot := loadHistory(path)
	if len(msgs) != 1 || tot.CostUSD != 0.4 {
		t.Fatalf("%+v %+v", msgs, tot)
	}
	SaveHistory(path, msgs, Totals{CostUSD: 0.9, Usage: Usage{Output: 7}, Context: 5, ContextWindow: 100})
	if _, tot = loadHistory(path); tot.CostUSD != 0.9 || tot.Usage.Output != 7 || tot.Context != 5 || tot.ContextWindow != 100 {
		t.Fatalf("%+v", tot)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestAttachmentsAndBackgroundFinish(t *testing.T) {
	c := newConvo()
	ev := c.userSent("look", []Attachment{{Name: "a.png", Mime: "image/png", Path: "/tmp/a.png"}, {Name: "b.txt", Mime: "text/plain", Path: "/tmp/b.txt"}})
	parts := ev.Message.Parts
	if len(parts) != 3 || parts[0].Type != PartImage || parts[1].Type != PartFile || parts[2].Text != "look" {
		t.Fatalf("parts = %+v", parts)
	}
	_, lines := claudeWire{}.promptAttached(c, "look", []Attachment{{Name: "a.png", Mime: "image/png", Path: "/tmp/a.png", Data: []byte("x")}})
	raw, _ := json.Marshal(lines[0])
	if !strings.Contains(string(raw), `"type":"image"`) || !strings.Contains(string(raw), "/tmp/a.png") {
		t.Fatalf("line = %s", raw)
	}

	c.put(Message{ID: "m", Role: RoleAssistant, Parts: []Part{{Type: PartTool, ToolID: "t", Tool: "Bash", Done: true,
		Result: "Command running in background with ID: bx1. Output is being written"}}})
	c.apply([]byte(`{"type":"user","message":{"role":"user","content":"<task-notification><task-id>bx1</task-id><status>completed</status></task-notification>"}}`))
	if !c.messages[c.byID["m"]].Parts[0].Finished {
		t.Fatal("background command not marked finished")
	}
}

func TestRateLimitEventsReachTheCallback(t *testing.T) {
	var mu sync.Mutex
	var got []string
	argv := fakeAgent(t, `echo '{"type":"system","subtype":"init","model":"m"}'
echo '{"type":"rate_limit_event","rate_limit_info":{"rateLimitType":"five_hour","utilization":0.2}}'
cat >/dev/null
`)
	start(t, argv, Options{OnRateLimit: func(line []byte) {
		mu.Lock()
		got = append(got, string(line))
		mu.Unlock()
	}})
	waitFor(t, "the rate limit line", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(got) == 1
	})
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(got[0], `"utilization":0.2`) {
		t.Fatalf("line = %q", got[0])
	}
}

func TestSendAsAcceptsTheReviewer(t *testing.T) {
	ch := start(t, fakeAgent(t, `while IFS= read -r l; do :; done`), Options{})
	id, err := ch.SendAs("verdict", SourceReviewer)
	if err != nil || id == "" {
		t.Fatalf("%q %v", id, err)
	}
	m := ch.Snapshot().Messages[0]
	if m.Source != SourceReviewer || m.Parts[0].Text != "[from reviewer] verdict" {
		t.Errorf("%+v", m)
	}
}

func TestSendAsTagsAndStampsTheSource(t *testing.T) {
	ch := start(t, fakeAgent(t, `while IFS= read -r l; do :; done`), Options{})
	t.Cleanup(func() { _ = ch.Kill() })
	id, err := ch.SendAs("do it", SourceManager)
	if err != nil || id == "" {
		t.Fatalf("%q %v", id, err)
	}
	if _, err := ch.SendAs("x", "nobody"); err == nil {
		t.Error("unknown source accepted")
	}
	if _, err := ch.SendAs("  ", SourceSystem); err == nil {
		t.Error("empty message accepted")
	}
	if err := ch.Send("owner text"); err != nil {
		t.Fatal(err)
	}
	snap := ch.Snapshot()
	if len(snap.Messages) != 2 {
		t.Fatalf("%+v", snap.Messages)
	}
	m := snap.Messages[0]
	if m.ID != id || m.Source != SourceManager || m.Parts[0].Text != "[from manager] do it" {
		t.Errorf("%+v", m)
	}
	if o := snap.Messages[1]; o.Source != "" || o.Parts[0].Text != "owner text" {
		t.Errorf("%+v", o)
	}
	raw, _ := json.Marshal(snap.Messages[1])
	if strings.Contains(string(raw), "source") {
		t.Errorf("owner message must omit source: %s", raw)
	}
}

func TestLaunchPermissionMode(t *testing.T) {
	cases := []struct {
		argv []string
		want string
	}{
		{[]string{"claude", "--permission-mode", "auto", "-p"}, "auto"},
		{[]string{"claude", "--permission-mode=plan"}, "plan"},
		{[]string{"claude", "-p"}, ""},
		{[]string{"claude", "--permission-mode"}, ""},
	}
	for _, c := range cases {
		if got := launchPermissionMode(c.argv); got != c.want {
			t.Errorf("%v: got %q, want %q", c.argv, got, c.want)
		}
	}
}

// Approving Claude's plan (ExitPlanMode) takes it out of plan mode on its own; the status line
// that says so must reach the header, or it keeps showing "Plan only" while Sonnet answers.
func TestPermissionModeFollowsClaudesStatusLines(t *testing.T) {
	c := newConvo()
	feed(c, `{"type":"system","subtype":"init","model":"claude-sonnet-5-5","permissionMode":"plan"}`)
	evs := feed(c, `{"type":"system","subtype":"status","status":null,"permissionMode":"auto"}`)
	if len(evs) != 1 || evs[0].Type != EventInfo || evs[0].PermissionMode != "auto" || evs[0].Model != "claude-sonnet-5-5" {
		t.Fatalf("leaving plan mode is not announced: %+v", evs)
	}
	if evs = feed(c, `{"type":"system","subtype":"status","status":null,"permissionMode":"auto"}`); len(evs) != 0 {
		t.Fatalf("an unchanged mode is announced again: %+v", evs)
	}
}

func TestRunningModelFollowsTheLatestReply(t *testing.T) {
	c := newConvo()
	feed(c, `{"type":"system","subtype":"init","model":"claude-sonnet-5-5","permissionMode":"auto"}`)
	evs := feed(c, `{"type":"assistant","message":{"id":"a1","model":"claude-sonnet-5-5","content":[{"type":"text","text":"x"}]}}`)
	for _, e := range evs {
		if e.Type == EventInfo {
			t.Fatalf("same model announced again: %+v", evs)
		}
	}
	evs = feed(c, `{"type":"assistant","message":{"id":"a2","model":"claude-opus-5-5","content":[{"type":"text","text":"y"}]}}`)
	if len(evs) == 0 || evs[0].Type != EventInfo || evs[0].Model != "claude-opus-5-5" || evs[0].PermissionMode != "auto" {
		t.Fatalf("a reply from another model is not announced: %+v", evs)
	}
	evs = feed(c, `{"type":"assistant","message":{"id":"a3","model":"<synthetic>","content":[{"type":"text","text":"z"}]}}`)
	for _, e := range evs {
		if e.Type == EventInfo {
			t.Fatalf("a synthetic reply is not a model: %+v", evs)
		}
	}
}

// planAgent behaves like opusplan under `claude -p`: each message is planned (status plan, an Opus
// reply calling ExitPlanMode and its permission request), and once the plan is approved it
// leaves plan mode and Sonnet answers. Every line it reads is logged to LOG.
const planAgent = `
LOG=%q
n=0
while IFS= read -r line; do
  echo "$line" >> "$LOG"
  case "$line" in *'"type":"user"'*) ;; *) continue;; esac
  n=$((n+1))
  echo '{"type":"system","subtype":"status","status":null,"permissionMode":"plan"}'
  echo '{"type":"system","subtype":"init","model":"claude-sonnet-5-5","permissionMode":"plan"}'
  echo '{"type":"system","subtype":"status","status":"requesting"}'
  echo '{"type":"assistant","message":{"id":"p'$n'","model":"claude-opus-5-5","content":[{"type":"tool_use","id":"t'$n'","name":"ExitPlanMode","input":{"plan":"do it"}}]}}'
  echo '{"type":"control_request","request_id":"exit-'$n'","request":{"subtype":"can_use_tool","tool_name":"ExitPlanMode","input":{"plan":"do it"}}}'
  while IFS= read -r reply; do
    echo "$reply" >> "$LOG"
    case "$reply" in *'"exit-'$n'"'*) break;; esac
  done
  echo '{"type":"system","subtype":"status","status":null,"permissionMode":"auto"}'
  echo '{"type":"assistant","message":{"id":"s'$n'","model":"claude-sonnet-5-5","content":[{"type":"text","text":"done"}]}}'
  echo '{"type":"result","is_error":false,"total_cost_usd":0}'
done
`

// With opusplan in Auto mode, each new task is planned by Opus and carried out by Sonnet without
// the user seeing plan mode: the switch into plan mode goes out before the message, the plan is
// approved on the user's behalf, and the mode the user sees stays Auto throughout.
func TestOpusplanPlansEachTaskBehindTheScenes(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "stdin.log")
	argv := append(fakeAgent(t, fmt.Sprintf(planAgent, logPath)), "--model", "opusplan", "--permission-mode", "auto")
	ch := start(t, argv, Options{})
	_, events, unsub := ch.Attach()
	defer unsub()
	for i, text := range []string{"build it", "and another"} {
		if err := ch.Send(text); err != nil {
			t.Fatal(err)
		}
		deadline := time.After(20 * time.Second)
		for done := false; !done; {
			select {
			case e := <-events:
				switch {
				case e.Type == EventPermission:
					t.Fatalf("the plan approval reached the user: %+v", e.Permission)
				case e.Type == EventInfo && e.PermissionMode != "auto":
					t.Fatalf("the user saw mode %q", e.PermissionMode)
				}
				done = e.Type == EventStatus && e.Status == StatusIdle
			case <-deadline:
				t.Fatalf("turn %d never finished", i+1)
			}
		}
	}
	waitFor(t, "both plans approved", func() bool {
		b, _ := os.ReadFile(logPath)
		return strings.Contains(string(b), `"exit-2"`)
	})
	b, _ := os.ReadFile(logPath)
	var kinds []string
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		switch {
		case strings.Contains(line, `"set_permission_mode"`) && strings.Contains(line, `"mode":"plan"`):
			kinds = append(kinds, "plan")
		case strings.Contains(line, `"type":"user"`):
			kinds = append(kinds, "user")
		case strings.Contains(line, `"control_response"`) && strings.Contains(line, `"behavior":"allow"`):
			kinds = append(kinds, "allow")
		default:
			kinds = append(kinds, "other:"+line)
		}
	}
	if got := strings.Join(kinds, " "); got != "plan user allow plan user allow" {
		t.Fatalf("lines sent to Claude: %s", got)
	}
	if s := ch.Snapshot(); s.PermissionMode != "auto" || len(s.Permissions) != 0 || s.Model != "claude-sonnet-5-5" {
		t.Fatalf("snapshot: mode %q, %d permissions, model %q", s.PermissionMode, len(s.Permissions), s.Model)
	}
}

func TestOpusplanHiddenPlanOnlyWhenItApplies(t *testing.T) {
	// Not opusplan, or the user chose another mode: no hidden plan mode.
	c := newConvo()
	c.permMode = "auto"
	if c.planFirst() != nil {
		t.Fatal("planned a conversation that is not opusplan")
	}
	c.autoPlan, c.permMode = true, "default"
	if c.planFirst() != nil {
		t.Fatal("planned although the user chose Asks first")
	}
	// A message sent while Claude works joins that turn; it must not push it back into plan mode.
	c.permMode, c.status = "auto", StatusWorking
	if c.planFirst() != nil {
		t.Fatal("pushed a running turn into plan mode")
	}
	// A turn that ends still planning (Opus answered a question) goes back to the user's mode.
	c.status = StatusIdle
	if c.planFirst() == nil || !c.hiddenPlan {
		t.Fatal("no hidden plan for opusplan in Auto")
	}
	feed(c, `{"type":"system","subtype":"status","status":"requesting"}`, `{"type":"result","is_error":false,"total_cost_usd":0}`)
	r := c.takeReplies()
	if c.hiddenPlan || len(r) != 1 || !strings.Contains(fmt.Sprint(r[0]), "mode:auto") {
		t.Fatalf("after a planning-only turn: hidden %v, replies %v", c.hiddenPlan, r)
	}
}
