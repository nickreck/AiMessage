// Package chat runs an agent as a conversation instead of a terminal.
//
// The agent is started in its structured mode (for Claude, `-p` with
// stream-json on both ends) and everything it prints is turned into one
// agent-independent model: a list of messages made of parts, a working or idle
// status, and permission requests waiting for an answer. A client draws that
// model however it likes, so every agent looks the same.
package chat

import (
	"encoding/json"
	"sort"
	"strings"
	"time"
)

// Roles of a message.
const (
	RoleUser      = "user"
	RoleAssistant = "assistant"
	// RoleSystem is for notices that belong in the thread but come from neither side.
	RoleSystem = "system"
)

// Kinds of a part.
const (
	PartText     = "text"
	PartThinking = "thinking"
	PartTool     = "tool"
)

// Status of the conversation.
const (
	StatusIdle    = "idle"
	StatusWorking = "working"
)

// Limits keep one huge tool result from filling the wire or the disk.
const (
	maxResultBytes = 4 << 10
	maxInputBytes  = 2 << 10
)

// Part is one block of a message.
type Part struct {
	Type string `json:"type"`
	// Text is the words of a text or thinking part.
	Text string `json:"text,omitempty"`
	// Tool parts: the call, what it was given, and what came back.
	ToolID  string `json:"tool_id,omitempty"`
	Tool    string `json:"tool,omitempty"`
	Summary string `json:"summary,omitempty"`
	Input   string `json:"input,omitempty"`
	Result  string `json:"result,omitempty"`
	// Done is set when the tool's result has arrived.
	Done    bool `json:"done,omitempty"`
	IsError bool `json:"is_error,omitempty"`
}

// Message is one bubble in the thread.
type Message struct {
	ID    string `json:"id"`
	Role  string `json:"role"`
	Parts []Part `json:"parts"`
	// Streaming is true while the agent is still writing this message.
	Streaming bool `json:"streaming,omitempty"`
	// Delivered is set on a user message once the agent has started answering it.
	Delivered bool      `json:"delivered,omitempty"`
	At        time.Time `json:"at"`
}

// Permission is a tool call waiting for the user to allow or deny it.
type Permission struct {
	ID      string `json:"id"`
	Tool    string `json:"tool"`
	Summary string `json:"summary,omitempty"`
	Input   string `json:"input,omitempty"`
}

// Result is what a finished turn cost.
type Result struct {
	CostUSD    float64 `json:"cost_usd,omitempty"`
	DurationMS int64   `json:"duration_ms,omitempty"`
	IsError    bool    `json:"is_error,omitempty"`
}

// Event types sent to subscribers.
const (
	EventMessage    = "message"    // a message was added or changed: replace by ID
	EventStatus     = "status"     // working or idle
	EventPermission = "permission" // a tool call needs an answer
	EventResolved   = "resolved"   // that permission was answered or withdrawn
	EventExit       = "exit"       // the agent process ended
)

// Event is one change to a conversation.
type Event struct {
	// Seq numbers events in order, so a client can tell it missed one.
	Seq int `json:"seq"`
	// Epoch names the conversation process these events belong to; a restarted agent has a new one.
	Epoch      string      `json:"epoch"`
	Type       string      `json:"type"`
	Message    *Message    `json:"message,omitempty"`
	Status     string      `json:"status,omitempty"`
	Result     *Result     `json:"result,omitempty"`
	Permission *Permission `json:"permission,omitempty"`
	// ID names the permission an EventResolved is about.
	ID   string `json:"id,omitempty"`
	Code int    `json:"code,omitempty"`
}

// Snapshot is a whole conversation at one moment.
type Snapshot struct {
	// Seq is the sequence number of the last event this snapshot includes.
	Seq         int          `json:"seq"`
	Epoch       string       `json:"epoch"`
	Messages    []Message    `json:"messages"`
	Status      string       `json:"status"`
	Permissions []Permission `json:"permissions"`
	Model       string       `json:"model,omitempty"`
	Exited      bool         `json:"exited"`
	Code        int          `json:"code,omitempty"`
	// CostUSD adds up every finished turn.
	CostUSD float64 `json:"cost_usd,omitempty"`
}

func (m Message) clone() Message {
	m.Parts = append([]Part(nil), m.Parts...)
	return m
}

// summarize picks the one argument of a tool call worth showing on a single line.
func summarize(tool string, input json.RawMessage) string {
	var args map[string]any
	if json.Unmarshal(input, &args) != nil {
		return ""
	}
	keys := []string{"command", "file_path", "path", "pattern", "url", "query", "description", "prompt"}
	for _, k := range keys {
		if v, ok := args[k].(string); ok && strings.TrimSpace(v) != "" {
			return oneLine(v, 160)
		}
	}
	// Anything else: its first string value in key order, so the result is stable.
	names := make([]string, 0, len(args))
	for k := range args {
		names = append(names, k)
	}
	sort.Strings(names)
	for _, k := range names {
		if v, ok := args[k].(string); ok && strings.TrimSpace(v) != "" {
			return oneLine(v, 160)
		}
	}
	return ""
}

func oneLine(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

func clip(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	for cut > 0 && s[cut]&0xC0 == 0x80 { // do not end inside a multi-byte character
		cut--
	}
	return s[:cut] + "…"
}

// resultText flattens a tool_result's content, which is a string or a list of blocks.
func resultText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) != nil {
		return ""
	}
	var parts []string
	for _, b := range blocks {
		if b.Type == "text" && b.Text != "" {
			parts = append(parts, b.Text)
		}
	}
	return strings.Join(parts, "\n")
}
