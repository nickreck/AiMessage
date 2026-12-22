package chat

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// acpLogAgent speaks enough ACP to hold a conversation, and writes every line it is sent to the
// file named by ACPLOG, so a test can see what the chat sent and in what order. It answers
// session/set_model with an error when SETMODEL_FAIL is set.
const acpLogAgent = `
rpc() { echo "$1"; }
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$ACPLOG"
  id=""; [[ $line =~ \"id\":([0-9]+) ]] && id=${BASH_REMATCH[1]}
  case "$line" in
  *'"method":"initialize"'*)
    rpc '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":1}}';;
  *'"method":"session/new"'*)
    rpc '{"jsonrpc":"2.0","id":'$id',"result":{"sessionId":"s1"}}';;
  *'"method":"session/set_model"'*)
    if [ -n "$SETMODEL_FAIL" ]; then
      rpc '{"jsonrpc":"2.0","id":'$id',"error":{"code":-32602,"message":"Invalid params"}}'
    else
      rpc '{"jsonrpc":"2.0","id":'$id',"result":{}}'
    fi;;
  *'"method":"session/prompt"'*)
    text=${line#*\"text\":\"}; text=${text%%\"*}
    rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"pong: '"$text"'"}}}}'
    rpc '{"jsonrpc":"2.0","id":'$id',"result":{"stopReason":"end_turn"}}';;
  esac
done
`

// acpRefusingAgent answers every message the way Grok Build does when the account has no access yet.
const acpRefusingAgent = `
rpc() { echo "$1"; }
while IFS= read -r line; do
  id=""; [[ $line =~ \"id\":([0-9]+) ]] && id=${BASH_REMATCH[1]}
  case "$line" in
  *'"method":"initialize"'*)
    rpc '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":1}}';;
  *'"method":"session/new"'*)
    rpc '{"jsonrpc":"2.0","id":'$id',"result":{"sessionId":"s1"}}';;
  *'"method":"session/prompt"'*)
    echo "{\"jsonrpc\":\"2.0\",\"id\":$id,\"error\":{\"code\":-32602,\"message\":\"Invalid params\",\"data\":\"Permission Denied: Grok Build isn't available for this account yet.\"}}";;
  esac
done
`

// startACPLog starts acpLogAgent with its log in a fresh file and returns the log's path.
func startACPLog(t *testing.T, opts Options, env ...string) (*Chat, string) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "acp.log")
	ch, err := Start(fakeAgent(t, acpLogAgent), t.TempDir(), append(append(os.Environ(), "ACPLOG="+log), env...), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ch.Kill(); <-ch.Done() })
	return ch, log
}

// sentLines is what the agent has been sent so far, one line each.
func sentLines(log string) []string {
	raw, err := os.ReadFile(log)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimSpace(string(raw)), "\n")
}

// indexOf is the first line that contains s, or -1.
func indexOf(lines []string, s string) int {
	for i, l := range lines {
		if strings.Contains(l, s) {
			return i
		}
	}
	return -1
}

// fmtJSON is a line the wire would send, as text.
func fmtJSON(v any) string {
	raw, _ := json.Marshal(v)
	return string(raw)
}

func countRole(msgs []Message, role string) int {
	n := 0
	for _, m := range msgs {
		if m.Role == role {
			n++
		}
	}
	return n
}

func TestACPRefusedPromptReportsTheReasonAndThePrompt(t *testing.T) {
	type refusal struct{ errText, prompt string }
	got := make(chan refusal, 1)
	var ch *Chat
	var err error
	ch, err = Start(fakeAgent(t, acpRefusingAgent), t.TempDir(), os.Environ(), Options{Protocol: "acp",
		OnPromptError: func(errText, prompt string) {
			// The chat can be read from here: the callback runs outside its lock.
			_ = ch.Snapshot()
			got <- refusal{errText, prompt}
		}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ch.Kill(); <-ch.Done() })
	if err := ch.Send("hello"); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-got:
		want := refusal{"Invalid params: Permission Denied: Grok Build isn't available for this account yet.", "hello"}
		if r != want {
			t.Errorf("refusal %+v, want %+v", r, want)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the refusal was not reported")
	}
	waitFor(t, "the turn to end", func() bool { return idle(ch) })
}

func TestACPModelIsSwitchedBeforeTheFirstPrompt(t *testing.T) {
	ch, log := startACPLog(t, Options{Protocol: "acp", Model: "composer-2.5"})
	// sent before the session exists, so it is held and goes out with the rest of the setup
	if err := ch.Send("hello"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the turn", func() bool { s := ch.Snapshot(); return len(s.Messages) == 2 && s.Status == StatusIdle })
	lines := sentLines(log)
	set, prompt := indexOf(lines, `"method":"session/set_model"`), indexOf(lines, `"method":"session/prompt"`)
	created := indexOf(lines, `"method":"session/new"`)
	if created < 0 || created > set {
		t.Fatalf("session/new must come before set_model: %q", lines)
	}
	if set < 0 || prompt < 0 || set > prompt {
		t.Fatalf("set_model must come before the prompt: %q", lines)
	}
	if !strings.Contains(lines[set], `"sessionId":"s1"`) || !strings.Contains(lines[set], `"modelId":"composer-2.5"`) {
		t.Errorf("set_model %s", lines[set])
	}
	if s := ch.Snapshot(); len(s.Messages) != 2 || s.Messages[1].Parts[0].Text != "pong: hello" {
		t.Errorf("no note when the model switched: %+v", s.Messages)
	}
}

func TestACPModelTheAgentRefusesStillRunsTheTurn(t *testing.T) {
	ch, log := startACPLog(t, Options{Protocol: "acp", Model: "composer-2.5"}, "SETMODEL_FAIL=1")
	if err := ch.Send("hello"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the turn", func() bool { s := ch.Snapshot(); return len(s.Messages) == 3 && s.Status == StatusIdle })
	if indexOf(sentLines(log), `"method":"session/prompt"`) < 0 {
		t.Fatal("the prompt was not sent")
	}
	notes := 0
	for _, m := range ch.Snapshot().Messages {
		if m.Role == RoleSystem && m.Parts[0].Text == "The agent would not switch to composer-2.5; it is using its default model." {
			notes++
		}
	}
	if notes != 1 {
		t.Errorf("want one note that the model did not switch, got %d: %+v", notes, ch.Snapshot().Messages)
	}
	if last := ch.Snapshot().Messages[2]; last.Role != RoleAssistant || last.Parts[0].Text != "pong: hello" {
		t.Errorf("the answer: %+v", last)
	}
}

func TestACPWithoutAModelSendsNoSetModel(t *testing.T) {
	ch, log := startACPLog(t, Options{Protocol: "acp"})
	if err := ch.Send("hello"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the turn", func() bool { s := ch.Snapshot(); return len(s.Messages) == 2 && s.Status == StatusIdle })
	if lines := sentLines(log); indexOf(lines, "session/set_model") >= 0 {
		t.Errorf("no model was asked for, but: %q", lines)
	}
}

func TestRetryAddsNoUserMessage(t *testing.T) {
	ch, log := startACPLog(t, Options{Protocol: "acp"})
	if err := ch.Send("hello"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first turn", func() bool { s := ch.Snapshot(); return len(s.Messages) == 2 && s.Status == StatusIdle })
	if err := ch.Retry("again"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the retried turn", func() bool { s := ch.Snapshot(); return len(s.Messages) == 3 && s.Status == StatusIdle })
	s := ch.Snapshot()
	if n := countRole(s.Messages, RoleUser); n != 1 {
		t.Errorf("the user's message shows %d times, want once", n)
	}
	if s.Messages[2].Role != RoleAssistant || s.Messages[2].Parts[0].Text != "pong: again" {
		t.Errorf("the retried prompt was not answered: %+v", s.Messages[2])
	}
	if indexOf(sentLines(log), `"text":"again"`) < 0 {
		t.Error("the agent was not sent the retried prompt")
	}
}

func TestRetryBeforeTheSessionIsReadyIsSentOnceItIs(t *testing.T) {
	w := newACPWire(t.TempDir(), "", nil)
	c := newConvo()
	w.hello() // initialize is request 1
	if lines := w.retry("again"); len(lines) != 0 {
		t.Fatalf("sent before the session existed: %v", lines)
	}
	_, send := w.apply(c, []byte(`{"jsonrpc":"2.0","id":1,"result":{}}`)) // session/new is request 2
	if len(send) != 1 || strings.Contains(fmtJSON(send[0]), "session/prompt") {
		t.Fatalf("want only session/new sent, got %v", send)
	}
	_, send = w.apply(c, []byte(`{"jsonrpc":"2.0","id":2,"result":{"sessionId":"s1"}}`))
	if len(send) != 1 {
		t.Fatalf("want the held prompt sent once, got %v", send)
	}
	if raw := fmtJSON(send[0]); !strings.Contains(raw, `"method":"session/prompt"`) || !strings.Contains(raw, `"text":"again"`) {
		t.Errorf("sent %s", raw)
	}
	if n := countRole(c.snapshot().Messages, RoleUser); n != 0 {
		t.Errorf("a retry added %d user messages to the thread", n)
	}
}

func TestRetryNeedsAnACPAgent(t *testing.T) {
	ch, err := Start(fakeAgent(t, "cat >/dev/null"), t.TempDir(), os.Environ(), Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ch.Kill(); <-ch.Done() })
	if err := ch.Retry("again"); err == nil {
		t.Error("Claude has no way to take a retry without a new message")
	}
}

func TestACPSuccessfulPromptDoesNotReportAnError(t *testing.T) {
	called := make(chan string, 1)
	w := newACPWire(t.TempDir(), "", nil)
	w.onPromptError = func(errText, prompt string) { called <- errText }
	c := newConvo()
	w.ready, w.sessionID = true, "s1"
	if _, send := w.prompt(c, "hello"); len(send) != 1 {
		t.Fatalf("want the prompt sent, got %v", send)
	}
	if _, ok := w.prompts[1]; !ok {
		t.Fatal("the prompt is not waiting for an answer under id 1")
	}
	w.apply(c, []byte(`{"jsonrpc":"2.0","id":1,"result":{"stopReason":"end_turn"}}`))
	// asserting that nothing happens, so a short window is the test
	select {
	case errText := <-called:
		t.Errorf("a successful prompt reported an error: %q", errText)
	case <-time.After(200 * time.Millisecond):
	}
}

func TestACPAuthRequiredOnPromptReportsTheSignInMessage(t *testing.T) {
	type refusal struct{ errText, prompt string }
	got := make(chan refusal, 1)
	w := newACPWire(t.TempDir(), "", nil)
	w.onPromptError = func(errText, prompt string) { got <- refusal{errText, prompt} }
	c := newConvo()
	w.ready, w.sessionID = true, "s1"
	w.prompt(c, "hello")
	w.apply(c, []byte(`{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"auth_required"}}`))
	select {
	case r := <-got:
		if want := (refusal{grokSignedOut, "hello"}); r != want {
			t.Errorf("got %+v, want %+v", r, want)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the sign-in error was not reported")
	}
}

func TestACPModelIsSetOnTheLoadedSessionBeforeQueuedPrompts(t *testing.T) {
	w := newACPWire(t.TempDir(), "old-sess", nil)
	w.model = "m1"
	c := newConvo()
	w.hello()                                                  // initialize is request 1
	w.apply(c, []byte(`{"jsonrpc":"2.0","id":1,"result":{}}`)) // session/load is request 2
	w.prompt(c, "hi")                                          // held until the session exists
	_, send := w.apply(c, []byte(`{"jsonrpc":"2.0","id":2,"result":{}}`))
	if len(send) != 2 {
		t.Fatalf("want set_model then the prompt, got %v", send)
	}
	set := fmtJSON(send[0])
	if !strings.Contains(set, `"method":"session/set_model"`) || !strings.Contains(set, `"sessionId":"old-sess"`) || !strings.Contains(set, `"modelId":"m1"`) {
		t.Errorf("first send %s, want set_model for old-sess", set)
	}
	if !strings.Contains(fmtJSON(send[1]), `"method":"session/prompt"`) {
		t.Errorf("second send %s, want the queued prompt", fmtJSON(send[1]))
	}
}

func TestACPModelIsSetOnceAfterAFailedLoadStartsANewSession(t *testing.T) {
	w := newACPWire(t.TempDir(), "gone", nil)
	w.model = "m1"
	c := newConvo()
	w.hello()
	w.apply(c, []byte(`{"jsonrpc":"2.0","id":1,"result":{}}`)) // session/load is request 2
	_, send := w.apply(c, []byte(`{"jsonrpc":"2.0","id":2,"error":{"code":-32602,"message":"session not found"}}`))
	if len(send) != 1 || !strings.Contains(fmtJSON(send[0]), `"method":"session/new"`) {
		t.Fatalf("want a new session after the failed load, got %v", send)
	}
	_, send = w.apply(c, []byte(`{"jsonrpc":"2.0","id":3,"result":{"sessionId":"s2"}}`)) // session/new is request 3
	sets := 0
	for _, s := range send {
		if line := fmtJSON(s); strings.Contains(line, `"method":"session/set_model"`) {
			sets++
			if !strings.Contains(line, `"sessionId":"s2"`) || !strings.Contains(line, `"modelId":"m1"`) {
				t.Errorf("set_model %s, want the new session s2", line)
			}
		}
	}
	if sets != 1 {
		t.Errorf("set_model sent %d times, want once: %v", sets, send)
	}
}

func TestRetryAfterTheAgentExitedReturnsErrExited(t *testing.T) {
	ch, err := Start(fakeAgent(t, "exit 0"), t.TempDir(), os.Environ(), Options{Protocol: "acp"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ch.Kill(); <-ch.Done() })
	select {
	case <-ch.Done():
	case <-time.After(15 * time.Second):
		t.Fatal("the agent did not exit")
	}
	sendErr := ch.Send("hello")
	if sendErr != ErrExited {
		t.Fatalf("Send after exit: %v, want ErrExited", sendErr)
	}
	if err := ch.Retry("again"); err != sendErr {
		t.Errorf("Retry after exit: %v, want the same error Send gives: %v", err, sendErr)
	}
}
