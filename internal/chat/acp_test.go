package chat

import (
	"os"
	"strings"
	"sync"
	"testing"
)

// acpAgent is a shell script that speaks enough ACP to hold a conversation the way
// `grok agent stdio` does: it answers the handshake, streams a thought, some words
// and a tool call for every prompt, and reports what the turn used. The word ASK in
// a prompt makes it request permission first, SLOW makes it wait to be cancelled, and
// LOADFAIL in the environment makes session/load fail.
const acpAgent = `
sid=sess-new
rpc() { echo "$1"; }
while IFS= read -r line; do
  id=""; [[ $line =~ \"id\":([0-9]+) ]] && id=${BASH_REMATCH[1]}
  case "$line" in
  *'"method":"initialize"'*)
    case "$line" in *'"clientInfo"'*'"guild"'*) ;; *) echo "no clientInfo" >&2;; esac
    rpc '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}';;
  *'"method":"session/new"'*)
    rpc '{"jsonrpc":"2.0","method":"_x.ai/models/update","params":{"currentModelId":"grok-4.7","availableModels":[{"modelId":"grok-4.7","_meta":{"totalContextTokens":256000}}]}}'
    rpc '{"jsonrpc":"2.0","id":'$id',"result":{"sessionId":"'$sid'"}}'
    rpc '{"jsonrpc":"2.0","method":"_x.ai/sessions/changed","params":{"upserted":[{"sessionId":"'$sid'","yolo":false}]}}';;
  *'"method":"session/load"'*)
    if [ -n "$LOADFAIL" ]; then
      rpc '{"jsonrpc":"2.0","id":'$id',"error":{"code":-32000,"message":"session not found"}}'
    else
      rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-old","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"earlier "}}}}'
      rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-old","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"question"}}}}'
      rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-old","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"earlier answer"}}}}'
      rpc '{"jsonrpc":"2.0","id":'$id',"result":{}}'
    fi;;
  *'"method":"session/prompt"'*)
    text=${line#*\"text\":\"}; text=${text%%\"*}
    sess=${line#*\"sessionId\":\"}; sess=${sess%%\"*}
    rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"'$sess'","update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"Thinking"}},"_meta":{"totalTokens":1500}}}'
    rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"'$sess'","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"po"}},"_meta":{"totalTokens":1500}}}'
    rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"'$sess'","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ng: '"$text"'"}},"_meta":{"totalTokens":1500}}}'
    case "$text" in
    *SLOW*)
      IFS= read -r next
      case "$next" in
        *'"method":"session/cancel"'*) rpc '{"jsonrpc":"2.0","id":'$id',"result":{"stopReason":"cancelled"}}';;
        *) echo "expected a cancel, got: $next" >&2;;
      esac
      continue;;
    *ASK*)
      rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"'$sess'","update":{"sessionUpdate":"tool_call","toolCallId":"call-1","title":"run_terminal_command","rawInput":{"command":"rm -rf build"},"_meta":{"x.ai/tool":{"name":"run_terminal_command","label":"Run Command","kind":"execute"}}}}}'
      rpc '{"jsonrpc":"2.0","id":900,"method":"session/request_permission","params":{"sessionId":"'$sess'","toolCall":{"toolCallId":"call-1","kind":"execute","title":"Execute rm -rf build","rawInput":{"command":"rm -rf build"},"_meta":{"x.ai/tool":{"label":"Run Command"}}},"options":[{"optionId":"always-allow","name":"Always","kind":"allow_always"},{"optionId":"allow-once","name":"Yes","kind":"allow_once"},{"optionId":"reject-once","name":"No","kind":"reject_once"}]}}'
      read -r answer
      case "$answer" in
        *'"optionId":"allow-once"'*) word=allowed; status=completed;;
        *'"optionId":"reject-once"'*) word=denied; status=failed;;
        *) word="garbled:$answer"; status=failed;;
      esac
      rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"'$sess'","update":{"sessionUpdate":"tool_call_update","toolCallId":"call-1","status":"'$status'","rawOutput":{"output_for_prompt":"exit: 0"}}}}'
      rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"'$sess'","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" '$word'"}}}}';;
    *)
      rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"'$sess'","update":{"sessionUpdate":"tool_call","toolCallId":"call-1","title":"run_terminal_command","rawInput":{"command":"echo hi"},"_meta":{"x.ai/tool":{"name":"run_terminal_command","label":"Run Command","kind":"execute"}}}}}'
      rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"'$sess'","update":{"sessionUpdate":"tool_call_update","toolCallId":"call-1","status":"completed","rawOutput":{"output_for_prompt":"exit: 0\nhi"}}}}'
      rpc '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"'$sess'","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" done"}}}}';;
    esac
    rpc '{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"'$sess'","update":{"sessionUpdate":"turn_completed","stop_reason":"end_turn","usage":{"inputTokens":100,"outputTokens":20,"cachedReadTokens":900,"cacheCreationTokens":0,"costUsdTicks":50000000}}}}'
    rpc '{"jsonrpc":"2.0","id":'$id',"result":{"stopReason":"end_turn"}}';;
  esac
done
`

// startACP starts the fake ACP agent and reports the session ids it is told about.
func startACP(t *testing.T, session string, env ...string) (*Chat, *sessionLog) {
	t.Helper()
	argv := fakeAgent(t, acpAgent)
	log := &sessionLog{}
	ch, err := Start(argv, t.TempDir(), append(os.Environ(), env...),
		Options{Protocol: "acp", Session: session, OnSession: log.add})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = ch.Kill()
		<-ch.Done()
	})
	return ch, log
}

type sessionLog struct {
	mu  sync.Mutex
	ids []string
}

func (l *sessionLog) add(id string) { l.mu.Lock(); l.ids = append(l.ids, id); l.mu.Unlock() }
func (l *sessionLog) get() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.ids...)
}

func idle(ch *Chat) bool { return ch.Status() == StatusIdle && !ch.Waiting() }

func TestACPConversationIsDrawnLikeAnyOther(t *testing.T) {
	ch, log := startACP(t, "")
	// sent at once, before the handshake can have finished: it waits for the session
	if err := ch.Send("hello"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the turn", func() bool {
		s := ch.Snapshot()
		return len(s.Messages) == 2 && s.Status == StatusIdle && s.Usage.Total() > 0
	})
	s := ch.Snapshot()
	waitFor(t, "session id", func() bool { return len(log.get()) == 1 })
	if got := log.get(); got[0] != "sess-new" {
		t.Errorf("session ids %v", got)
	}
	u, a := s.Messages[0], s.Messages[1]
	if u.Role != RoleUser || u.Parts[0].Text != "hello" || !u.Delivered {
		t.Errorf("user %+v", u)
	}
	if a.Role != RoleAssistant || a.Streaming || len(a.Parts) != 4 {
		t.Fatalf("assistant %+v", a)
	}
	if a.Parts[0].Type != PartThinking || a.Parts[0].Text != "Thinking" {
		t.Errorf("thinking %+v", a.Parts[0])
	}
	if a.Parts[1].Type != PartText || a.Parts[1].Text != "pong: hello" {
		t.Errorf("text %+v", a.Parts[1])
	}
	tool := a.Parts[2]
	if tool.Type != PartTool || tool.Tool != "Run Command" || tool.Summary != "echo hi" || !tool.Done || tool.IsError || tool.Result != "exit: 0\nhi" {
		t.Errorf("tool %+v", tool)
	}
	if a.Parts[3].Type != PartText || a.Parts[3].Text != " done" {
		t.Errorf("text after the tool is its own part: %+v", a.Parts[3])
	}
	// what the turn used, the model and how full its context is
	if s.Usage.Input != 100 || s.Usage.Output != 20 || s.Usage.CacheRead != 900 || s.CostUSD != 0.005 {
		t.Errorf("usage %+v cost %v", s.Usage, s.CostUSD)
	}
	if s.Model != "grok-4.7" || s.Context != 1500 || s.ContextWindow != 256000 || s.PermissionMode != "default" {
		t.Errorf("model %q context %d/%d mode %q", s.Model, s.Context, s.ContextWindow, s.PermissionMode)
	}
	// a second turn adds to the totals and the message list
	if err := ch.Send("again"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second turn", func() bool { s := ch.Snapshot(); return len(s.Messages) == 4 && s.Status == StatusIdle })
	if s = ch.Snapshot(); s.Usage.Output != 40 || s.CostUSD != 0.01 {
		t.Errorf("totals add up: %+v %v", s.Usage, s.CostUSD)
	}
}

func TestACPPermissionAllowAndDeny(t *testing.T) {
	ch, _ := startACP(t, "")
	_ = ch.Send("ASK first")
	waitFor(t, "permission", ch.Waiting)
	p := ch.Snapshot().Permissions[0]
	if p.Tool != "Run Command" || p.Summary != "rm -rf build" || len(p.Questions) != 0 {
		t.Fatalf("%+v", p)
	}
	if err := ch.Respond("nope", true, ""); err == nil {
		t.Error("an unknown request must fail")
	}
	if err := ch.Respond(p.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "allowed", func() bool {
		s := ch.Snapshot()
		return s.Status == StatusIdle && len(s.Messages) == 2 && strings.HasSuffix(s.Messages[1].Parts[len(s.Messages[1].Parts)-1].Text, "allowed")
	})
	if tool := ch.Snapshot().Messages[1].Parts[2]; !tool.Done || tool.IsError {
		t.Errorf("an allowed tool call completes: %+v", tool)
	}
	// and denied: the agent is told to reject, and the tool call is marked failed
	_ = ch.Send("ASK second")
	waitFor(t, "second permission", ch.Waiting)
	if err := ch.Respond(ch.Snapshot().Permissions[0].ID, false, ""); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "denied", func() bool {
		s := ch.Snapshot()
		if s.Status != StatusIdle || len(s.Messages) != 4 {
			return false
		}
		m := s.Messages[3]
		return strings.HasSuffix(m.Parts[len(m.Parts)-1].Text, "denied") && m.Parts[2].IsError
	})
	if err := ch.Answer("x", map[string]string{"a": "b"}); err == nil {
		t.Error("this agent does not ask questions this way")
	}
}

func TestACPInterruptCancelsTheTurn(t *testing.T) {
	ch, _ := startACP(t, "")
	_ = ch.Send("SLOW")
	waitFor(t, "words arrive", func() bool {
		s := ch.Snapshot()
		return len(s.Messages) == 2 && s.Status == StatusWorking
	})
	if err := ch.Interrupt(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "turn ends", func() bool { return idle(ch) && !ch.Snapshot().Messages[1].Streaming })
	// the conversation is still usable
	_ = ch.Send("after")
	waitFor(t, "answer", func() bool { s := ch.Snapshot(); return len(s.Messages) == 4 && s.Status == StatusIdle })
}

func TestACPResumesAConversationOrStartsANewOne(t *testing.T) {
	ch, log := startACP(t, "sess-old")
	_ = ch.Send("hi")
	waitFor(t, "turn", func() bool { s := ch.Snapshot(); return len(s.Messages) == 4 && s.Status == StatusIdle })
	waitFor(t, "session id", func() bool { return len(log.get()) == 1 })
	if got := log.get(); got[0] != "sess-old" {
		t.Errorf("a conversation the agent still has is picked up again: %v", got)
	}
	// the agent replayed what was said before, and with no thread of our own that became the thread
	s := ch.Snapshot()
	if s.Messages[0].Role != RoleUser || s.Messages[0].Parts[0].Text != "earlier question" || !s.Messages[0].Delivered ||
		s.Messages[1].Role != RoleAssistant || s.Messages[1].Parts[0].Text != "earlier answer" || s.Messages[1].Streaming ||
		s.Messages[2].Parts[0].Text != "hi" {
		t.Errorf("%+v", s.Messages)
	}
	// the agent has lost it: a new conversation starts, and the caller is told its id
	ch2, log2 := startACP(t, "sess-gone", "LOADFAIL=1")
	_ = ch2.Send("hi")
	waitFor(t, "turn", func() bool { s := ch2.Snapshot(); return len(s.Messages) == 2 && s.Status == StatusIdle })
	waitFor(t, "session id", func() bool { return len(log2.get()) == 1 })
	if got := log2.get(); got[0] != "sess-new" {
		t.Errorf("fell back to a new conversation: %v", got)
	}
}

func TestACPAgentThatCannotStartExplainsWhy(t *testing.T) {
	ch, err := Start(fakeAgent(t, `
IFS= read -r line
id=1
echo '{"jsonrpc":"2.0","id":1,"error":{"code":-32000,"message":"not signed in"}}'
sleep 5
`), t.TempDir(), os.Environ(), Options{Protocol: "acp"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ch.Kill(); <-ch.Done() })
	waitFor(t, "the reason", func() bool {
		s := ch.Snapshot()
		return len(s.Messages) == 1 && s.Messages[0].Role == RoleSystem && strings.Contains(s.Messages[0].Parts[0].Text, "not signed in")
	})
}

func TestACPReplayIsIgnoredWhenTheThreadIsAlreadyHere(t *testing.T) {
	hist := t.TempDir() + "/chat.json"
	SaveHistory(hist, []Message{
		{ID: "u1", Role: RoleUser, Delivered: true, Parts: []Part{{Type: PartText, Text: "earlier question"}}},
		{ID: "a1", Role: RoleAssistant, Parts: []Part{{Type: PartText, Text: "earlier answer"}}},
	}, Totals{CostUSD: 0.5})
	ch, err := Start(fakeAgent(t, acpAgent), t.TempDir(), os.Environ(), Options{Protocol: "acp", Session: "sess-old", HistoryPath: hist})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ch.Kill(); <-ch.Done() })
	_ = ch.Send("hi")
	waitFor(t, "turn", func() bool { s := ch.Snapshot(); return len(s.Messages) == 4 && s.Status == StatusIdle })
	s := ch.Snapshot()
	if s.Messages[0].ID != "u1" || s.Messages[1].ID != "a1" || s.Messages[2].Parts[0].Text != "hi" {
		t.Errorf("the replay must not add to a thread we already have: %+v", s.Messages)
	}
	if s.CostUSD != 0.505 {
		t.Errorf("cost carries over: %v", s.CostUSD)
	}
}

func TestACPAuthRequiredSaysToSignIn(t *testing.T) {
	for name, script := range map[string]string{
		"session/new": `
while IFS= read -r line; do
  case "$line" in
  *'"method":"initialize"'*) echo '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":1}}';;
  *'"method":"session/new"'*) echo '{"jsonrpc":"2.0","id":2,"error":{"code":-32000,"message":"auth_required"}}';;
  esac
done
`,
		"session/prompt": `
while IFS= read -r line; do
  id=""; [[ $line =~ \"id\":([0-9]+) ]] && id=${BASH_REMATCH[1]}
  case "$line" in
  *'"method":"initialize"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":1}}';;
  *'"method":"session/new"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"sessionId":"s1"}}';;
  *'"method":"session/prompt"'*) echo '{"jsonrpc":"2.0","id":'$id',"error":{"code":-32000,"message":"auth_required"}}';;
  esac
done
`,
	} {
		t.Run(name, func(t *testing.T) {
			ch, err := Start(fakeAgent(t, script), t.TempDir(), os.Environ(), Options{Protocol: "acp"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ch.Kill(); <-ch.Done() })
			if err := ch.Send("hello"); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the sign-in message", func() bool {
				for _, m := range ch.Snapshot().Messages {
					if m.Role == RoleSystem && strings.Contains(m.Parts[0].Text, "grok login") && !strings.Contains(m.Parts[0].Text, "auth_required") {
						return true
					}
				}
				return false
			})
		})
	}
}

func TestACPErrorShowsTheAgentsReason(t *testing.T) {
	for name, data := range map[string]string{
		"object": `{"message":"reasoning effort not supported"}`,
		"text":   `"reasoning effort not supported"`,
	} {
		t.Run(name, func(t *testing.T) {
			script := `
while IFS= read -r line; do
  id=""; [[ $line =~ \"id\":([0-9]+) ]] && id=${BASH_REMATCH[1]}
  case "$line" in
  *'"method":"initialize"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":1}}';;
  *'"method":"session/new"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"sessionId":"s1"}}';;
  *'"method":"session/prompt"'*) echo '{"jsonrpc":"2.0","id":'$id',"error":{"code":-32602,"message":"Invalid params","data":` + data + `}}';;
  esac
done
`
			ch, err := Start(fakeAgent(t, script), t.TempDir(), os.Environ(), Options{Protocol: "acp"})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = ch.Kill(); <-ch.Done() })
			if err := ch.Send("hello"); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the agent's reason", func() bool {
				for _, m := range ch.Snapshot().Messages {
					if m.Role == RoleSystem && strings.Contains(m.Parts[0].Text, "Invalid params: reasoning effort not supported") {
						return true
					}
				}
				return false
			})
		})
	}
}
