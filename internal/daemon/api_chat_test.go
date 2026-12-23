//go:build integration

package daemon

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/sessions"
	"github.com/nickreck/guild/internal/status"
)

// chatAgent replaces the harness's fake claude with one that speaks
// stream-json: every user line gets an answer ("pong: <text>"), and the word
// ASK in a message makes it ask permission for a tool call first.
const chatAgent = `#!/bin/bash
case "$1" in
--version) echo "claude 1.0"; exit 0;;
--help) echo "--model 'opus' claude"; exit 0;;
auth) echo '{"loggedIn":true}'; exit 0;;
esac
echo "$@" >> "$GUILD_HOME/argv.log"
announced=
while IFS= read -r line; do
  case "$line" in *'"type":"user"'*) ;; *) continue;; esac
  if [ -z "$announced" ]; then
    announced=1
    echo '{"type":"system","subtype":"init","slash_commands":["compact","cost","ship-it"]}'
  fi
  text=${line#*\"content\":\"}; text=${text%%\"*}
  echo '{"type":"system","subtype":"status","status":"requesting"}'
  case "$text" in *ASK*)
    echo '{"type":"control_request","request_id":"p1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"ls"}}}'
    read -r answer
    case "$answer" in *'"behavior":"allow"'*) text="$text allowed";; *) text="$text denied";; esac;;
  esac
  case "$text" in *QUIZ*)
    qid=q1; case "$text" in *QUIZ2*) qid=q2;; *QUIZ3*) qid=q3;; esac
    echo '{"type":"control_request","request_id":"'$qid'","request":{"subtype":"can_use_tool","tool_name":"AskUserQuestion","input":{"questions":[{"question":"Which color?","header":"Color","options":[{"label":"Red"},{"label":"Blue"}]}]}}}'
    read -r answer
    case "$answer" in *'"Which color?":"Blue"'*) text="$text blue";; *'Decide yourself'*) text="$text decided";; *) text="$text nope";; esac;;
  esac
  echo '{"type":"assistant","message":{"id":"msg_'$RANDOM$RANDOM'","content":[{"type":"text","text":"pong: '"$text"'"}]}}'
  echo '{"type":"result","is_error":false,"total_cost_usd":0.01}'
done
`

func useChatAgent(t *testing.T, h *harness) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(h.home, "bin", "claude"), []byte(chatAgent), 0o755); err != nil {
		t.Fatal(err)
	}
	agents.ForgetCached()
}

func (h *harness) chatSnapshot(id string) chat.Snapshot {
	h.t.Helper()
	var snap chat.Snapshot
	h.want(200, "GET", "/v1/sessions/"+id+"/chat", nil, &snap)
	return snap
}

func (h *harness) newChat(prompt string) sessions.Row {
	h.t.Helper()
	var row sessions.Row
	h.want(200, "POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: prompt, Name: "c", Mode: "chat"}, &row)
	return row
}

// create posts a session and returns the row the daemon answered with: a fresh value, because
// decoding into an old one keeps fields the reply left out (mode is omitted when empty).
func (h *harness) create(req sessions.CreateRequest) sessions.Row {
	h.t.Helper()
	var row sessions.Row
	h.want(200, "POST", "/v1/sessions", req, &row)
	return row
}

func (h *harness) setMode(id, mode string) sessions.Row {
	h.t.Helper()
	var row sessions.Row
	h.want(200, "POST", "/v1/sessions/"+id+"/mode", ModeRequest{Mode: mode}, &row)
	return row
}

func lastAssistantText(s chat.Snapshot) string {
	for i := len(s.Messages) - 1; i >= 0; i-- {
		if m := s.Messages[i]; m.Role == chat.RoleAssistant && len(m.Parts) > 0 {
			return m.Parts[len(m.Parts)-1].Text
		}
	}
	return ""
}

func TestChatSessionConversation(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	sub, unsub := h.srv.bus.Subscribe()
	// Drain the bus as events arrive: its subscriber buffer is small and drops events when full,
	// which a slow run (-race) would otherwise hit before the poll below reads anything.
	var seenMu sync.Mutex
	var seen []events.Event
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for e := range sub {
			seenMu.Lock()
			seen = append(seen, e)
			seenMu.Unlock()
		}
	}()
	defer func() { unsub(); <-drained }()

	row := h.newChat("hello")
	if row.Mode != "chat" {
		t.Fatalf("mode %q", row.Mode)
	}
	// the first prompt arrives as a message; the answer follows
	waitFor(t, "first answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: hello" })
	snap := h.chatSnapshot(row.ID)
	if snap.Messages[0].Role != chat.RoleUser || snap.Messages[0].Parts[0].Text != "hello" || snap.CostUSD != 0.01 {
		t.Fatalf("%+v", snap)
	}
	// the slash commands the agent announced are part of the snapshot
	waitFor(t, "slash commands", func() bool { return len(h.chatSnapshot(row.ID).Commands) == 3 })
	if cmds := h.chatSnapshot(row.ID).Commands; cmds[0].Name != "compact" || cmds[0].Description == "" || cmds[2].Name != "ship-it" {
		t.Errorf("commands %+v", cmds)
	}
	// the agent was started in its structured mode, with the permission hook-up and no prompt argument
	argv := h.argvLog()
	for _, want := range []string{"-p", "--input-format stream-json", "--output-format stream-json", "--permission-prompt-tool stdio", "--session-id"} {
		if !strings.Contains(argv, want) {
			t.Errorf("argv %q lacks %q", argv, want)
		}
	}
	if strings.Contains(argv, "hello") {
		t.Errorf("the prompt must be sent as a message, not an argument: %q", argv)
	}

	// a conversation that is not working is waiting for the user, once it has stayed quiet for
	// status.SettleAfter: the clock runs that long on every poll rather than the test waiting it out
	var skew atomic.Int64
	h.srv.sess.SetClock(func() time.Time { return time.Now().Add(time.Duration(skew.Load())) })
	waitFor(t, "waiting status", func() bool {
		h.srv.sess.Tick()
		skew.Add(int64(status.SettleAfter))
		var got sessions.Row
		h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
		return got.Status == sessions.StatusWaiting
	})
	// its changes went out on the event bus, numbered
	// The events are published asynchronously, so poll until the message has arrived.
	last, sawMessage, read := 0, false, 0
	waitFor(t, "a chat message event on the bus", func() bool {
		seenMu.Lock()
		pending := append([]events.Event(nil), seen[read:]...)
		read = len(seen)
		seenMu.Unlock()
		for _, e := range pending {
			{
				if ce, ok := e.Data.(sessions.ChatEvent); e.Type == "chat" && ok {
					if ce.Session != row.ID || ce.Seq <= last {
						t.Fatalf("event %+v after seq %d", ce, last)
					}
					last = ce.Seq
					sawMessage = sawMessage || ce.Type == chat.EventMessage
				}
			}
		}
		return sawMessage
	})
	// a resolved permission keeps its own id on the wire, next to the session
	raw, err := json.Marshal(sessions.ChatEvent{Session: "s1", Event: chat.Event{Type: chat.EventResolved, ID: "p1", Seq: 3}})
	if err != nil || string(raw) != `{"session":"s1","seq":3,"epoch":"","type":"resolved","id":"p1"}` {
		t.Errorf("%s %v", raw, err)
	}
	if !sawMessage || last == 0 || last > snap.Seq {
		t.Errorf("bus: sawMessage=%v last=%d snapshot seq=%d", sawMessage, last, snap.Seq)
	}

	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: "second"}, nil)
	waitFor(t, "second answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: second" })
	h.want(400, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: "  "}, nil)

	// a tool call waits for the user, and the session says so
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: "ASK"}, nil)
	waitFor(t, "permission", func() bool { return len(h.chatSnapshot(row.ID).Permissions) == 1 })
	var got sessions.Row
	waitFor(t, "approval status", func() bool {
		h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
		h.srv.sess.Tick()
		return got.Status == sessions.StatusApproval
	})
	h.want(409, "POST", "/v1/sessions/"+row.ID+"/chat/permission", ChatPermissionRequest{ID: "nope", Allow: true}, nil)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/permission", ChatPermissionRequest{ID: "p1", Allow: true}, nil)
	waitFor(t, "allowed answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: ASK allowed" })

	// it is a conversation, not a terminal
	h.want(404, "GET", "/v1/sessions/"+row.ID+"/attach", nil, nil)
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/interrupt", nil, nil)
}

// The first prompt is sent while the session starts; the bus must still carry the thread from
// its first event, the prompt, so an app following the session misses nothing.
func TestChatFirstPromptReachesTheBus(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	sub, unsub := h.srv.bus.Subscribe()
	var seenMu sync.Mutex
	var seen []events.Event
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		for e := range sub {
			seenMu.Lock()
			seen = append(seen, e)
			seenMu.Unlock()
		}
	}()
	defer func() { unsub(); <-drained }()

	row := h.newChat("hello")
	var first *sessions.ChatEvent
	waitFor(t, "a chat event on the bus", func() bool {
		seenMu.Lock()
		defer seenMu.Unlock()
		for _, e := range seen {
			if ce, ok := e.Data.(sessions.ChatEvent); ok && ce.Session == row.ID {
				first = &ce
				return true
			}
		}
		return false
	})
	if first.Seq != 1 || first.Type != chat.EventMessage || first.Message == nil || first.Message.Role != chat.RoleUser ||
		len(first.Message.Parts) == 0 || first.Message.Parts[0].Text != "hello" {
		t.Fatalf("the bus started the thread at %+v, not at the first prompt", first.Event)
	}
}

func TestChatEndpointsRejectATerminalSession(t *testing.T) {
	h := newHarness(t)
	row := h.newSession("hi")
	h.want(404, "GET", "/v1/sessions/"+row.ID+"/chat", nil, nil)
	h.want(404, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: "x"}, nil)
	h.want(404, "POST", "/v1/sessions/"+row.ID+"/chat/interrupt", nil, nil)
	h.want(404, "POST", "/v1/sessions/"+row.ID+"/chat/permission", ChatPermissionRequest{ID: "x"}, nil)
	h.want(404, "GET", "/v1/sessions/missing/chat", nil, nil)
}

func TestChatModeIsValidated(t *testing.T) {
	h := newHarness(t)
	h.want(400, "POST", "/v1/sessions", sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Prompt: "x", Mode: "hologram"}, nil)
}

func TestChatThreadSurvivesADaemonRestart(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	row := h.newChat("remember me")
	waitFor(t, "answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: remember me" })
	// the thread is saved after each finished turn
	waitFor(t, "history file", func() bool {
		raw, err := os.ReadFile(filepath.Join(h.home, "state", "chat-"+row.ID+".json"))
		return err == nil && strings.Contains(string(raw), "pong: remember me")
	})
	h.srv.sess.Shutdown()
	// Claude has saved its own transcript by now; without one a restore starts over.
	if row.ProviderSession == "" {
		t.Fatal("no provider session")
	}
	transcripts := filepath.Join(h.home, ".claude", "projects", "x")
	if err := os.MkdirAll(transcripts, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(transcripts, row.ProviderSession+".jsonl"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// a new manager on the same store restores the session and its thread
	h.srv.sess = sessions.New(h.srv.store, events.New(), "guild")
	if err := h.srv.sess.Restore(); err != nil {
		t.Fatal(err)
	}
	snap := h.chatSnapshot(row.ID)
	if len(snap.Messages) < 2 || snap.Messages[0].Parts[0].Text != "remember me" {
		t.Fatalf("%+v", snap)
	}
	if got := h.srv.sess.Targets(); len(got) != 1 {
		t.Errorf("%+v", got)
	}
}

func TestNewSessionsOpenAsAChatByDefault(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	// the harness defaults to the terminal; the real default is chat
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "session_view", Value: ""}, nil)
	row := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Name: "a"})
	if row.Mode != "chat" {
		t.Errorf("default mode %q", row.Mode)
	}
	// asking for the terminal wins
	row = h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Name: "b", Mode: "terminal"})
	if row.Mode != "" {
		t.Errorf("terminal mode %q", row.Mode)
	}
	// Grok has a chat view too
	row = h.create(sessions.CreateRequest{NoRepo: true, Tool: "grok", Model: "grok-4", Name: "c"})
	if row.Mode != "chat" {
		t.Errorf("grok mode %q", row.Mode)
	}
	// the setting turns the default around
	h.want(200, "POST", "/v1/settings", SettingRequest{Key: "session_view", Value: "terminal"}, nil)
	row = h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Name: "d"})
	if row.Mode != "" {
		t.Errorf("setting terminal gave %q", row.Mode)
	}
	h.want(400, "POST", "/v1/settings", SettingRequest{Key: "session_view", Value: "hologram"}, nil)
}

func TestSwitchingViewKeepsTheConversation(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	row := h.create(sessions.CreateRequest{NoRepo: true, Tool: "claude", Model: "opus", Name: "s", Mode: "terminal"})
	if row.Mode != "" || row.ProviderSession == "" {
		t.Fatalf("%+v", row)
	}
	// what Claude saved while it ran in the terminal
	dir := filepath.Join(h.home, ".claude", "projects", "x")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := `{"type":"user","timestamp":"2026-12-15T10:00:00Z","message":{"role":"user","content":"hello from the terminal"}}
{"type":"assistant","timestamp":"2026-12-15T10:00:01Z","message":{"id":"m1","content":[{"type":"text","text":"hi there"}]}}
`
	if err := os.WriteFile(filepath.Join(dir, row.ProviderSession+".jsonl"), []byte(transcript), 0o644); err != nil {
		t.Fatal(err)
	}
	h.want(404, "GET", "/v1/sessions/"+row.ID+"/chat", nil, nil)

	// to the chat: same conversation, and the old messages are already in the thread
	if got := h.setMode(row.ID, "chat"); got.Mode != "chat" {
		t.Fatalf("%+v", got)
	}
	waitFor(t, "seeded thread", func() bool {
		var snap chat.Snapshot
		return h.call("GET", "/v1/sessions/"+row.ID+"/chat", nil, &snap) == 200 && len(snap.Messages) == 2
	})
	snap := h.chatSnapshot(row.ID)
	if snap.Messages[0].Parts[0].Text != "hello from the terminal" || lastAssistantText(snap) != "hi there" {
		t.Fatalf("%+v", snap.Messages)
	}
	// the fake agent writes its launch line when its script starts, which can be just after the thread shows
	waitFor(t, "the chat launch to resume the conversation", func() bool {
		line := lastLine(h.argvLog())
		return strings.Contains(line, "-p") && strings.Contains(line, "stream-json") && strings.Contains(line, "--resume "+row.ProviderSession)
	})
	// switching to the mode it is already in changes nothing
	if got := h.setMode(row.ID, "chat"); got.Mode != "chat" {
		t.Fatalf("%+v", got)
	}

	// and back to the terminal
	if got := h.setMode(row.ID, "terminal"); got.Mode != "" {
		t.Fatalf("%+v", got)
	}
	waitFor(t, "the terminal launch to resume the conversation", func() bool {
		last := lastLine(h.argvLog())
		return !strings.Contains(last, "stream-json") && strings.Contains(last, "--resume "+row.ProviderSession)
	})
	h.want(404, "GET", "/v1/sessions/"+row.ID+"/chat", nil, nil)

	h.want(400, "POST", "/v1/sessions/"+row.ID+"/mode", ModeRequest{Mode: "hologram"}, nil)
	h.want(400, "POST", "/v1/sessions/"+row.ID+"/mode", ModeRequest{}, nil)
	h.want(400, "POST", "/v1/sessions/missing/mode", ModeRequest{Mode: "chat"}, nil)
}

func TestAgentQuestionsCanBeAnsweredThroughTheAPI(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	row := h.newChat("hello")
	waitFor(t, "first answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: hello" })

	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: "QUIZ"}, nil)
	waitFor(t, "question", func() bool { return len(h.chatSnapshot(row.ID).Permissions) == 1 })
	p := h.chatSnapshot(row.ID).Permissions[0]
	if p.Tool != "AskUserQuestion" || len(p.Questions) != 1 || p.Questions[0].Question != "Which color?" ||
		p.Questions[0].Header != "Color" || len(p.Questions[0].Options) != 2 || p.Questions[0].Options[1].Label != "Blue" {
		t.Fatalf("%+v", p)
	}
	h.want(409, "POST", "/v1/sessions/"+row.ID+"/chat/permission", ChatPermissionRequest{ID: "q1", Answers: map[string]string{"something else": "x"}}, nil)
	h.want(409, "POST", "/v1/sessions/"+row.ID+"/chat/permission", ChatPermissionRequest{ID: "nope", Answers: map[string]string{"Which color?": "Blue"}}, nil)
	if len(h.chatSnapshot(row.ID).Permissions) != 1 {
		t.Fatal("a refused answer must leave the question open")
	}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/permission", ChatPermissionRequest{ID: "q1", Answers: map[string]string{"Which color?": "Blue"}}, nil)
	waitFor(t, "the agent used the answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: QUIZ blue" })
}

// acpGrok replaces the harness's grok with one that speaks ACP the way `grok agent stdio`
// does, and still answers the version and model probes the daemon makes.
const acpGrok = `#!/bin/bash
case "$1" in
--version) echo "grok 1.0"; exit 0;;
--help) echo "grok"; exit 0;;
auth) echo '{"loggedIn":true}'; exit 0;;
models) printf 'Default model: grok-4\n- grok-4 (default)\n'; exit 0;;
esac
echo "$@" >> "$GUILD_HOME/argv.log"
while IFS= read -r line; do
  id=""; [[ $line =~ \"id\":([0-9]+) ]] && id=${BASH_REMATCH[1]}
  case "$line" in
  *'"method":"initialize"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":1}}';;
  *'"method":"session/new"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"sessionId":"sess-new"}}';;
  *'"method":"session/load"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{}}';;
  *'"method":"session/prompt"'*)
    text=${line#*\"text\":\"}; text=${text%%\"*}
    echo '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"sess-new","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"pong: '"$text"'"}}}}'
    echo '{"jsonrpc":"2.0","method":"_x.ai/session_notification","params":{"sessionId":"sess-new","update":{"sessionUpdate":"turn_completed","usage":{"inputTokens":10,"outputTokens":5,"costUsdTicks":10000000}}}}'
    echo '{"jsonrpc":"2.0","id":'$id',"result":{"stopReason":"end_turn"}}';;
  esac
done
`

func TestGrokRunsAsAChatOverACP(t *testing.T) {
	h := newHarness(t)
	if err := os.WriteFile(filepath.Join(h.home, "bin", "grok"), []byte(acpGrok), 0o755); err != nil {
		t.Fatal(err)
	}
	agents.ForgetCached()
	row := h.create(sessions.CreateRequest{NoRepo: true, Tool: "grok", Model: "grok-4", Prompt: "hello", Name: "g", Mode: "chat"})
	if row.Mode != "chat" {
		t.Fatalf("%+v", row)
	}
	// the reply text streams in before the turn's usage, so wait for both
	var snap chat.Snapshot
	waitFor(t, "first answer with its usage", func() bool {
		snap = h.chatSnapshot(row.ID)
		return lastAssistantText(snap) == "pong: hello" && snap.Usage.Output == 5
	})
	if snap.Messages[0].Role != chat.RoleUser || snap.Messages[0].Parts[0].Text != "hello" || snap.CostUSD != 0.001 {
		t.Fatalf("%+v", snap)
	}
	// it is `agent stdio`, with the model; the prompt went over the protocol
	argv := h.argvLog()
	if !strings.Contains(argv, "agent --model grok-4 stdio") || strings.Contains(argv, "hello") {
		t.Errorf("argv:\n%s", argv)
	}
	// the agent's own id for the conversation is kept, to pick it up again
	waitFor(t, "session id recorded", func() bool {
		var got sessions.Row
		h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
		return got.ProviderSession == "sess-new"
	})
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: "second"}, nil)
	waitFor(t, "second answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: second" })

	// to the terminal and back: the thread is still there, and the conversation is resumed by its own id
	if got := h.setMode(row.ID, "terminal"); got.Mode != "" {
		t.Fatalf("%+v", got)
	}
	waitFor(t, "the terminal launch to resume by the agent's id", func() bool {
		last := lastLine(h.argvLog())
		return strings.Contains(last, "--resume sess-new") && !strings.Contains(last, "stdio")
	})
	if got := h.setMode(row.ID, "chat"); got.Mode != "chat" {
		t.Fatalf("%+v", got)
	}
	waitFor(t, "thread after the round trip", func() bool {
		var s chat.Snapshot
		return h.call("GET", "/v1/sessions/"+row.ID+"/chat", nil, &s) == 200 && len(s.Messages) == 4
	})
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: "third"}, nil)
	waitFor(t, "answer after the round trip", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: third" })
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return lines[len(lines)-1]
}

// pastedImageBytes is an image whose base64 form (about 2.2 MB) is just over the 2 MB default body
// limit. The fake chat agent is a bash loop that reads a line a byte at a time, so a bigger image
// only makes the test slow without testing anything more.
const pastedImageBytes = 1700000

// A pasted screenshot travels as base64 inside the send body. A body past the 2 MB default
// used to be cut short and rejected; chat sends must accept a few max-size attachments.
func TestChatSendAcceptsALargeAttachment(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	row := h.newChat("hello")
	waitFor(t, "first answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: hello" })

	png := bytes.Repeat([]byte{0x89}, pastedImageBytes)
	body := ChatSendRequest{Text: "look", Attachments: []ChatAttachment{{Name: "shot.png", MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(png)}}}
	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", body, nil)
	// the whole image arrives intact: it is saved under the session's attachments folder
	waitFor(t, "attachment saved", func() bool {
		for _, m := range h.chatSnapshot(row.ID).Messages {
			for _, p := range m.Parts {
				if p.Type == chat.PartImage && p.Name == "shot.png" {
					return true
				}
			}
		}
		return false
	})
}

func TestReadJSONLimitRejectsAnOversizedBody(t *testing.T) {
	var dest map[string]string
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"text":"`+strings.Repeat("a", 64)+`"}`))
	err := readJSONLimit(r, &dest, 16)
	if err == nil || err.Error() != "request body too large" {
		t.Fatalf("got %v, want the too-large error", err)
	}
	r = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"text":"ok"}`))
	if err := readJSONLimit(r, &dest, 64); err != nil || dest["text"] != "ok" {
		t.Fatalf("got %v, %v", err, dest)
	}
}

// A chat reads its status from its own stream: what the agent's hooks report is
// ignored, and an approval shows as soon as the permission arrives, without a tick.
func TestChatSessionIgnoresHooksAndShowsApprovalAtOnce(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	row := h.newChat("hello")
	waitFor(t, "first answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: hello" })

	h.want(200, "POST", "/v1/sessions/"+row.ID+"/state", map[string]string{"state": "approval"}, nil)
	var got sessions.Row
	h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
	if got.Status == sessions.StatusApproval {
		t.Fatalf("a hook flipped a chat session to approval")
	}

	h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: "ASK"}, nil)
	waitFor(t, "approval status without a tick", func() bool {
		h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
		return got.Status == sessions.StatusApproval
	})
}

// The send handler notes the prompt after the message went out, so the agent's permission request
// can already be on record. The late turn start must not hide it until the next tick.
func TestLateTurnStartKeepsAChatsApproval(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	row := h.newChat("hello")
	waitFor(t, "first answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: hello" })

	ch, err := h.srv.sess.Chat(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.SendAttached("ASK", nil); err != nil {
		t.Fatal(err)
	}
	var got sessions.Row
	waitFor(t, "approval status", func() bool {
		h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
		return got.Status == sessions.StatusApproval
	})
	if err := h.srv.sess.NotePrompt(row.ID); err != nil {
		t.Fatal(err)
	}
	h.want(200, "GET", "/v1/sessions/"+row.ID, nil, &got)
	if got.Status != sessions.StatusApproval {
		t.Fatalf("a late turn start hid the approval: status %q", got.Status)
	}
}

func TestChatWindowAndPages(t *testing.T) {
	h := newHarness(t)
	useChatAgent(t, h)
	row := h.newChat("t0")
	waitFor(t, "first answer", func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: t0" })
	for i := 1; i < 3; i++ {
		tag := fmt.Sprint("t", i)
		h.want(200, "POST", "/v1/sessions/"+row.ID+"/chat/send", ChatSendRequest{Text: tag}, nil)
		waitFor(t, "answer "+tag, func() bool { return lastAssistantText(h.chatSnapshot(row.ID)) == "pong: "+tag })
	}
	full := h.chatSnapshot(row.ID)
	if len(full.Messages) != 6 || full.HasOlder {
		t.Fatalf("no limit must return everything: %d %v", len(full.Messages), full.HasOlder)
	}
	var win chat.Snapshot
	h.want(200, "GET", "/v1/sessions/"+row.ID+"/chat?limit=2", nil, &win)
	if len(win.Messages) != 2 || !win.HasOlder || win.Messages[0].ID != full.Messages[4].ID {
		t.Fatalf("window %+v", win)
	}
	h.want(400, "GET", "/v1/sessions/"+row.ID+"/chat?limit=x", nil, nil)
	h.want(400, "GET", "/v1/sessions/"+row.ID+"/chat?limit=0", nil, nil)

	base := "/v1/sessions/" + row.ID + "/chat/messages"
	var p chat.Page
	h.want(200, "GET", base+"?before="+full.Messages[4].ID+"&limit=3", nil, &p)
	if len(p.Messages) != 3 || p.Messages[0].ID != full.Messages[1].ID || !p.HasOlder || !p.HasNewer {
		t.Fatalf("before %+v", p)
	}
	h.want(200, "GET", base+"?after="+full.Messages[3].ID+"&limit=5", nil, &p)
	if len(p.Messages) != 2 || p.Messages[1].ID != full.Messages[5].ID || p.HasNewer || !p.HasOlder {
		t.Fatalf("after %+v", p)
	}
	h.want(404, "GET", base+"?before=nope&limit=3", nil, nil)
	h.want(400, "GET", base+"?limit=3", nil, nil)
	h.want(400, "GET", base+"?before=a&after=b&limit=3", nil, nil)
	h.want(400, "GET", base+"?before="+full.Messages[4].ID, nil, nil)
}
