// Package hooks is the command agents invoke to report state and memory events.
package hooks

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/memory"
	"github.com/nickreck/aimessage/internal/paths"
	"github.com/nickreck/aimessage/internal/usage"
)

// State events the session daemon understands.
const (
	Working  = "working"
	Waiting  = "waiting"
	Approval = "approval"
)

// CaptureEnv marks agent runs started by aimessage itself (memory capture);
// their hooks must not run, or capture would recurse.
const CaptureEnv = "AIMESSAGE_CAPTURE"

// In-flight events: a tool or subagent starting or ending. They report the
// work the daemon counts, so a session stays working while it runs even after
// a waiting hook arrives.
const (
	toolStart     = "tool-start"
	toolEnd       = "tool-end"
	subagentStart = "subagent-start"
	subagentStop  = "subagent-stop"
)

// Inflight kinds sent in the state body. The daemon reads these exact strings.
const (
	inflightToolStart     = "tool+"
	inflightToolEnd       = "tool-"
	inflightSubagentStart = "subagent+"
	inflightSubagentEnd   = "subagent-"
	inflightTurnEnd       = "turn-end"
)

// Run handles `aimessage hook ...`. It fails open: a missing daemon exits 0.
// State events need AIMESSAGE_SESSION; memory events run for any agent.
func Run(args []string, stdin io.Reader) error {
	if len(args) == 0 {
		return fmt.Errorf("hook needs an event")
	}
	if os.Getenv(CaptureEnv) != "" {
		return nil
	}
	event := args[0]
	session := os.Getenv("AIMESSAGE_SESSION")
	body, _ := io.ReadAll(io.LimitReader(stdin, 1<<20))
	var payload struct {
		SessionID string `json:"session_id"`
		Cwd       string `json:"cwd"`
	}
	_ = json.Unmarshal(body, &payload)
	key := session
	if key == "" {
		key = payload.SessionID
	}
	if event == Approval && !asksPermission(body) {
		// Claude also sends Notification when it has been idle for a while.
		event = Waiting
	}
	if key != "" && !counts(event) && recently(key, event) {
		return nil
	}
	switch event {
	case Working, Waiting, Approval:
		postState(session, event, "", false)
	case "prompt":
		postState(session, Working, "", true)
		printMemory(event, session, payload.SessionID, payload.Cwd, body)
	case toolStart:
		postState(session, Working, inflightToolStart, false)
	case toolEnd:
		postState(session, Working, inflightToolEnd, false)
	case subagentStart:
		postState(session, Working, inflightSubagentStart, false)
	case subagentStop:
		// No state of its own: the turn is still the main agent's to end.
		postState(session, "", inflightSubagentEnd, false)
	case "stop":
		// A block means the agent keeps going, so it is not waiting yet.
		if !printMemory(event, session, payload.SessionID, payload.Cwd, body) {
			postState(session, Waiting, inflightTurnEnd, false)
		}
		runTokens("claude_code", event, session, body)
	case "session-end":
		runTokens("claude_code", event, session, body)
	case "cursor-stop", "cursor-response":
		runTokens("cursor", event, session, body)

	case "context", "capture", "session-start", "memory-context", "memory-prompt", "memory-stop", "memory-capture":
		printMemory(event, session, payload.SessionID, payload.Cwd, body)
	}
	return nil
}

// postState reports a state change and/or an in-flight change. An empty state
// or inflight is left out of the body. prompted marks the user having just sent
// a prompt.
func postState(session, state, inflight string, prompted bool) {
	if session == "" {
		return
	}
	body := map[string]any{}
	if state != "" {
		body["state"] = state
	}
	if inflight != "" {
		body["inflight"] = inflight
	}
	if prompted {
		body["prompted"] = true
	}
	_ = client.DoWithin(3*time.Second, http.MethodPost, "/v1/sessions/"+session+"/state", body, nil)
}

// counts reports whether an event moves the daemon's in-flight counters. Those
// are never deduped: two quick tool starts are two tools, and a dropped start
// would leave its end to drive the count negative. Grok's double delivery
// counts twice on both sides, so the totals still balance.
func counts(event string) bool {
	switch event {
	case toolStart, toolEnd, subagentStart, subagentStop:
		return true
	}
	return false
}

// printMemory runs a memory hook through the daemon, or directly against the
// database when the daemon is not running, and prints what the agent should
// see. It reports whether the hook blocked the agent from stopping.
func printMemory(event, session, payloadSession, payloadCwd string, body []byte) bool {
	cwd := payloadCwd
	if cwd == "" {
		cwd = os.Getenv("PWD")
	}
	if session == "" {
		session = payloadSession
	}
	req := map[string]any{"event": event, "session_id": session, "stdin": string(body), "cwd": cwd}
	var resp struct {
		Text  string `json:"text"`
		Block bool   `json:"block"`
	}
	err := client.DoWithin(3*time.Second, http.MethodPost, "/v1/hooks/"+event, req, &resp)
	var statusErr *client.StatusError
	if err != nil && !errors.As(err, &statusErr) {
		resp.Text, resp.Block = directMemory(event, req)
	}
	if resp.Block {
		fmt.Printf("{\"decision\":\"block\",\"reason\":%q}\n", resp.Text)
		return true
	}
	if resp.Text != "" {
		fmt.Fprintln(os.Stdout, recallOutput(resp.Text, body))
	}
	return false
}

// recallOutput is what a recall hook prints. Claude Code accepts JSON with a
// systemMessage, which it shows the user, so there the recall is announced on
// screen as well as given to the agent. Other agents get the plain text.
func recallOutput(text string, body []byte) string {
	var p struct {
		Name string `json:"hook_event_name"`
	}
	_ = json.Unmarshal(body, &p)
	if (p.Name != "UserPromptSubmit" && p.Name != "SessionStart") || strings.HasPrefix(text, "{") {
		return text
	}
	out, err := json.Marshal(map[string]any{
		"systemMessage":      memory.Summary(text),
		"hookSpecificOutput": map[string]any{"hookEventName": p.Name, "additionalContext": text},
	})
	if err != nil {
		return text
	}
	return string(out)
}

// directMemory opens the memory database in-process. Writes are queued for
// the daemon to apply later.
func directMemory(event string, req map[string]any) (string, bool) {
	svc, err := memory.Open(paths.MemoryDB())
	if err != nil {
		return "", false
	}
	defer svc.Close()
	text, block, _ := svc.Hook(event, req)
	return text, block
}

func asksPermission(stdin []byte) bool {
	var body struct {
		Message          string `json:"message"`
		NotificationType string `json:"notification_type"`
	}
	if json.Unmarshal(stdin, &body) != nil {
		return true
	}
	text := strings.ToLower(body.Message + " " + body.NotificationType)
	if strings.TrimSpace(text) == "" {
		return true
	}
	return strings.Contains(text, "permission") || strings.Contains(text, "approv")
}

const dedupeWindow = 300 * time.Millisecond

// recently reports whether the same event already ran for this session in the
// last 300ms. Grok loads both its own hook file and ~/.claude/settings.json,
// so one transition can arrive twice. Exclusive create makes the check atomic
// across the two processes.
func recently(session, event string) bool {
	dir := filepath.Join(paths.StateDir(), "hook-dedupe")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false
	}
	path := filepath.Join(dir, filepath.Base(session)+"-"+event)
	for attempt := 0; attempt < 2; attempt++ {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			_ = f.Close()
			return false
		}
		st, statErr := os.Stat(path)
		if statErr == nil && time.Since(st.ModTime()) < dedupeWindow {
			return true
		}
		_ = os.Remove(path)
	}
	return true
}

// ClaudeSettings is the per-session settings file passed with --settings.
func ClaudeSettings(exe string) map[string]any {
	cmd := func(event string) string {
		return fmt.Sprintf("%q hook %s", exe, event)
	}
	hook := func(event string) []any {
		return []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": cmd(event)}}}}
	}
	settings := map[string]any{"hooks": map[string]any{
		"UserPromptSubmit": hook("prompt"),
		"PreToolUse":       hook(toolStart),
		"PostToolUse":      hook(toolEnd),
		// A tool that fails still ends; without this its count would stick.
		"PostToolUseFailure": hook(toolEnd),
		"SubagentStart":      hook(subagentStart),
		"SubagentStop":       hook(subagentStop),
		"Stop":               hook("stop"),
		"SessionEnd":         hook("session-end"),
		"Notification":       hook(Approval),
	}}
	// Claude only tells its status line command how much of the 5 hour and
	// weekly limits is used, so every session carries aimessage's, unless the
	// user has a status line of their own (there is one slot). This is here and
	// not only in the global wiring because a preview build never wires global
	// config.
	if !userHasOwnStatusLine() {
		settings["statusLine"] = map[string]any{"type": "command", "command": fmt.Sprintf("%q statusline", exe)}
	}
	return settings
}

// userHasOwnStatusLine reports whether ~/.claude/settings.json sets a status
// line that is not aimessage's.
func userHasOwnStatusLine() bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(home, ".claude", "settings.json"))
	if err != nil {
		return false
	}
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil {
		return false
	}
	cur, ok := root["statusLine"]
	if !ok || cur == nil {
		return false
	}
	if m, ok := cur.(map[string]any); ok {
		if c, _ := m["command"].(string); memory.OurStatusLine(c) {
			return false
		}
	}
	return true
}

// GrokFile is the global hook file. Handlers no-op without AIMESSAGE_SESSION.
func GrokFile(exe string) map[string]any {
	return ClaudeSettings(exe)
}

// Statusline handles `aimessage statusline`, which Claude Code runs to draw its
// status line. It forwards the rate limits Claude reports to the daemon and
// prints a short "5h 58% left · week 40% left · $1.23" line (the cost is the
// session's, and is left out outside an aimessage session). It fails open like the hooks.
func Statusline(stdin io.Reader, out io.Writer) {
	if os.Getenv(CaptureEnv) != "" {
		return
	}
	body, _ := io.ReadAll(io.LimitReader(stdin, 1<<20))
	_ = client.DoWithin(3*time.Second, http.MethodPost, "/v1/limits", json.RawMessage(body), nil)
	line := StatuslineText(body)
	if c := costSegment(); c != "" {
		if line != "" {
			line += " · "
		}
		line += c
	}
	fmt.Fprintln(out, line)
}

// StatuslineText is the status line for Claude's statusline JSON.
func StatuslineText(body []byte) string {
	lim := usage.ParseClaudeLimits(body, time.Now())
	var parts []string
	for _, w := range []struct{ id, label string }{{"claude/5h", "5h"}, {"claude/week", "week"}} {
		if l, ok := lim[w.id]; ok {
			parts = append(parts, fmt.Sprintf("%s %.0f%% left", w.label, max(0, 100-l.UsedPercent)))
		}
	}
	return strings.Join(parts, " · ")
}
