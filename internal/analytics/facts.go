package analytics

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nickreck/aimessage/internal/store"
)

// richLine is the part of a Claude Code transcript line that feeds the fact
// table. Only numbers, names and lengths are kept; what a prompt, reply, file
// or command says is never stored.
type richLine struct {
	Type               string          `json:"type"`
	Subtype            string          `json:"subtype"`
	Timestamp          string          `json:"timestamp"`
	CWD                string          `json:"cwd"`
	GitBranch          string          `json:"gitBranch"`
	SessionID          string          `json:"sessionId"`
	IsSidechain        bool            `json:"isSidechain"`
	Entrypoint         string          `json:"entrypoint"`
	Effort             json.RawMessage `json:"effort"`
	PermissionMode     string          `json:"permissionMode"`
	DurationMs         int64           `json:"durationMs"`
	ThinkingDurationMs int64           `json:"thinkingDurationMs"`
	IsAPIError         bool            `json:"isApiErrorMessage"`
	ToolDenialKind     string          `json:"toolDenialKind"`
	Message            struct {
		ID      string          `json:"id"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
		Usage   struct {
			Input       int64  `json:"input_tokens"`
			Output      int64  `json:"output_tokens"`
			CacheRead   int64  `json:"cache_read_input_tokens"`
			CacheCreate int64  `json:"cache_creation_input_tokens"`
			Tier        string `json:"service_tier"`
			Creation    struct {
				Hour int64 `json:"ephemeral_1h_input_tokens"`
			} `json:"cache_creation"`
			Details struct {
				Thinking int64 `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
			Server struct {
				Search int64 `json:"web_search_requests"`
				Fetch  int64 `json:"web_fetch_requests"`
			} `json:"server_tool_use"`
		} `json:"usage"`
	} `json:"message"`
}

// block is one content block of a message.
type block struct {
	Type      string          `json:"type"`
	Name      string          `json:"name"`
	ID        string          `json:"id"`
	ToolUseID string          `json:"tool_use_id"`
	IsError   bool            `json:"is_error"`
	Text      string          `json:"text"`
	Input     json.RawMessage `json:"input"`
}

type factKey struct {
	bucket               int64
	session, model, kind string
	effort               string
	sub                  bool
}

// factAcc collects the fact rows of one parse.
type factAcc struct {
	rows     map[factKey]*store.Fact
	tools    map[string]string // tool_use id -> tool name
	perm     map[string]string // session -> permission mode
	lastMsg  string            // message whose usage was already counted
	repo     string
	branch   string
	entry    string
	tier     string
	prevSess string
}

func newFactAcc(lastMsg string) *factAcc {
	return &factAcc{rows: map[factKey]*store.Fact{}, tools: map[string]string{}, perm: map[string]string{}, lastMsg: lastMsg}
}

func (a *factAcc) row(k factKey, repo, branch string) *store.Fact {
	r := a.rows[k]
	if r == nil {
		r = &store.Fact{Bucket: k.bucket, SessionID: k.session, Model: k.model, Kind: k.kind, Effort: k.effort,
			Sub: k.sub, Source: "claude", Tool: "claude"}
		a.rows[k] = r
	}
	r.Repo = repo
	if branch != "" {
		r.Branch = branch
	}
	return r
}

func (a *factAcc) out() []store.Fact {
	out := make([]store.Fact, 0, len(a.rows))
	for _, r := range a.rows {
		if m := a.perm[r.SessionID]; m != "" {
			r.PermMode = m
		}
		out = append(out, *r)
	}
	return out
}

// effortOf reads a string effort and ignores any other shape.
func effortOf(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return ""
}

func lineCount(s string) int64 {
	if s == "" {
		return 0
	}
	return int64(strings.Count(s, "\n")) + 1
}

// promptChars is the length of what the person typed, from a string or text
// blocks.
func promptChars(content json.RawMessage) int64 {
	c := bytes.TrimSpace(content)
	if len(c) == 0 {
		return 0
	}
	if c[0] == '"' {
		var s string
		if json.Unmarshal(c, &s) == nil {
			return int64(utf8.RuneCountInString(s))
		}
		return 0
	}
	var blocks []block
	if json.Unmarshal(c, &blocks) != nil {
		return 0
	}
	var n int64
	for _, b := range blocks {
		if b.Type == "text" {
			n += int64(utf8.RuneCountInString(b.Text))
		}
	}
	return n
}

// add folds one transcript line into the accumulator. repo is already
// resolved; human says whether the line is something the person typed.
func (a *factAcc) add(l *richLine, repo string, human bool) {
	ts, err := time.Parse(time.RFC3339Nano, l.Timestamp)
	if err != nil {
		return
	}
	session := "claude:" + l.SessionID
	bucket := ts.Unix() / 60
	if l.PermissionMode != "" {
		a.perm[session] = l.PermissionMode
	}
	base := func(model, effort string, sub bool) *store.Fact {
		r := a.row(factKey{bucket: bucket, session: session, model: model, effort: effort, sub: sub}, repo, l.GitBranch)
		if l.Entrypoint != "" {
			r.Entry = l.Entrypoint
		}
		return r
	}
	switch l.Type {
	case "system":
		switch l.Subtype {
		case "turn_duration":
			r := base("", "", false)
			r.Turns++
			r.TurnMS += l.DurationMs
		case "compact_boundary":
			base("", "", false).Compactions++
		case "api_error":
			base("", "", false).APIErrors++
		}
	case "user":
		if human {
			r := base("", "", false)
			r.Prompts++
			r.PromptChars += promptChars(l.Message.Content)
			return
		}
		// A tool result: errors and refusals belong to the tool that was run.
		var blocks []block
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			return
		}
		for _, b := range blocks {
			if b.Type != "tool_result" {
				continue
			}
			name := a.tools[b.ToolUseID]
			if name == "" {
				name = "unknown"
			}
			r := a.row(factKey{bucket: bucket, session: session, kind: name, sub: l.IsSidechain}, repo, l.GitBranch)
			if l.ToolDenialKind != "" {
				r.ToolDenied++
			} else if b.IsError {
				r.ToolErrors++
			}
		}
	case "assistant":
		if l.IsAPIError || l.Message.Model == "<synthetic>" {
			base("", "", l.IsSidechain).APIErrors++
			return
		}
		effort := effortOf(l.Effort)
		model := l.Message.Model
		r := base(model, effort, l.IsSidechain)
		if l.Message.Usage.Tier != "" {
			r.Tier = l.Message.Usage.Tier
		}
		// Each content block is its own line and repeats the message's usage,
		// so a message's numbers are counted on its first line only.
		if id := l.Message.ID; id == "" || id != a.lastMsg {
			a.lastMsg = id
			u := l.Message.Usage
			r.Messages++
			r.InputTokens += u.Input
			r.OutputTokens += u.Output
			r.CacheReadTokens += u.CacheRead
			r.CacheWriteTok += u.CacheCreate
			r.CacheWrite1hTok += u.Creation.Hour
			r.ThinkingTokens += u.Details.Thinking
			r.WebSearches += u.Server.Search
			r.WebFetches += u.Server.Fetch
		}
		r.ThinkingMS += l.ThinkingDurationMs
		var blocks []block
		if json.Unmarshal(l.Message.Content, &blocks) != nil {
			return
		}
		for _, b := range blocks {
			if b.Type != "tool_use" {
				continue
			}
			a.tools[b.ID] = b.Name
			t := a.row(factKey{bucket: bucket, session: session, model: model, kind: b.Name, effort: effort, sub: l.IsSidechain}, repo, l.GitBranch)
			t.ToolCalls++
			added, removed := editSize(b.Name, b.Input)
			t.LinesAdded += added
			t.LinesRemoved += removed
		}
	}
}

// editSize estimates the lines a file-editing tool call wrote and replaced
// from its input. It reads only the line counts.
func editSize(tool string, input json.RawMessage) (int64, int64) {
	switch tool {
	case "Edit", "MultiEdit", "Write":
	default:
		return 0, 0
	}
	var in struct {
		Content string `json:"content"`
		Old     string `json:"old_string"`
		New     string `json:"new_string"`
		Edits   []struct {
			Old string `json:"old_string"`
			New string `json:"new_string"`
		} `json:"edits"`
	}
	if json.Unmarshal(input, &in) != nil {
		return 0, 0
	}
	added, removed := lineCount(in.Content)+lineCount(in.New), lineCount(in.Old)
	for _, e := range in.Edits {
		added += lineCount(e.New)
		removed += lineCount(e.Old)
	}
	return added, removed
}

// costState is Claude Code's own running tally for a session: tokens and cost
// per model since the process started.
type costState struct {
	SessionID  string `json:"sessionId"`
	StartTime  int64  `json:"startTime"`
	ModelUsage map[string]struct {
		Input     int64   `json:"inputTokens"`
		Output    int64   `json:"outputTokens"`
		CacheRead int64   `json:"cacheReadInputTokens"`
		Cache5m   int64   `json:"cacheCreationEphemeral5mInputTokens"`
		Cache1h   int64   `json:"cacheCreationEphemeral1hInputTokens"`
		CostUSD   float64 `json:"costUSD"`
	} `json:"modelUsage"`
}

func (c costState) snapshots() []store.CostSnapshot {
	var out []store.CostSnapshot
	for model, u := range c.ModelUsage {
		if c.SessionID == "" || u.CostUSD <= 0 {
			continue
		}
		out = append(out, store.CostSnapshot{SessionID: "claude:" + c.SessionID, StartTime: c.StartTime, Model: model,
			Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, Cache5m: u.Cache5m, Cache1h: u.Cache1h, CostUSD: u.CostUSD})
	}
	return out
}
