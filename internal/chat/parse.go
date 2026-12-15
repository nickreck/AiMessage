package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// convo is the state built up from Claude's stream-json output. It does no
// locking and no I/O: feed it lines, get events back.
type convo struct {
	messages []Message
	byID     map[string]int
	status   string
	model    string
	cost     float64
	perms    []Permission
	// permInput keeps each request's full input to send back; the wire copy is clipped.
	permInput map[string]json.RawMessage
	// streaming is the message being written and the partial tool input of its blocks.
	streaming string
	partial   map[int]*strings.Builder
	// seen counts the blocks of each message already delivered as a complete assistant line.
	seen map[string]int
	n    int
	now  func() time.Time
}

func newConvo() *convo {
	return &convo{byID: map[string]int{}, permInput: map[string]json.RawMessage{}, seen: map[string]int{}, status: StatusIdle, partial: map[int]*strings.Builder{}, now: time.Now}
}

func (c *convo) snapshot() Snapshot {
	s := Snapshot{Status: c.status, Model: c.model, CostUSD: c.cost,
		Messages: make([]Message, len(c.messages)), Permissions: append([]Permission{}, c.perms...)}
	for i, m := range c.messages {
		s.Messages[i] = m.clone()
	}
	return s
}

// load restores saved history. Anything that was mid-write is finished.
func (c *convo) load(msgs []Message, cost float64) {
	for _, m := range msgs {
		m.Streaming = false
		c.put(m)
	}
	c.cost = cost
}

func (c *convo) put(m Message) {
	if i, ok := c.byID[m.ID]; ok {
		c.messages[i] = m
		return
	}
	c.byID[m.ID] = len(c.messages)
	c.messages = append(c.messages, m)
}

func (c *convo) msg(m Message) Event {
	c.put(m)
	cp := m.clone()
	return Event{Type: EventMessage, Message: &cp}
}

// userSent adds the user's own bubble; Claude does not echo it back.
func (c *convo) userSent(text string) Event {
	c.n++
	return c.msg(Message{ID: fmt.Sprintf("u-%d-%d", c.now().UnixNano(), c.n), Role: RoleUser,
		Parts: []Part{{Type: PartText, Text: text}}, At: c.now()})
}

func (c *convo) setStatus(s string, r *Result) []Event {
	if c.status == s && r == nil {
		return nil
	}
	c.status = s
	return []Event{{Type: EventStatus, Status: s, Result: r}}
}

// delivered marks the user's unacknowledged messages once the agent starts answering.
func (c *convo) delivered() []Event {
	var out []Event
	for i := len(c.messages) - 1; i >= 0; i-- {
		m := c.messages[i]
		if m.Role == RoleAssistant {
			break
		}
		if m.Role == RoleUser && !m.Delivered {
			c.messages[i].Delivered = true
			cp := c.messages[i].clone()
			out = append(out, Event{Type: EventMessage, Message: &cp})
		}
	}
	return out
}

type streamLine struct {
	Type    string          `json:"type"`
	Subtype string          `json:"subtype"`
	Status  string          `json:"status"`
	Model   string          `json:"model"`
	Event   json.RawMessage `json:"event"`
	Message json.RawMessage `json:"message"`
	// result
	IsError    bool    `json:"is_error"`
	Result     string  `json:"result"`
	CostUSD    float64 `json:"total_cost_usd"`
	DurationMS int64   `json:"duration_ms"`
	// control_request / control_cancel_request
	RequestID string `json:"request_id"`
	Request   struct {
		Subtype  string          `json:"subtype"`
		ToolName string          `json:"tool_name"`
		Input    json.RawMessage `json:"input"`
	} `json:"request"`
}

type apiMessage struct {
	ID      string     `json:"id"`
	Role    string     `json:"role"`
	Content []apiBlock `json:"content"`
}

type apiBlock struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	ToolUseID string          `json:"tool_use_id"`
	Content   json.RawMessage `json:"content"`
	IsError   bool            `json:"is_error"`
}

// apply folds one output line into the conversation. Lines it does not
// understand are ignored: the stream carries plenty that is not conversation.
func (c *convo) apply(line []byte) []Event {
	var l streamLine
	if json.Unmarshal(line, &l) != nil {
		return nil
	}
	switch l.Type {
	case "system":
		switch l.Subtype {
		case "init":
			if l.Model != "" {
				c.model = l.Model
			}
		case "status":
			if l.Status == "requesting" {
				return append(c.delivered(), c.setStatus(StatusWorking, nil)...)
			}
		}
	case "stream_event":
		return c.streamEvent(l.Event)
	case "assistant":
		return c.assistant(l.Message)
	case "user":
		return c.toolResults(l.Message)
	case "result":
		c.cost += l.CostUSD
		r := &Result{CostUSD: l.CostUSD, DurationMS: l.DurationMS, IsError: l.IsError}
		var out []Event
		if l.IsError && l.Result != "" {
			c.n++
			out = append(out, c.msg(Message{ID: fmt.Sprintf("e-%d", c.n), Role: RoleSystem,
				Parts: []Part{{Type: PartText, Text: l.Result}}, At: c.now()}))
		}
		c.streaming = ""
		return append(out, c.setStatus(StatusIdle, r)...)
	case "control_request":
		if l.Request.Subtype != "can_use_tool" {
			return nil
		}
		p := Permission{ID: l.RequestID, Tool: l.Request.ToolName,
			Summary: summarize(l.Request.ToolName, l.Request.Input), Input: clip(string(l.Request.Input), maxInputBytes)}
		c.perms = append(c.perms, p)
		c.permInput[l.RequestID] = append(json.RawMessage(nil), l.Request.Input...)
		return []Event{{Type: EventPermission, Permission: &p}}
	case "control_cancel_request":
		return c.resolve(l.RequestID)
	}
	return nil
}

// resolve drops a pending permission, whether it was answered or withdrawn.
func (c *convo) resolve(id string) []Event {
	for i, p := range c.perms {
		if p.ID == id {
			c.perms = append(c.perms[:i], c.perms[i+1:]...)
			delete(c.permInput, id)
			return []Event{{Type: EventResolved, ID: id}}
		}
	}
	return nil
}

func (c *convo) streamEvent(raw json.RawMessage) []Event {
	var e struct {
		Type    string     `json:"type"`
		Index   int        `json:"index"`
		Message apiMessage `json:"message"`
		Block   apiBlock   `json:"content_block"`
		Delta   struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Thinking    string `json:"thinking"`
			PartialJSON string `json:"partial_json"`
		} `json:"delta"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return nil
	}
	switch e.Type {
	case "message_start":
		if e.Message.ID == "" {
			return nil
		}
		c.streaming = e.Message.ID
		c.partial = map[int]*strings.Builder{}
		out := append(c.delivered(), c.setStatus(StatusWorking, nil)...)
		if i, ok := c.byID[e.Message.ID]; ok { // a message restarted: keep what it had
			m := c.messages[i]
			m.Streaming = true
			return append(out, c.msg(m))
		}
		return append(out, c.msg(Message{ID: e.Message.ID, Role: RoleAssistant, Streaming: true, At: c.now()}))
	case "content_block_start":
		m, ok := c.current()
		if !ok {
			return nil
		}
		part := Part{Type: PartText}
		switch e.Block.Type {
		case "thinking":
			part = Part{Type: PartThinking, Text: e.Block.Thinking}
		case "tool_use":
			part = Part{Type: PartTool, ToolID: e.Block.ID, Tool: e.Block.Name}
			if len(e.Block.Input) > 2 { // "{}" is the empty placeholder
				part.Summary, part.Input = summarize(e.Block.Name, e.Block.Input), clip(string(e.Block.Input), maxInputBytes)
			}
		case "text":
			part.Text = e.Block.Text
		}
		setPart(&m, e.Index, part)
		return []Event{c.msg(m)}
	case "content_block_delta":
		m, ok := c.current()
		if !ok || e.Index >= len(m.Parts) {
			return nil
		}
		p := &m.Parts[e.Index]
		switch e.Delta.Type {
		case "text_delta":
			p.Text += e.Delta.Text
		case "thinking_delta":
			p.Text += e.Delta.Thinking
		case "input_json_delta":
			b := c.partial[e.Index]
			if b == nil {
				b = &strings.Builder{}
				c.partial[e.Index] = b
			}
			b.WriteString(e.Delta.PartialJSON)
			return nil // the input is only readable once it is complete
		default:
			return nil
		}
		return []Event{c.msg(m)}
	case "content_block_stop":
		m, ok := c.current()
		if !ok || e.Index >= len(m.Parts) || m.Parts[e.Index].Type != PartTool {
			return nil
		}
		b := c.partial[e.Index]
		if b == nil {
			return nil
		}
		raw := json.RawMessage(b.String())
		delete(c.partial, e.Index)
		if !json.Valid(raw) {
			return nil
		}
		m.Parts[e.Index].Summary = summarize(m.Parts[e.Index].Tool, raw)
		m.Parts[e.Index].Input = clip(string(raw), maxInputBytes)
		return []Event{c.msg(m)}
	case "message_stop":
		m, ok := c.current()
		if !ok {
			return nil
		}
		c.streaming = ""
		m.Streaming = false
		return []Event{c.msg(m)}
	}
	return nil
}

// current is a copy of the message being streamed, safe to change.
func (c *convo) current() (Message, bool) {
	i, ok := c.byID[c.streaming]
	if c.streaming == "" || !ok {
		return Message{}, false
	}
	return c.messages[i].clone(), true
}

func setPart(m *Message, index int, p Part) {
	for len(m.Parts) <= index {
		m.Parts = append(m.Parts, Part{Type: PartText})
	}
	m.Parts[index] = p
}

// assistant takes a complete assistant line, which is authoritative for the
// blocks it carries. Claude sends one line per finished block, each listing
// only that block, so a block's place is the number of blocks the message has
// already delivered, not its position in the line. Tool calls are matched by
// their id.
func (c *convo) assistant(raw json.RawMessage) []Event {
	var a apiMessage
	if json.Unmarshal(raw, &a) != nil || a.ID == "" {
		return nil
	}
	var m Message
	if i, ok := c.byID[a.ID]; ok {
		m = c.messages[i].clone()
	} else {
		m = Message{ID: a.ID, Role: RoleAssistant, At: c.now()}
	}
	next := c.seen[a.ID]
	for _, b := range a.Content {
		var p Part
		at := next
		switch b.Type {
		case "text":
			p = Part{Type: PartText, Text: b.Text}
		case "thinking":
			p = Part{Type: PartThinking, Text: b.Thinking}
		case "tool_use":
			p = Part{Type: PartTool, ToolID: b.ID, Tool: b.Name,
				Summary: summarize(b.Name, b.Input), Input: clip(string(b.Input), maxInputBytes)}
			if j := toolIndex(m, b.ID); j >= 0 {
				at = j
				p.Result, p.Done, p.IsError = m.Parts[j].Result, m.Parts[j].Done, m.Parts[j].IsError
			}
		default:
			continue // a block kind with nothing to show still takes its place
		}
		setPart(&m, at, p)
		next++
	}
	c.seen[a.ID] = next
	return append(c.delivered(), c.msg(m))
}

// toolResults attaches a tool's output to the call it answers. Other user
// lines (hook feedback and the like) are not part of the visible thread.
func (c *convo) toolResults(raw json.RawMessage) []Event {
	var u struct {
		Content []apiBlock `json:"content"`
	}
	if json.Unmarshal(raw, &u) != nil {
		return nil
	}
	var out []Event
	for _, b := range u.Content {
		if b.Type != "tool_result" || b.ToolUseID == "" {
			continue
		}
		for i := len(c.messages) - 1; i >= 0; i-- {
			j := toolIndex(c.messages[i], b.ToolUseID)
			if j < 0 {
				continue
			}
			m := c.messages[i].clone()
			m.Parts[j].Result = clip(resultText(b.Content), maxResultBytes)
			m.Parts[j].Done, m.Parts[j].IsError = true, b.IsError
			out = append(out, c.msg(m))
			break
		}
	}
	return out
}

func toolIndex(m Message, toolID string) int {
	for j, p := range m.Parts {
		if p.Type == PartTool && p.ToolID == toolID {
			return j
		}
	}
	return -1
}
