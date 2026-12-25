package chat

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// wire is the protocol an agent speaks on its stdio. Claude speaks its own
// stream-json; Grok and Cursor Agent speak ACP (the Agent Client Protocol:
// JSON-RPC with sessions). Everything above this seam, the conversation model,
// the events and the app, is the same for both.
//
// A wire is only called with the chat's lock held, so it needs no locking of its
// own. What it returns to send is written after the lock is released.
type wire interface {
	// hello is what to send as soon as the agent has started.
	hello() []any
	// apply folds one output line into the conversation. It returns what changed
	// and anything to send back.
	apply(c *convo, line []byte) (events []Event, send []any)
	// prompt takes a user message: the events that put it in the thread, and what to send. An
	// agent that is not ready yet holds the message back and does both once it is.
	prompt(c *convo, text string) (events []Event, send []any)
	// interrupt turns the turn in progress into what to send.
	interrupt() []any
	// permission answers a pending permission request.
	permission(c *convo, id string, allow bool, reason string) ([]any, error)
	// canAnswerQuestions reports whether the agent can put questions to the user.
	canAnswerQuestions() bool
}

// ---------------------------------------------------------------- Claude

// claudeWire is Claude Code's stream-json: user lines in, typed lines out.
type claudeWire struct{}

func (claudeWire) hello() []any { return nil }

func (claudeWire) apply(c *convo, line []byte) ([]Event, []any) {
	evs := c.apply(line)
	return evs, c.takeReplies()
}

func (claudeWire) prompt(c *convo, text string) ([]Event, []any) {
	return []Event{c.userSent(text, nil)}, []any{map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}}}
}

// promptAttached sends a message with attachments. Images go inline, where the model sees them;
// every attachment is also named by its path, so the agent can open a file or read an image it
// wants to look at again.
func (claudeWire) promptAttached(c *convo, text string, atts []Attachment) ([]Event, []any) {
	blocks := []any{}
	for _, a := range atts {
		if a.IsImage() && len(a.Data) > 0 && len(a.Data) <= maxInlineImage {
			blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{
				"type": "base64", "media_type": a.Mime, "data": base64.StdEncoding.EncodeToString(a.Data)}})
		}
	}
	blocks = append(blocks, map[string]any{"type": "text", "text": withPaths(text, atts)})
	return []Event{c.userSent(text, atts)}, []any{map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": blocks}}}
}

// setPermissionMode asks Claude to switch how it decides whether to ask before a tool runs.
func (claudeWire) setPermissionMode(mode string) []any {
	return []any{map[string]any{"type": "control_request", "request_id": fmt.Sprintf("mode-%d", time.Now().UnixNano()),
		"request": map[string]any{"subtype": "set_permission_mode", "mode": mode}}}
}

func (claudeWire) interrupt() []any {
	return []any{map[string]any{"type": "control_request", "request_id": fmt.Sprintf("int-%d", time.Now().UnixNano()),
		"request": map[string]any{"subtype": "interrupt"}}}
}

func (claudeWire) permission(c *convo, id string, allow bool, reason string) ([]any, error) {
	reply := map[string]any{"behavior": "deny", "message": reason}
	if reason == "" {
		reply["message"] = "The user denied this tool call."
	}
	if allow {
		return []any{allowLine(id, c.permInput[id])}, nil
	}
	return []any{map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": id, "response": reply}}}, nil
}

// allowLine is the answer that lets Claude run a tool with its input unchanged.
func allowLine(id string, input json.RawMessage) any {
	if !json.Valid(input) {
		input = json.RawMessage("{}")
	}
	return map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": id, "response": map[string]any{"behavior": "allow", "updatedInput": input}}}
}

func (claudeWire) canAnswerQuestions() bool { return true }

// ---------------------------------------------------------------- ACP

// acpWire is the Agent Client Protocol, as Grok's `agent stdio` and Cursor Agent speak it.
type acpWire struct {
	cwd      string
	resumeID string
	// onSession is told the agent's own id for the conversation, which a later run resumes by.
	onSession func(string)
	tag       string

	// model, when set, is switched to once the session is open.
	model string
	// onPromptError is told when the agent refuses a message (see Options.OnPromptError).
	onPromptError func(errText, prompt string)

	next      int
	initID    int
	setupID   int
	modelID   int
	loading   bool
	sessionID string
	ready     bool
	queued    []queuedPrompt
	prompts   map[int]string
	// cur is the assistant message being written this turn.
	cur     string
	turn    int
	toolMsg map[string]string
	permRPC map[string]acpPermission
	// While a saved conversation loads, the agent replays it as updates. They rebuild the thread
	// when there is none, and are dropped when the thread was already restored from disk.
	replay    bool
	replayIDs []string
	userCur   string
}

// queuedPrompt is a message held until the session exists. A silent one was retried: it goes to the
// agent without a user message in the thread.
type queuedPrompt struct {
	text   string
	silent bool
}

type acpPermission struct {
	rpcID   json.RawMessage
	options []acpOption
}

type acpOption struct {
	ID   string `json:"optionId"`
	Kind string `json:"kind"`
}

func newACPWire(cwd, resume string, onSession func(string)) *acpWire {
	return &acpWire{cwd: cwd, resumeID: resume, onSession: onSession, tag: strconv.FormatInt(time.Now().UnixNano(), 36),
		prompts: map[int]string{}, toolMsg: map[string]string{}, permRPC: map[string]acpPermission{}}
}

func (w *acpWire) request(method string, params any) (int, map[string]any) {
	w.next++
	return w.next, map[string]any{"jsonrpc": "2.0", "id": w.next, "method": method, "params": params}
}

func (w *acpWire) hello() []any {
	id, req := w.request("initialize", map[string]any{
		"protocolVersion": 1,
		// Naming ourselves makes the agent treat this as an interactive client, so it asks before
		// running tools that need approval, instead of refusing them as a script would.
		"clientInfo":         map[string]any{"name": "guild", "version": "1"},
		"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false},
	})
	w.initID = id
	return []any{req}
}

func (w *acpWire) newSession() []any {
	id, req := w.request("session/new", map[string]any{"cwd": w.cwd, "mcpServers": []any{}})
	w.setupID, w.loading = id, false
	return []any{req}
}

func (w *acpWire) sendPrompt(text string) any {
	id, req := w.request("session/prompt", map[string]any{
		"sessionId": w.sessionID, "prompt": []any{map[string]any{"type": "text", "text": text}}})
	w.prompts[id] = text
	return req
}

func (w *acpWire) prompt(c *convo, text string) ([]Event, []any) {
	if !w.ready {
		// Held until the session exists: if the agent is about to replay an earlier conversation,
		// that comes first, and this message follows it.
		w.queued = append(w.queued, queuedPrompt{text: text})
		return nil, nil
	}
	return []Event{c.userSent(text, nil)}, []any{w.sendPrompt(text)}
}

// retry sends a message to the agent without adding it to the thread, which already shows it.
func (w *acpWire) retry(text string) []any {
	if !w.ready {
		w.queued = append(w.queued, queuedPrompt{text: text, silent: true})
		return nil
	}
	return []any{w.sendPrompt(text)}
}

func (w *acpWire) interrupt() []any {
	if w.sessionID == "" {
		return nil
	}
	return []any{map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": w.sessionID}}}
}

func (w *acpWire) canAnswerQuestions() bool { return false }

func (w *acpWire) permission(c *convo, id string, allow bool, reason string) ([]any, error) {
	p, ok := w.permRPC[id]
	if !ok {
		return nil, fmt.Errorf("no pending request %q", id)
	}
	delete(w.permRPC, id)
	pick := func(kinds ...string) string {
		for _, k := range kinds {
			for _, o := range p.options {
				if o.Kind == k {
					return o.ID
				}
			}
		}
		return ""
	}
	chosen := pick("reject_once", "reject_always")
	if allow {
		chosen = pick("allow_once", "allow_always")
	}
	outcome := map[string]any{"outcome": "cancelled"}
	if chosen != "" {
		outcome = map[string]any{"outcome": "selected", "optionId": chosen}
	}
	return []any{map[string]any{"jsonrpc": "2.0", "id": p.rpcID, "result": map[string]any{"outcome": outcome}}}, nil
}

type acpLine struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *acpError       `json:"error"`
}

// acpError is a JSON-RPC error. Grok keeps the real reason in Data, either as text or as an object
// with a message, and leaves Message at a bare "Invalid params" or "Rate limited".
type acpError struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

// text is the message followed by the reason from Data, when there is one that adds something.
func (e *acpError) text() string {
	var detail string
	if json.Unmarshal(e.Data, &detail) != nil {
		var obj struct {
			Message string `json:"message"`
		}
		if json.Unmarshal(e.Data, &obj) == nil {
			detail = obj.Message
		}
	}
	detail = strings.TrimSpace(detail)
	if detail == "" || detail == e.Message {
		return e.Message
	}
	if e.Message == "" {
		return detail
	}
	return e.Message + ": " + detail
}

// acpAuthRequired is the ACP error code for "sign in first" (auth_required).
const acpAuthRequired = -32000

const grokSignedOut = "Grok isn't signed in. Run `grok login`, or use Sign in in Tools."

func (w *acpWire) apply(c *convo, line []byte) ([]Event, []any) {
	var l acpLine
	if json.Unmarshal(line, &l) != nil {
		return nil, nil
	}
	switch {
	case l.Method == "" && len(l.ID) > 0:
		return w.response(c, l)
	case l.Method != "" && len(l.ID) > 0:
		if l.Method == "session/request_permission" {
			return w.permissionRequest(c, l), nil
		}
		// Anything else the agent asks of a client (files, terminals) is something we did not offer.
		return nil, []any{map[string]any{"jsonrpc": "2.0", "id": l.ID, "error": map[string]any{"code": -32601, "message": "not supported"}}}
	case l.Method == "session/update":
		return w.update(c, l.Params), nil
	case l.Method == "_x.ai/session_notification":
		return w.extension(c, l.Params), nil
	case l.Method == "_x.ai/models/update":
		return w.models(c, l.Params), nil
	case l.Method == "_x.ai/sessions/changed":
		return w.sessions(c, l.Params), nil
	}
	return nil, nil
}

func (w *acpWire) response(c *convo, l acpLine) ([]Event, []any) {
	id, _ := strconv.Atoi(string(l.ID))
	failed := ""
	if l.Error != nil {
		failed = l.Error.text()
	}
	authNeeded := l.Error != nil && l.Error.Code == acpAuthRequired
	if text, ok := w.prompts[id]; ok {
		delete(w.prompts, id)
		if authNeeded {
			failed = grokSignedOut
		}
		if failed != "" && w.onPromptError != nil {
			// Its own goroutine: the caller may well act on the chat, which needs the lock this holds.
			go w.onPromptError(failed, text)
		}
		return w.endTurn(c, l, failed), nil
	}
	switch {
	case id == w.initID:
		if failed != "" {
			return w.fail(c, "The agent would not start: "+failed), nil
		}
		if w.resumeID != "" {
			rid, req := w.request("session/load", map[string]any{"sessionId": w.resumeID, "cwd": w.cwd, "mcpServers": []any{}})
			w.setupID, w.loading, w.replay = rid, true, true
			return nil, []any{req}
		}
		return nil, w.newSession()
	case id == w.setupID:
		replayed := w.finishReplay(c)
		if failed != "" && w.loading {
			return replayed, w.newSession() // the old conversation is gone: start a new one
		}
		if authNeeded {
			return append(replayed, w.fail(c, grokSignedOut)...), nil
		}
		if failed != "" {
			return append(replayed, w.fail(c, "The agent could not open a conversation: "+failed)...), nil
		}
		var r struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(l.Result, &r)
		if r.SessionID == "" {
			r.SessionID = w.resumeID
		}
		w.sessionID, w.ready = r.SessionID, true
		if w.onSession != nil && r.SessionID != "" {
			// Not under the lock: the caller may well want to look at the chat while it handles this.
			go w.onSession(r.SessionID)
		}
		var send []any
		if w.model != "" {
			// Before any queued message, so the first turn runs on the model asked for.
			mid, req := w.request("session/set_model", map[string]any{"sessionId": w.sessionID, "modelId": w.model})
			w.modelID = mid
			send = append(send, req)
		}
		for _, q := range w.queued {
			if !q.silent {
				replayed = append(replayed, c.userSent(q.text, nil))
			}
			send = append(send, w.sendPrompt(q.text))
		}
		w.queued = nil
		return replayed, send
	case w.modelID > 0 && id == w.modelID:
		w.modelID = 0
		if failed != "" {
			return []Event{w.notice(c, "The agent would not switch to "+w.model+"; it is using its default model.")}, nil
		}
	}
	return nil, nil
}

// replayUser adds a replayed user message, joining the chunks of one message.
func (w *acpWire) replayUser(c *convo, text string) []Event {
	if text == "" {
		return nil
	}
	w.cur = "" // what comes after is a new assistant message
	if i, ok := c.byID[w.userCur]; ok && w.userCur != "" {
		m := c.messages[i].clone()
		m.Parts[0].Text += text
		return []Event{c.msg(m)}
	}
	ev := c.userSent(text, nil)
	w.userCur = ev.Message.ID
	w.replayIDs = append(w.replayIDs, ev.Message.ID)
	return []Event{ev}
}

// finishReplay settles the messages a replay built: nothing in them is still being written, and the
// agent had taken every user message.
func (w *acpWire) finishReplay(c *convo) []Event {
	var evs []Event
	for _, id := range w.replayIDs {
		i, ok := c.byID[id]
		if !ok {
			continue
		}
		m := c.messages[i].clone()
		m.Streaming = false
		m.Delivered = m.Role == RoleUser
		evs = append(evs, c.msg(m))
	}
	w.replay, w.replayIDs, w.userCur, w.cur = false, nil, "", ""
	return evs
}

// notice is a line of system text in the thread.
func (w *acpWire) notice(c *convo, text string) Event {
	w.turn++
	return c.msg(Message{ID: fmt.Sprintf("g%s-e%d", w.tag, w.turn), Role: RoleSystem, At: c.now(),
		Parts: []Part{{Type: PartText, Text: text}}})
}

func (w *acpWire) fail(c *convo, text string) []Event {
	return append([]Event{w.notice(c, text)}, c.setStatus(StatusIdle, nil)...)
}

// endTurn closes the assistant message, withdraws any request nobody answered, and reports the turn done.
func (w *acpWire) endTurn(c *convo, l acpLine, failed string) []Event {
	var evs []Event
	if m, ok := c.byID[w.cur]; ok && w.cur != "" {
		msg := c.messages[m].clone()
		msg.Streaming = false
		evs = append(evs, c.msg(msg))
	}
	w.cur = ""
	for _, p := range append([]Permission(nil), c.perms...) {
		delete(w.permRPC, p.ID)
		evs = append(evs, c.resolve(p.ID)...)
	}
	var r struct {
		StopReason string `json:"stopReason"`
	}
	_ = json.Unmarshal(l.Result, &r)
	note := ""
	switch {
	case failed != "":
		note = failed
	case r.StopReason == "refusal":
		note = "The agent declined to continue."
	case r.StopReason == "max_tokens" || r.StopReason == "max_turn_requests":
		note = "The agent stopped: it reached a limit for one turn."
	}
	if note != "" {
		evs = append(evs, w.notice(c, note))
	}
	idle := c.setStatus(StatusIdle, &Result{IsError: failed != ""})
	t := c.totals()
	idle[0].Totals = &t
	return append(evs, idle...)
}

// turnMessage is the assistant message of this turn, started when its first piece arrives.
func (w *acpWire) turnMessage(c *convo) (Message, []Event) {
	if i, ok := c.byID[w.cur]; ok && w.cur != "" {
		return c.messages[i].clone(), nil
	}
	w.turn++
	w.cur = fmt.Sprintf("g%s-%d", w.tag, w.turn)
	if w.replay {
		w.replayIDs = append(w.replayIDs, w.cur)
		return Message{ID: w.cur, Role: RoleAssistant, Streaming: true, At: c.now()}, nil
	}
	evs := append(c.delivered(), c.setStatus(StatusWorking, nil)...)
	return Message{ID: w.cur, Role: RoleAssistant, Streaming: true, At: c.now()}, evs
}

type acpUpdate struct {
	Kind       string          `json:"sessionUpdate"`
	Content    json.RawMessage `json:"content"`
	ToolCallID string          `json:"toolCallId"`
	Title      string          `json:"title"`
	Status     string          `json:"status"`
	RawInput   json.RawMessage `json:"rawInput"`
	RawOutput  json.RawMessage `json:"rawOutput"`
	Entries    []acpPlanEntry  `json:"entries"`
	Commands   []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Input       struct {
			Hint string `json:"hint"`
		} `json:"input"`
	} `json:"availableCommands"`
	Meta struct {
		Tool struct {
			Name  string `json:"name"`
			Label string `json:"label"`
		} `json:"x.ai/tool"`
	} `json:"_meta"`
}

func (w *acpWire) update(c *convo, raw json.RawMessage) []Event {
	var p struct {
		Update acpUpdate `json:"update"`
		Meta   struct {
			TotalTokens int64 `json:"totalTokens"`
		} `json:"_meta"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil
	}
	u := p.Update
	if p.Meta.TotalTokens > 0 {
		c.context = p.Meta.TotalTokens
	}
	if u.Kind == "available_commands_update" {
		cmds := make([]Command, 0, len(u.Commands))
		for _, a := range u.Commands {
			if n := strings.TrimPrefix(strings.TrimSpace(a.Name), "/"); n != "" {
				cmds = append(cmds, Command{Name: n, Description: strings.TrimSpace(a.Description), Hint: strings.TrimSpace(a.Input.Hint)})
			}
		}
		return c.setCommands(cmds)
	}
	if u.Kind == "plan" {
		// Not saved in the thread, so a replayed plan is the only way it comes back after a restart.
		return c.changeTasks(func(l *taskList) { l.replace(acpPlan(u.Entries)) })
	}
	if w.replay {
		if c.restored {
			return nil // the thread is already here, from disk
		}
		if u.Kind == "user_message_chunk" {
			return w.replayUser(c, contentText(u.Content))
		}
		if u.Kind == "agent_message_chunk" || u.Kind == "agent_thought_chunk" || u.Kind == "tool_call" {
			w.userCur = "" // a new user message after this starts a new one
		}
	}
	switch u.Kind {
	case "agent_message_chunk", "agent_thought_chunk":
		text := contentText(u.Content)
		if text == "" {
			return nil
		}
		kind := PartText
		if u.Kind == "agent_thought_chunk" {
			kind = PartThinking
		}
		m, evs := w.turnMessage(c)
		if n := len(m.Parts); n > 0 && m.Parts[n-1].Type == kind {
			m.Parts[n-1].Text += text
		} else {
			m.Parts = append(m.Parts, Part{Type: kind, Text: text})
		}
		return append(evs, c.msg(m))
	case "tool_call":
		m, evs := w.turnMessage(c)
		name := firstNonEmpty(u.Meta.Tool.Label, u.Title, u.Meta.Tool.Name, "tool")
		m.Parts = append(m.Parts, Part{Type: PartTool, ToolID: u.ToolCallID, Tool: name,
			Summary: summarize(name, u.RawInput), Input: clip(string(u.RawInput), maxInputBytes)})
		w.toolMsg[u.ToolCallID] = m.ID
		return append(evs, c.msg(m))
	case "tool_call_update":
		return w.toolUpdate(c, u)
	}
	return nil
}

func (w *acpWire) toolUpdate(c *convo, u acpUpdate) []Event {
	id, ok := w.toolMsg[u.ToolCallID]
	if !ok {
		return nil
	}
	i, ok := c.byID[id]
	if !ok {
		return nil
	}
	m := c.messages[i].clone()
	j := toolIndex(m, u.ToolCallID)
	if j < 0 {
		return nil
	}
	p := &m.Parts[j]
	if len(u.RawInput) > 2 {
		if s := summarize(p.Tool, u.RawInput); s != "" {
			p.Summary = s
		}
		p.Input = clip(string(u.RawInput), maxInputBytes)
	}
	switch u.Status {
	case "completed", "failed":
		p.Done, p.IsError = true, u.Status == "failed"
		p.Result = clip(toolOutput(u), maxResultBytes)
	}
	return []Event{c.msg(m)}
}

// toolOutput is what a finished tool call printed: the agent's own text for the model if it has
// one, else the text content of the update.
func toolOutput(u acpUpdate) string {
	var out struct {
		ForPrompt string `json:"output_for_prompt"`
	}
	if json.Unmarshal(u.RawOutput, &out) == nil && strings.TrimSpace(out.ForPrompt) != "" {
		return out.ForPrompt
	}
	var blocks []struct {
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(u.Content, &blocks) == nil {
		var parts []string
		for _, b := range blocks {
			if t := contentText(b.Content); t != "" {
				parts = append(parts, t)
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func (w *acpWire) permissionRequest(c *convo, l acpLine) []Event {
	var p struct {
		ToolCall struct {
			ID       string          `json:"toolCallId"`
			Title    string          `json:"title"`
			RawInput json.RawMessage `json:"rawInput"`
			Meta     struct {
				Tool struct {
					Label string `json:"label"`
					Name  string `json:"name"`
				} `json:"x.ai/tool"`
			} `json:"_meta"`
		} `json:"toolCall"`
		Options []acpOption `json:"options"`
	}
	if json.Unmarshal(l.Params, &p) != nil {
		return nil
	}
	id := "acp-" + strings.Trim(string(l.ID), `"`)
	w.permRPC[id] = acpPermission{rpcID: append(json.RawMessage(nil), l.ID...), options: p.Options}
	name := firstNonEmpty(p.ToolCall.Meta.Tool.Label, p.ToolCall.Meta.Tool.Name, p.ToolCall.Title, "tool")
	perm := Permission{ID: id, Tool: name, Summary: firstNonEmpty(summarize(name, p.ToolCall.RawInput), oneLine(p.ToolCall.Title, 160)),
		Input: clip(string(p.ToolCall.RawInput), maxInputBytes)}
	c.perms = append(c.perms, perm)
	c.permInput[id] = append(json.RawMessage(nil), p.ToolCall.RawInput...)
	return []Event{{Type: EventPermission, Permission: &perm}}
}

// extension handles the x.ai notifications that carry what the standard ones do not: what a turn used.
func (w *acpWire) extension(c *convo, raw json.RawMessage) []Event {
	var p struct {
		Update struct {
			Kind  string `json:"sessionUpdate"`
			Usage struct {
				Input       int64 `json:"inputTokens"`
				Output      int64 `json:"outputTokens"`
				CacheRead   int64 `json:"cachedReadTokens"`
				CacheCreate int64 `json:"cacheCreationTokens"`
				CostTicks   int64 `json:"costUsdTicks"`
			} `json:"usage"`
		} `json:"update"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Update.Kind != "turn_completed" {
		return nil
	}
	u := p.Update.Usage
	c.procUsage = c.procUsage.plus(Usage{Input: u.Input, Output: u.Output, CacheRead: u.CacheRead, CacheCreate: u.CacheCreate})
	c.procCost += float64(u.CostTicks) / 1e10 // xAI counts cost in ten-billionths of a dollar
	return nil
}

func (w *acpWire) models(c *convo, raw json.RawMessage) []Event {
	var p struct {
		Current string `json:"currentModelId"`
		Models  []struct {
			ID   string `json:"modelId"`
			Meta struct {
				Window int64 `json:"totalContextTokens"`
			} `json:"_meta"`
		} `json:"availableModels"`
	}
	if json.Unmarshal(raw, &p) != nil || p.Current == "" {
		return nil
	}
	for _, m := range p.Models {
		if m.ID == p.Current && m.Meta.Window > 0 {
			c.window = m.Meta.Window
		}
	}
	if c.model == p.Current {
		return nil
	}
	c.model = p.Current
	return []Event{{Type: EventInfo, Model: c.model, PermissionMode: c.permMode}}
}

func (w *acpWire) sessions(c *convo, raw json.RawMessage) []Event {
	var p struct {
		Upserted []struct {
			ID   string `json:"sessionId"`
			Yolo bool   `json:"yolo"`
		} `json:"upserted"`
	}
	if json.Unmarshal(raw, &p) != nil {
		return nil
	}
	for _, s := range p.Upserted {
		if s.ID != w.sessionID {
			continue
		}
		mode := "default"
		if s.Yolo {
			mode = "bypassPermissions"
		}
		if mode != c.permMode {
			c.permMode = mode
			return []Event{{Type: EventInfo, Model: c.model, PermissionMode: mode}}
		}
	}
	return nil
}

func contentText(raw json.RawMessage) string {
	var c struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &c) == nil && c.Type == "text" {
		return c.Text
	}
	return ""
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if strings.TrimSpace(s) != "" {
			return s
		}
	}
	return ""
}
