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
	// PartImage and PartFile are something the user attached to a message.
	PartImage = "image"
	PartFile  = "file"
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
	// Finished is set on a command started in the background once the agent has been told
	// it ended, which is later than its tool call's own result.
	Finished bool `json:"finished,omitempty"`
	// Image and file parts: what it was called, where the daemon keeps it and what it is.
	Name string `json:"name,omitempty"`
	Path string `json:"path,omitempty"`
	Mime string `json:"mime,omitempty"`
}

// Message is one bubble in the thread.
type Message struct {
	ID    string `json:"id"`
	Role  string `json:"role"`
	Parts []Part `json:"parts"`
	// Streaming is true while the agent is still writing this message.
	Streaming bool `json:"streaming,omitempty"`
	// Delivered is set on a user message once the agent has started answering it.
	Delivered bool `json:"delivered,omitempty"`
	// Source says who a user-role message came from when it was not typed by the owner:
	// "manager", "worker", "reviewer" or "system". Empty means the owner.
	Source string    `json:"source,omitempty"`
	At     time.Time `json:"at"`
}

// Message sources besides the owner.
const (
	SourceOwner    = "owner"
	SourceManager  = "manager"
	SourceWorker   = "worker"
	SourceReviewer = "reviewer"
	SourceSystem   = "system"
)

// Permission is a tool call waiting for the user to allow or deny it. When the
// agent is asking the user something (Claude's AskUserQuestion), Questions holds
// what it asks and the reply is a set of answers instead of a yes or no.
type Permission struct {
	ID        string     `json:"id"`
	Tool      string     `json:"tool"`
	Summary   string     `json:"summary,omitempty"`
	Input     string     `json:"input,omitempty"`
	Questions []Question `json:"questions,omitempty"`
}

// Question is one thing an agent asks the user, with options to pick from.
type Question struct {
	Question    string   `json:"question"`
	Header      string   `json:"header,omitempty"`
	Options     []Option `json:"options"`
	MultiSelect bool     `json:"multi_select,omitempty"`
}

// Option is one choice of a Question.
type Option struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

// Usage counts tokens by kind.
type Usage struct {
	Input       int64 `json:"input,omitempty"`
	Output      int64 `json:"output,omitempty"`
	CacheRead   int64 `json:"cache_read,omitempty"`
	CacheCreate int64 `json:"cache_create,omitempty"`
}

// Total is every token counted, whatever its kind.
func (u Usage) Total() int64 { return u.Input + u.Output + u.CacheRead + u.CacheCreate }

func (u Usage) plus(o Usage) Usage {
	return Usage{u.Input + o.Input, u.Output + o.Output, u.CacheRead + o.CacheRead, u.CacheCreate + o.CacheCreate}
}

// Totals is what a conversation has used so far, all of it, including what an
// earlier run of the agent used before a restart.
type Totals struct {
	CostUSD float64 `json:"cost_usd,omitempty"`
	Usage   Usage   `json:"usage"`
	// Context is how many tokens the latest request carried, and ContextWindow how many
	// the model can take: how full the conversation is.
	Context       int64 `json:"context,omitempty"`
	ContextWindow int64 `json:"context_window,omitempty"`
}

// Command is a slash command an agent offers. Name has no leading slash; Hint says what
// argument it takes, when the agent says.
type Command struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Hint        string `json:"hint,omitempty"`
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
	EventInfo       = "info"       // the agent told us its model or permission mode
	EventCommands   = "commands"   // the agent's slash commands: this list replaces the one before
	EventTotals     = "totals"     // cost and tokens so far, sent while a turn runs
	EventProgress   = "progress"   // how far the agent is through its own task list
)

// Event is one change to a conversation.
type Event struct {
	// Seq numbers events in order, so a client can tell it missed one.
	Seq int `json:"seq"`
	// Epoch names the conversation process these events belong to; a restarted agent has a new one.
	Epoch   string   `json:"epoch"`
	Type    string   `json:"type"`
	Message *Message `json:"message,omitempty"`
	Status  string   `json:"status,omitempty"`
	Result  *Result  `json:"result,omitempty"`
	// Totals comes with the status change that ends a turn, and with EventTotals while one runs.
	Totals *Totals `json:"totals,omitempty"`
	// Model and PermissionMode come with an info event.
	Model          string      `json:"model,omitempty"`
	PermissionMode string      `json:"permission_mode,omitempty"`
	Permission     *Permission `json:"permission,omitempty"`
	// Commands comes with an EventCommands event and is the whole list, so a client replaces
	// what it had; an event without any means the agent offers none.
	Commands []Command `json:"commands,omitempty"`
	// Progress comes with an EventProgress event; an event without it means the agent's task
	// list is now empty.
	Progress *Progress `json:"progress,omitempty"`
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
	CostUSD       float64 `json:"cost_usd,omitempty"`
	Usage         Usage   `json:"usage"`
	Context       int64   `json:"context,omitempty"`
	ContextWindow int64   `json:"context_window,omitempty"`
	// PermissionMode is how the agent decides whether to ask before a tool runs.
	PermissionMode string `json:"permission_mode,omitempty"`
	// Commands are the slash commands the agent offers, as it last told us.
	Commands []Command `json:"commands,omitempty"`
	// HasOlder is set on a windowed snapshot (see Windowed) when messages came before the first one.
	HasOlder bool `json:"has_older,omitempty"`
	// Active holds messages before a windowed snapshot's first one that a client still needs
	// for what is running: an unfinished tool call or a background command (see NeedsActivity).
	Active []Message `json:"active,omitempty"`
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
