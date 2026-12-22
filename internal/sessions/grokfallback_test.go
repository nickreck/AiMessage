package sessions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/grokaccess"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/store"
)

// refusalJSON is Grok Build's refusal, with its apostrophe quoted for the stub's single-quoted echo.
const refusalJSON = `{"code":-32602,"message":"Invalid params","data":"Permission Denied: Grok Build isn'\''t available for this account yet."}`

// acpLoop is the ACP server both stubs run. It logs every line it reads to $STUB_LOG/<name>.in,
// refuses every prompt when $STUB_LOG/<name>.refuse exists, and otherwise answers "pong".
const acpLoop = `
while IFS= read -r line; do
  echo "$line" >> "$STUB_LOG/$name.in"
  id=""; [[ $line =~ \"id\":([0-9]+) ]] && id=${BASH_REMATCH[1]}
  case "$line" in
  *'"method":"initialize"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true}}}';;
  *'"method":"session/new"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{"sessionId":"'$name'-sess"}}';;
  *'"method":"session/load"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{}}';;
  *'"method":"session/set_model"'*) echo '{"jsonrpc":"2.0","id":'$id',"result":{}}';;
  *'"method":"session/prompt"'*)
    sess=${line#*\"sessionId\":\"}; sess=${sess%%\"*}
    if [ -e "$STUB_LOG/$name.refuse" ]; then
      echo '{"jsonrpc":"2.0","id":'$id',"error":` + refusalJSON + `}'
    else
      echo '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"'$sess'","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"pong"}}}}'
      echo '{"jsonrpc":"2.0","id":'$id',"result":{"stopReason":"end_turn"}}'
    fi;;
  esac
done
`

// waitInTerminal keeps a terminal session running until it is killed, or exits on the refusal.
const waitInTerminal = `
if [ -e "$STUB_LOG/$name.refuse" ]; then echo "Permission Denied: Grok Build isn't available for this account yet."; exit 1; fi
while IFS= read -r line; do :; done
`

const grokStub = `#!/bin/bash
name=grok
echo "$*" >> "$STUB_LOG/grok.argv"
case "$1" in
--version) echo 'grok 9.9'; exit 0;;
models) printf 'Available models:\n  * grok-4.7 (default)\n'; exit 0;;
agent) ` + acpLoop + `;;
*) ` + waitInTerminal + `;;
esac
`

const cursorStub = `#!/bin/bash
name=cursor
echo "$*" >> "$STUB_LOG/cursor.argv"
case "$1" in
models) printf 'Available models\n\nauto - Auto (default)\ncomposer-2.5 - Composer 2.5\n'; exit 0;;
-p) echo "SUMMARY from cursor"; exit 0;;
acp) ` + acpLoop + `;;
*) ` + waitInTerminal + `;;
esac
`

// grokEnv is a manager whose grok tool is a stub Grok Build and whose Cursor Agent is a stub too
// (or, with sameCursor, the same program as Grok Build), with a fake clock for the refusal window.
type grokEnv struct {
	m      *Manager
	clk    *fakeClock
	access *grokaccess.Tracker
	logs   string
	toasts <-chan events.Event
}

func newGrokEnv(t *testing.T, sameCursor bool) *grokEnv {
	t.Helper()
	home := t.TempDir()
	t.Setenv("GUILD_HOME", home)
	t.Setenv("HOME", home)
	t.Setenv("PATH", "/usr/bin:/bin")
	logs := t.TempDir()
	t.Setenv("STUB_LOG", logs)
	bin := t.TempDir()
	grok := filepath.Join(bin, "grok")
	if err := os.WriteFile(grok, []byte(grokStub), 0o755); err != nil {
		t.Fatal(err)
	}
	cursor := filepath.Join(bin, "cursor-agent")
	if sameCursor {
		if err := os.Symlink(grok, cursor); err != nil {
			t.Fatal(err)
		}
	} else if err := os.WriteFile(cursor, []byte(cursorStub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GUILD_GROK_BIN", grok)
	t.Setenv("GUILD_CURSOR_BIN", cursor)
	t.Setenv("GUILD_CLAUDE_BIN", "")
	agents.ForgetCached()
	t.Cleanup(agents.ForgetCached)
	for _, dir := range []string{paths.ChatDir(), paths.StateDir()} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	bus := events.New()
	m := New(st, bus, "")
	clk := &fakeClock{t: time.Date(2026, 12, 22, 9, 0, 0, 0, time.UTC)}
	access := grokaccess.New(st, clk.Now)
	m.GrokAccess = access
	t.Cleanup(m.Shutdown)
	sub, unsub := bus.Subscribe()
	t.Cleanup(unsub)
	toasts := make(chan events.Event, 16)
	go func() {
		for e := range sub {
			if e.Type == "toast" {
				toasts <- e
			}
		}
	}()
	return &grokEnv{m: m, clk: clk, access: access, logs: logs, toasts: toasts}
}

func (e *grokEnv) log(name string) string {
	raw, _ := os.ReadFile(filepath.Join(e.logs, name))
	return string(raw)
}

func (e *grokEnv) refuse(t *testing.T, name string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(e.logs, name+".refuse"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *grokEnv) chat(t *testing.T, model, prompt string) Row {
	t.Helper()
	row, err := e.m.Create(CreateRequest{NoRepo: true, Tool: agents.Grok, Model: model, Mode: ModeChat, Name: "probe", Prompt: prompt})
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func (e *grokEnv) stored(t *testing.T, id string) store.Session {
	t.Helper()
	rec, err := e.m.store.GetSession(id)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// stillAfter asserts ok holds throughout a short window: for things that must not happen.
func stillAfter(t *testing.T, what string, ok func() bool) {
	t.Helper()
	end := time.Now().Add(700 * time.Millisecond)
	for time.Now().Before(end) {
		if !ok() {
			t.Fatalf("%s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func userTexts(thread []chat.Message) []string {
	var out []string
	for _, msg := range thread {
		if msg.Role != chat.RoleUser {
			continue
		}
		for _, p := range msg.Parts {
			if p.Type == chat.PartText {
				out = append(out, p.Text)
			}
		}
	}
	return out
}

func threadHas(thread []chat.Message, role, text string) bool {
	for _, msg := range thread {
		for _, p := range msg.Parts {
			if msg.Role == role && strings.Contains(p.Text, text) {
				return true
			}
		}
	}
	return false
}

func hasEvent(t *testing.T, m *Manager, id, kind string) bool {
	t.Helper()
	evs, err := m.store.ListSessionEvents(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if ev.SessionID == id && ev.Kind == kind {
			return true
		}
	}
	return false
}

func launches(log, prefix string) int {
	n := 0
	for _, line := range strings.Split(log, "\n") {
		if strings.HasPrefix(line, prefix) {
			n++
		}
	}
	return n
}

func TestFreshChatWhileRefusedStartsOnCursorAgent(t *testing.T) {
	e := newGrokEnv(t, false)
	if err := e.access.RecordRefusal(); err != nil {
		t.Fatal(err)
	}
	row := e.chat(t, "composer-2.5", "hello")
	if row.AgentCLI != agents.CursorBin || e.stored(t, row.ID).AgentCLI != agents.CursorBin {
		t.Fatalf("the session is not on Cursor Agent: row %q, stored %q", row.AgentCLI, e.stored(t, row.ID).AgentCLI)
	}
	waitUntil(t, "Cursor Agent's answer", func() bool { return threadHas(e.m.Thread(row.ID), chat.RoleAssistant, "pong") })
	in := e.log("cursor.in")
	setModel, prompt := strings.Index(in, `"session/set_model"`), strings.Index(in, `"session/prompt"`)
	if setModel < 0 || !strings.Contains(in, `"modelId":"composer-2.5"`) || prompt < setModel {
		t.Fatalf("the model was not set over ACP before the prompt:\n%s", in)
	}
	if !strings.Contains(e.log("cursor.argv"), "acp\n") {
		t.Fatalf("Cursor Agent was not started as an ACP server: %q", e.log("cursor.argv"))
	}
	if launches(e.log("grok.argv"), "agent") != 0 {
		t.Fatalf("Grok Build was launched while it refuses the account: %q", e.log("grok.argv"))
	}
}

func TestRefusedGrokBuildChatMovesToCursorAgent(t *testing.T) {
	e := newGrokEnv(t, false)
	e.refuse(t, "grok")
	row := e.chat(t, "", "hello")
	waitUntil(t, "Cursor Agent's answer", func() bool { return threadHas(e.m.Thread(row.ID), chat.RoleAssistant, "pong") })
	if !e.access.Refused() {
		t.Fatal("the refusal was not recorded")
	}
	if got := e.stored(t, row.ID).AgentCLI; got != agents.CursorBin {
		t.Fatalf("stored CLI %q", got)
	}
	in := e.log("cursor.in")
	if !strings.Contains(in, `"text":"hello"`) || strings.Contains(in, "taking over") {
		t.Fatalf("Cursor Agent did not get the bare refused message:\n%s", in)
	}
	if strings.Contains(in, `"session/load"`) || strings.Contains(in, `"session/set_model"`) {
		t.Fatalf("Cursor Agent was asked to load Grok's conversation or switch model:\n%s", in)
	}
	if got := userTexts(e.m.Thread(row.ID)); len(got) != 1 || got[0] != "hello" {
		t.Fatalf("the thread's user messages: %q", got)
	}
	if !threadHas(e.m.Thread(row.ID), chat.RoleSystem, "isn't available for this account") {
		t.Fatal("the thread lost the refusal note")
	}
	if !hasEvent(t, e.m, row.ID, "grok_fallback") {
		t.Fatal("no grok_fallback event")
	}
	want := "Grok Build isn't available for this account yet; continuing on Cursor Agent. Guild tries Grok Build again after " +
		e.clk.Now().Add(grokaccess.RetryAfter).Local().Format("Mon Jan 2 15:04") + "."
	if got := e.stored(t, row.ID).Activity; got != want {
		t.Fatalf("activity %q, want %q", got, want)
	}
	select {
	case ev := <-e.toasts:
		if msg := ev.Data.(map[string]string)["message"]; msg != "probe: "+want {
			t.Fatalf("toast %q", msg)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no toast")
	}
}

func TestHandoverGivesCursorAgentTheEarlierConversation(t *testing.T) {
	e := newGrokEnv(t, false)
	row := e.chat(t, "", "first question")
	waitUntil(t, "Grok Build's answer", func() bool { return threadHas(e.m.Thread(row.ID), chat.RoleAssistant, "pong") })
	e.refuse(t, "grok")
	ch, err := e.m.Chat(row.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := ch.Send("second question"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the handover prompt", func() bool { return strings.Contains(e.log("cursor.in"), `"session/prompt"`) })
	in := e.log("cursor.in")
	for _, want := range []string{"You are taking over this conversation from Grok Build", "User: first question", "Agent: pong", "The user's latest message follows.", "second question"} {
		if !strings.Contains(in, want) {
			t.Fatalf("the handover lacks %q:\n%s", want, in)
		}
	}
	if strings.Count(in, "User: second question") != 0 {
		t.Fatalf("the refused message is in the transcript as well as after it:\n%s", in)
	}
	waitUntil(t, "Cursor Agent's answer", func() bool { return countAssistant(e.m.Thread(row.ID), "pong") == 2 })
	if got := userTexts(e.m.Thread(row.ID)); len(got) != 2 || got[0] != "first question" || got[1] != "second question" {
		t.Fatalf("the thread's user messages: %q", got)
	}
}

func countAssistant(thread []chat.Message, text string) int {
	n := 0
	for _, msg := range thread {
		if msg.Role == chat.RoleAssistant && threadHas([]chat.Message{msg}, chat.RoleAssistant, text) {
			n++
		}
	}
	return n
}

func TestCursorSessionResumesOnCursorAgentWhenNotRefused(t *testing.T) {
	e := newGrokEnv(t, false)
	rec := store.Session{ID: "s-cur", Name: "c", Tool: agents.Grok, Mode: ModeChat, AgentCLI: agents.CursorBin,
		ProviderSession: "cursor-old", Status: StatusWaiting, StartedAt: time.Now(), StateAt: time.Now()}
	if err := e.m.store.SaveSession(rec); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Resume(rec.ID); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "Cursor Agent loading its conversation", func() bool {
		return strings.Contains(e.log("cursor.in"), `"session/load"`)
	})
	if !strings.Contains(e.log("cursor.in"), `"sessionId":"cursor-old"`) {
		t.Fatalf("Cursor Agent loaded another conversation:\n%s", e.log("cursor.in"))
	}
	if launches(e.log("grok.argv"), "agent") != 0 {
		t.Fatalf("Grok Build was launched: %q", e.log("grok.argv"))
	}
	if got := e.stored(t, rec.ID).AgentCLI; got != agents.CursorBin {
		t.Fatalf("stored CLI %q", got)
	}
}

func TestFreshChatADayAfterTheRefusalStartsOnGrokBuild(t *testing.T) {
	e := newGrokEnv(t, false)
	if err := e.access.RecordRefusal(); err != nil {
		t.Fatal(err)
	}
	e.clk.Advance(grokaccess.RetryAfter)
	row := e.chat(t, "grok-4.7", "hello")
	if row.AgentCLI != "" || row.Model != "grok-4.7" {
		t.Fatalf("not on Grok Build with its model: %+v", row.Session)
	}
	waitUntil(t, "Grok Build's answer", func() bool { return threadHas(e.m.Thread(row.ID), chat.RoleAssistant, "pong") })
	if launches(e.log("grok.argv"), "agent --model grok-4.7 stdio") != 1 {
		t.Fatalf("Grok Build did not get its model on the command line: %q", e.log("grok.argv"))
	}
	if strings.Contains(e.log("grok.in"), "session/set_model") || launches(e.log("cursor.argv"), "acp") != 0 {
		t.Fatalf("Grok Build was sent set_model, or Cursor Agent ran:\n%s\n%s", e.log("grok.in"), e.log("cursor.argv"))
	}
}

func TestCursorAgentRunsItsDefaultForAModelItDoesNotList(t *testing.T) {
	e := newGrokEnv(t, false)
	if err := e.access.RecordRefusal(); err != nil {
		t.Fatal(err)
	}
	row := e.chat(t, "grok-4.7", "hello")
	if row.AgentCLI != agents.CursorBin || row.Model != "" {
		t.Fatalf("want Cursor Agent on its default model: %+v", row.Session)
	}
	if want := "Cursor Agent has no grok-4.7, so it uses its default model."; e.stored(t, row.ID).Activity != want {
		t.Fatalf("activity %q", e.stored(t, row.ID).Activity)
	}
	waitUntil(t, "Cursor Agent's answer", func() bool { return threadHas(e.m.Thread(row.ID), chat.RoleAssistant, "pong") })
	if strings.Contains(e.log("cursor.in"), "session/set_model") {
		t.Fatalf("Cursor Agent was asked for a model it does not have:\n%s", e.log("cursor.in"))
	}
}

func TestRefusalWithoutADistinctCursorAgentStaysOnGrokBuild(t *testing.T) {
	e := newGrokEnv(t, true)
	e.refuse(t, "grok")
	row := e.chat(t, "", "hello")
	waitUntil(t, "the refusal recorded", e.access.Refused)
	waitUntil(t, "the refusal in the thread", func() bool {
		return threadHas(e.m.Thread(row.ID), chat.RoleSystem, "isn't available for this account")
	})
	stillAfter(t, "the session was relaunched", func() bool {
		return launches(e.log("grok.argv"), "agent") == 1 && e.stored(t, row.ID).AgentCLI == ""
	})
	if hasEvent(t, e.m, row.ID, "grok_fallback") {
		t.Fatal("a grok_fallback event without a fallback")
	}
}

func TestRefusedTerminalSessionRestartsOnCursorAgent(t *testing.T) {
	e := newGrokEnv(t, false)
	e.refuse(t, "grok")
	row, err := e.m.Create(CreateRequest{NoRepo: true, Tool: agents.Grok, Mode: ModeTerminal, Name: "term", Prompt: "do it"})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "Cursor Agent started with the prompt", func() bool {
		return launches(e.log("cursor.argv"), "do it") == 1
	})
	waitUntil(t, "the record on Cursor Agent", func() bool { return e.stored(t, row.ID).AgentCLI == agents.CursorBin })
	if !e.access.Refused() || !hasEvent(t, e.m, row.ID, "grok_fallback") {
		t.Fatal("the refusal or the grok_fallback event is missing")
	}
	if launches(e.log("grok.argv"), "--model") != 0 || launches(e.log("grok.argv"), "agent") != 0 {
		t.Fatalf("unexpected Grok Build launches: %q", e.log("grok.argv"))
	}
}

func TestCursorAgentRefusingTooDoesNotLoop(t *testing.T) {
	e := newGrokEnv(t, false)
	e.refuse(t, "grok")
	e.refuse(t, "cursor")
	row := e.chat(t, "", "hello")
	waitUntil(t, "the message sent to Cursor Agent", func() bool { return strings.Contains(e.log("cursor.in"), `"session/prompt"`) })
	stillAfter(t, "the session was moved again", func() bool {
		return launches(e.log("cursor.argv"), "acp") == 1 && launches(e.log("grok.argv"), "agent") == 1 &&
			strings.Count(e.log("cursor.in"), `"session/prompt"`) == 1
	})
	if got := e.stored(t, row.ID).AgentCLI; got != agents.CursorBin {
		t.Fatalf("stored CLI %q", got)
	}
}

func TestWithoutGrokAccessARefusalChangesNothing(t *testing.T) {
	e := newGrokEnv(t, false)
	e.m.GrokAccess = nil
	e.refuse(t, "grok")
	row := e.chat(t, "", "hello")
	waitUntil(t, "the refusal in the thread", func() bool {
		return threadHas(e.m.Thread(row.ID), chat.RoleSystem, "isn't available for this account")
	})
	stillAfter(t, "Cursor Agent was started", func() bool { return e.log("cursor.argv") == "" })
	if e.access.Refused() || e.stored(t, row.ID).AgentCLI != "" {
		t.Fatal("the refusal changed something")
	}
}

func TestHandoffSummaryRunsOnCursorAgentWhileRefused(t *testing.T) {
	e := newGrokEnv(t, false)
	if err := e.access.RecordRefusal(); err != nil {
		t.Fatal(err)
	}
	rec := store.Session{ID: "s-sum", Tool: agents.Grok, Mode: ModeChat, Prompt: "build it"}
	chat.SaveHistory(chatHistoryPath(rec.ID), []chat.Message{{ID: "u1", Role: chat.RoleUser, Parts: []chat.Part{{Type: chat.PartText, Text: "build it"}}}}, chat.Totals{})
	if got := e.m.handoffSummary(configOrEmpty(e.m.store), rec); got != "SUMMARY from cursor" {
		t.Fatalf("summary %q", got)
	}
	if launches(e.log("cursor.argv"), "-p ") != 1 || launches(e.log("grok.argv"), "-p ") != 0 {
		t.Fatalf("the summary did not run on Cursor Agent alone: grok %q, cursor %q", e.log("grok.argv"), e.log("cursor.argv"))
	}
}

func TestHandoverPrompt(t *testing.T) {
	msg := func(role, text string) chat.Message {
		return chat.Message{Role: role, Parts: []chat.Part{{Type: chat.PartText, Text: text}}}
	}
	if got := handoverPrompt([]chat.Message{msg(chat.RoleUser, "hi")}, "hi"); got != "hi" {
		t.Fatalf("a first message is sent as it is: %q", got)
	}
	got := handoverPrompt([]chat.Message{msg(chat.RoleUser, "a"), msg(chat.RoleAssistant, "b"), msg(chat.RoleUser, "c"), msg(chat.RoleSystem, "refused")}, "c")
	want := "You are taking over this conversation from Grok Build, which is not available for this account. " +
		"Here is the conversation so far:\n\nUser: a\n\nAgent: b\n\nThe user's latest message follows.\n\nc"
	if got != want {
		t.Fatalf("got %q", got)
	}
}

// A refusal that arrives before Create has registered its session is held, and Create acts on it.
func TestCreateHandsOverARefusalThatCameBeforeItRegistered(t *testing.T) {
	e := newGrokEnv(t, false)
	e.m.onPromptError("s-early", "Invalid params: Permission Denied: Grok Build isn't available for this account yet.", "hello")
	e.m.onPromptError("s-other", "Rate limited", "hello")
	if _, ok := e.m.takeEarlyRefusal("s-other"); ok {
		t.Fatal("a message refused for another reason was held")
	}
	row, err := e.m.Create(CreateRequest{ID: "s-early", NoRepo: true, Tool: agents.Grok, Mode: ModeChat, Name: "early", Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "the held refusal handed over", func() bool { return strings.Contains(e.log("cursor.in"), `"text":"hello"`) })
	waitUntil(t, "the record on Cursor Agent", func() bool { return e.stored(t, row.ID).AgentCLI == agents.CursorBin })
	if _, ok := e.m.takeEarlyRefusal("s-early"); ok {
		t.Fatal("the held refusal was not taken")
	}
}

// While Grok Build refuses the account, a model only Cursor Agent lists is routed to the grok tool.
func TestCursorModelsRouteToGrokWhileRefused(t *testing.T) {
	e := newGrokEnv(t, false)
	cfg := configOrEmpty(e.m.store)
	if e.m.agentPaths(cfg).Cursor || agents.OwnerOf(e.m.agentPaths(cfg), "composer-2.5") != "" {
		t.Fatal("Cursor's models are routed before any refusal")
	}
	if err := e.access.RecordRefusal(); err != nil {
		t.Fatal(err)
	}
	pre, err := e.m.Preflight(CreateRequest{NoRepo: true, Model: "composer-2.5"})
	if err != nil {
		t.Fatal(err)
	}
	if pre.Tool != agents.Grok || pre.Model != "composer-2.5" {
		t.Fatalf("routed to %q with model %q", pre.Tool, pre.Model)
	}
}
