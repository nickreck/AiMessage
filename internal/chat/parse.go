package chat

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nickreck/guild/internal/pricing"
)

// convo is the state built up from Claude's stream-json output. It does no
// locking and no I/O: feed it lines, get events back.
type convo struct {
	messages []Message
	byID     map[string]int
	status   string
	model    string
	// What was used before this run of the agent (from saved history), and what this run has
	// used so far: Claude reports running totals for the run, not per turn.
	base      Totals
	procCost  float64
	procUsage Usage
	// live prices each reply of the turn under way from its own usage, by message ID, so the
	// cost moves while a long turn runs. Claude's result line replaces it with the real figure.
	live            map[string]liveReply
	context, window int64
	permMode        string
	// commands are the slash commands the agent offers.
	commands []Command
	// autoPlan is set for opusplan: in Auto mode each new task is planned by Opus in plan mode
	// behind the scenes and carried out by Sonnet once Claude leaves plan mode. hiddenPlan is
	// set while Claude is in that hidden plan mode; the user still sees Auto.
	autoPlan, hiddenPlan bool
	// replies are lines the conversation itself answers Claude with (see claudeWire.apply).
	replies []any
	// nextSource is the source stamped on the next user message userSent adds (see SendAs).
	nextSource string
	// restored is set when the thread came from saved history, so an agent's replay of the same
	// conversation is not added again.
	restored bool
	perms    []Permission
	// permInput keeps each request's full input to send back; the wire copy is clipped.
	permInput map[string]json.RawMessage
	// streaming is the message being written and the partial tool input of its blocks.
	streaming string
	partial   map[int]*strings.Builder
	// seen counts the blocks of each message already delivered as a complete assistant line.
	seen map[string]int
	// tasks is the agent's own task list, and taskCalls its task tool calls awaiting a result.
	tasks     taskList
	taskCalls map[string]pendingTaskCall
	n         int
	now       func() time.Time
}

func newConvo() *convo {
	return &convo{byID: map[string]int{}, live: map[string]liveReply{}, permInput: map[string]json.RawMessage{}, seen: map[string]int{}, taskCalls: map[string]pendingTaskCall{}, status: StatusIdle, partial: map[int]*strings.Builder{}, now: time.Now}
}

func (c *convo) snapshot() Snapshot {
	t := c.totals()
	s := Snapshot{Status: c.status, Model: c.model, CostUSD: t.CostUSD, Usage: t.Usage, Context: t.Context,
		ContextWindow: t.ContextWindow, PermissionMode: c.permMode, Commands: append([]Command(nil), c.commands...),
		Messages: make([]Message, len(c.messages)), Permissions: append([]Permission{}, c.perms...)}
	for i, m := range c.messages {
		s.Messages[i] = m.clone()
	}
	return s
}

// setCommands replaces the agent's command list and says so, unless nothing changed.
func (c *convo) setCommands(cmds []Command) []Event {
	if len(cmds) == len(c.commands) {
		same := true
		for i := range cmds {
			if cmds[i] != c.commands[i] {
				same = false
				break
			}
		}
		if same {
			return nil
		}
	}
	c.commands = cmds
	return []Event{{Type: EventCommands, Commands: append([]Command(nil), cmds...)}}
}

// load restores saved history. Anything that was mid-write is finished.
func (c *convo) load(msgs []Message, t Totals) {
	for _, m := range msgs {
		m.Streaming = false
		c.put(m)
	}
	c.replayTasks(msgs)
	c.base = t
	c.context, c.window = t.Context, t.ContextWindow
	c.restored = len(msgs) > 0
}

// totals is everything used so far: the saved base, this run, and the turn under way.
func (c *convo) totals() Totals {
	cost, usage := c.base.CostUSD+c.procCost, c.base.Usage.plus(c.procUsage)
	for _, r := range c.live {
		cost += r.cost
		usage = usage.plus(r.usage)
	}
	return Totals{CostUSD: cost, Usage: usage, Context: c.context, ContextWindow: c.window}
}

// liveReply is one reply of the turn under way: its tokens and what they cost at list prices.
type liveReply struct {
	usage Usage
	cost  float64
}

// liveUsage records a reply's usage while its turn runs and sends the new totals when they
// changed. Claude repeats a reply's usage on each of its lines, so the latest one counts.
func (c *convo) liveUsage(id, model string, u Usage) []Event {
	if u.Total() == 0 || c.live[id].usage == u {
		return nil
	}
	r := liveReply{usage: u}
	if est, ok := pricing.MustDefault().EstimateUsageCostBreakdown(model, pricing.PlanAPI, pricing.UsageBreakdown{
		Input:           u.Input,
		Output:          u.Output,
		CacheReadInput:  u.CacheRead,
		CacheCreation5m: u.CacheCreate,
	}); ok {
		r.cost = est.CostUSD
	}
	c.live[id] = r
	t := c.totals()
	return []Event{{Type: EventTotals, Totals: &t}}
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
func (c *convo) userSent(text string, atts []Attachment) Event {
	c.n++
	var parts []Part
	for _, a := range atts {
		t := PartFile
		if a.IsImage() {
			t = PartImage
		}
		parts = append(parts, Part{Type: t, Name: a.Name, Path: a.Path, Mime: a.Mime})
	}
	if text != "" {
		parts = append(parts, Part{Type: PartText, Text: text})
	}
	return c.msg(Message{ID: fmt.Sprintf("u-%d-%d", c.now().UnixNano(), c.n), Role: RoleUser, Parts: parts, Source: c.nextSource, At: c.now()})
}

// exitPlanTool is the tool Claude calls to leave plan mode with its plan.
const exitPlanTool = "ExitPlanMode"

// planFirst is what to send before a new message so Opus plans it: the switch into plan mode,
// when the conversation is opusplan in Auto mode and no turn is running. A message sent while
// Claude works joins that turn, which must not be pushed back into plan mode.
func (c *convo) planFirst() []any {
	if !c.autoPlan || c.permMode != "auto" || c.status != StatusIdle {
		return nil
	}
	c.hiddenPlan = true
	return claudeWire{}.setPermissionMode("plan")
}

// takeReplies hands over the lines the conversation decided to answer Claude with.
func (c *convo) takeReplies() []any {
	r := c.replies
	c.replies = nil
	return r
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
	Type    string `json:"type"`
	Subtype string `json:"subtype"`
	Status  string `json:"status"`
	Model   string `json:"model"`
	// ParentToolUseID is set on the lines of a subagent, naming the call that started it.
	ParentToolUseID string `json:"parent_tool_use_id"`
	// system init
	PermissionMode string          `json:"permissionMode"`
	SlashCommands  []string        `json:"slash_commands"`
	Event          json.RawMessage `json:"event"`
	Message        json.RawMessage `json:"message"`
	// result
	IsError    bool    `json:"is_error"`
	Result     string  `json:"result"`
	CostUSD    float64 `json:"total_cost_usd"`
	DurationMS int64   `json:"duration_ms"`
	ModelUsage map[string]struct {
		InputTokens              int64 `json:"inputTokens"`
		OutputTokens             int64 `json:"outputTokens"`
		CacheReadInputTokens     int64 `json:"cacheReadInputTokens"`
		CacheCreationInputTokens int64 `json:"cacheCreationInputTokens"`
		ContextWindow            int64 `json:"contextWindow"`
	} `json:"modelUsage"`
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
	Model   string     `json:"model"`
	Role    string     `json:"role"`
	Content []apiBlock `json:"content"`
	Usage   struct {
		Input       int64 `json:"input_tokens"`
		Output      int64 `json:"output_tokens"`
		CacheRead   int64 `json:"cache_read_input_tokens"`
		CacheCreate int64 `json:"cache_creation_input_tokens"`
	} `json:"usage"`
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
			if l.PermissionMode != "" && !(c.hiddenPlan && l.PermissionMode == "plan") {
				c.permMode = l.PermissionMode
			}
			evs := []Event{{Type: EventInfo, Model: c.model, PermissionMode: c.permMode}}
			if l.SlashCommands != nil {
				evs = append(evs, c.setCommands(claudeCommands(l.SlashCommands))...)
			}
			return evs
		case "status":
			// Claude changes its own mode too: approving its plan (ExitPlanMode) takes it out of
			// plan mode, and opusplan then answers with Sonnet. Status lines carry the new mode.
			var evs []Event
			if c.hiddenPlan && l.PermissionMode != "" {
				if l.PermissionMode == "plan" {
					l.PermissionMode = "" // our own hidden switch: the user still sees Auto
				} else {
					c.hiddenPlan = false // Claude left plan mode: Sonnet carries out the plan
				}
			}
			if l.PermissionMode != "" && l.PermissionMode != c.permMode {
				c.permMode = l.PermissionMode
				evs = append(evs, Event{Type: EventInfo, Model: c.model, PermissionMode: c.permMode})
			}
			if l.Status == "requesting" {
				evs = append(evs, c.delivered()...)
				evs = append(evs, c.setStatus(StatusWorking, nil)...)
			}
			return evs
		}
	case "stream_event":
		return c.streamEvent(l.Event, l.ParentToolUseID)
	case "assistant":
		return c.assistant(l.Message, l.ParentToolUseID)
	case "user":
		return c.toolResults(l.Message)
	case "result":
		// total_cost_usd and modelUsage are running totals for this run of the agent.
		turn := l.CostUSD - c.procCost
		if turn < 0 {
			turn = l.CostUSD
		}
		c.procCost = l.CostUSD
		clear(c.live) // the run's total now includes this turn
		clear(c.taskCalls)
		var used Usage
		for _, mu := range l.ModelUsage {
			used = used.plus(Usage{mu.InputTokens, mu.OutputTokens, mu.CacheReadInputTokens, mu.CacheCreationInputTokens})
			if mu.ContextWindow > c.window {
				c.window = mu.ContextWindow
			}
		}
		if len(l.ModelUsage) > 0 {
			c.procUsage = used
		}
		r := &Result{CostUSD: turn, DurationMS: l.DurationMS, IsError: l.IsError}
		if c.hiddenPlan {
			// The turn ended still planning (an answer, not a change): back to the user's mode.
			c.hiddenPlan = false
			c.replies = append(c.replies, claudeWire{}.setPermissionMode(c.permMode)...)
		}
		var out []Event
		if l.IsError && l.Result != "" {
			c.n++
			out = append(out, c.msg(Message{ID: fmt.Sprintf("e-%d", c.n), Role: RoleSystem,
				Parts: []Part{{Type: PartText, Text: l.Result}}, At: c.now()}))
		}
		c.streaming = ""
		evs := c.setStatus(StatusIdle, r)
		if len(evs) > 0 {
			t := c.totals()
			evs[0].Totals = &t
		}
		return append(out, evs...)
	case "control_request":
		if l.Request.Subtype != "can_use_tool" {
			return nil
		}
		if c.hiddenPlan && l.Request.ToolName == exitPlanTool {
			// The plan is done: approve it so Claude leaves plan mode and Sonnet gets to work.
			c.replies = append(c.replies, allowLine(l.RequestID, l.Request.Input))
			return nil
		}
		p := Permission{ID: l.RequestID, Tool: l.Request.ToolName,
			Summary: summarize(l.Request.ToolName, l.Request.Input), Input: clip(string(l.Request.Input), maxInputBytes)}
		if l.Request.ToolName == askTool {
			p.Questions = parseQuestions(l.Request.Input)
			p.Summary = ""
		}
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

// streamEvent folds one streamed piece of a message; parent names the call of a subagent's.
func (c *convo) streamEvent(raw json.RawMessage, parent string) []Event {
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
		c.watchTaskTool(m.Parts[e.Index].ToolID, m.Parts[e.Index].Tool, raw, parent)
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
// their id. parent names the call that started a subagent's line.
func (c *convo) assistant(raw json.RawMessage, parent string) []Event {
	var a apiMessage
	if json.Unmarshal(raw, &a) != nil || a.ID == "" {
		return nil
	}
	// The init line names the model once per process. A model that can change between
	// turns (opusplan runs Opus in plan mode and Sonnet otherwise) is only visible on the
	// replies themselves, so the running model follows the latest reply.
	var info []Event
	if a.Model != "" && !strings.HasPrefix(a.Model, "<") && a.Model != c.model {
		c.model = a.Model
		info = []Event{{Type: EventInfo, Model: c.model, PermissionMode: c.permMode}}
	}
	var m Message
	if i, ok := c.byID[a.ID]; ok {
		m = c.messages[i].clone()
	} else {
		m = Message{ID: a.ID, Role: RoleAssistant, At: c.now()}
	}
	if n := a.Usage.Input + a.Usage.CacheRead + a.Usage.CacheCreate; n > 0 {
		c.context = n // what this request carried: how full the conversation is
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
			c.watchTaskTool(b.ID, b.Name, b.Input, parent)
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
	model := a.Model
	if model == "" || strings.HasPrefix(model, "<") {
		model = c.model
	}
	used := c.liveUsage(a.ID, model, Usage{a.Usage.Input, a.Usage.Output, a.Usage.CacheRead, a.Usage.CacheCreate})
	return append(append(append(info, c.delivered()...), c.msg(m)), used...)
}

// toolResults attaches a tool's output to the call it answers. Other user
// lines (hook feedback and the like) are not part of the visible thread.
func (c *convo) toolResults(raw json.RawMessage) []Event {
	var u struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(raw, &u) != nil {
		return nil
	}
	var out []Event
	var plain string
	if json.Unmarshal(u.Content, &plain) == nil {
		return append(c.localOutput(plain), c.finishBackground(plain)...)
	}
	var blocks []apiBlock
	if json.Unmarshal(u.Content, &blocks) != nil {
		return nil
	}
	for _, b := range blocks {
		if b.Type == "text" {
			out = append(out, c.localOutput(b.Text)...)
			out = append(out, c.finishBackground(b.Text)...)
		}
		if b.Type != "tool_result" || b.ToolUseID == "" {
			continue
		}
		result := resultText(b.Content)
		for i := len(c.messages) - 1; i >= 0; i-- {
			j := toolIndex(c.messages[i], b.ToolUseID)
			if j < 0 {
				continue
			}
			m := c.messages[i].clone()
			m.Parts[j].Result = clip(result, maxResultBytes)
			m.Parts[j].Done, m.Parts[j].IsError = true, b.IsError
			out = append(out, c.msg(m))
			break
		}
		out = append(out, c.taskToolResult(b.ToolUseID, result, b.IsError)...)
	}
	return out
}

// localOutput shows what a slash command printed. Claude Code runs commands such as /cost or
// /context itself and reports their output as a user turn wrapped in <local-command-stdout>
// (or -stderr); it belongs in the thread as a notice, since no assistant reply carries it.
func (c *convo) localOutput(text string) []Event {
	out := localCommandOutput(text)
	if out == "" {
		return nil
	}
	c.n++
	return []Event{c.msg(Message{ID: fmt.Sprintf("lc-%d", c.n), Role: RoleSystem,
		Parts: []Part{{Type: PartText, Text: out}}, At: c.now()})}
}

// localCommandOutput is the text inside the <local-command-stdout> and <local-command-stderr>
// tags of a line, or "" when it has none.
func localCommandOutput(s string) string {
	var parts []string
	for _, tag := range []string{"local-command-stdout", "local-command-stderr"} {
		open, end := "<"+tag+">", "</"+tag+">"
		i := strings.Index(s, open)
		if i < 0 {
			continue
		}
		body := s[i+len(open):]
		if j := strings.Index(body, end); j >= 0 {
			body = body[:j]
		}
		if body = strings.TrimSpace(body); body != "" {
			parts = append(parts, body)
		}
	}
	return strings.Join(parts, "\n\n")
}

// claudeCommands turns the names Claude lists at start-up into commands, with a description for
// the built-in ones it is known to run.
func claudeCommands(names []string) []Command {
	out := make([]Command, 0, len(names))
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.TrimPrefix(strings.TrimSpace(n), "/")
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, Command{Name: n, Description: claudeBuiltin[n]})
	}
	return out
}

// claudeBuiltin describes the commands Claude Code ships with. Its start-up line gives names
// only, so custom commands and skills show without a description.
var claudeBuiltin = map[string]string{
	"clear":           "Start a new conversation",
	"compact":         "Summarize the conversation to free up space",
	"context":         "Show how full the conversation is",
	"cost":            "Show what this session has cost",
	"help":            "Show what Claude can do",
	"init":            "Create a CLAUDE.md file for this project",
	"review":          "Review a pull request",
	"security-review": "Check the pending changes for security problems",
	"memory":          "Edit Claude's memory files",
	"model":           "Change the model",
	"mcp":             "Show connected tools and servers",
	"permissions":     "Show what Claude may do without asking",
	"status":          "Show the version, model and account",
	"todos":           "Show the to-do list",
	"usage":           "Show plan usage and limits",
}

// finishBackground marks the commands a task notification says have ended. Claude tells the agent
// about them in a user turn, as `<task-notification>` with the task's id.
func (c *convo) finishBackground(text string) []Event {
	if !strings.Contains(text, "<task-notification>") {
		return nil
	}
	var out []Event
	for i := range c.messages {
		m := c.messages[i]
		changed := false
		for j, p := range m.Parts {
			if p.Type != PartTool || p.Finished || !p.Done {
				continue
			}
			if id := backgroundID(p.Result); id != "" && strings.Contains(text, id) {
				if !changed {
					m = m.clone()
					changed = true
				}
				m.Parts[j].Finished = true
			}
		}
		if changed {
			out = append(out, c.msg(m))
		}
	}
	return out
}

// backgroundID is the id Claude gave a command it started in the background, from the result of
// the call that started it.
func backgroundID(result string) string {
	const marker = "background with ID: "
	i := strings.Index(result, marker)
	if i < 0 {
		return ""
	}
	if f := strings.Fields(result[i+len(marker):]); len(f) > 0 {
		return strings.TrimRight(f[0], ".,;")
	}
	return ""
}

func toolIndex(m Message, toolID string) int {
	for j, p := range m.Parts {
		if p.Type == PartTool && p.ToolID == toolID {
			return j
		}
	}
	return -1
}

// askTool is the tool Claude uses to put questions to the user.
const askTool = "AskUserQuestion"

func parseQuestions(input json.RawMessage) []Question {
	var in struct {
		Questions []struct {
			Question    string `json:"question"`
			Header      string `json:"header"`
			MultiSelect bool   `json:"multiSelect"`
			Options     []struct {
				Label       string `json:"label"`
				Description string `json:"description"`
			} `json:"options"`
		} `json:"questions"`
	}
	if json.Unmarshal(input, &in) != nil {
		return nil
	}
	var out []Question
	for _, q := range in.Questions {
		if strings.TrimSpace(q.Question) == "" {
			continue
		}
		item := Question{Question: q.Question, Header: q.Header, MultiSelect: q.MultiSelect}
		for _, o := range q.Options {
			if o.Label != "" {
				item.Options = append(item.Options, Option{Label: o.Label, Description: o.Description})
			}
		}
		out = append(out, item)
	}
	return out
}
