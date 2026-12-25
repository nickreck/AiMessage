package chat

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// maxLine is the longest output line accepted; a tool result can be large.
const maxLine = 16 << 20

// ErrExited is returned when the agent process has already ended.
var ErrExited = errors.New("the agent has exited")

// Options tune one conversation.
type Options struct {
	// HistoryPath, when set, is a file the conversation is saved to after every
	// turn and loaded from at start, so it survives a restart of the daemon.
	HistoryPath string
	// Protocol is how the agent talks: "" for Claude's stream-json, "acp" for the Agent Client
	// Protocol (Grok, Cursor Agent).
	Protocol string
	// Session, for ACP, is the agent's own id of a conversation to pick up again. If the agent
	// no longer has it, a new conversation starts; OnSession is told the id either way, so the
	// caller can keep it for next time.
	Session   string
	OnSession func(id string)
	// Model, for ACP only, is the model to switch the agent to once its session is open. An agent
	// that will not switch keeps its own model, and the thread says so.
	Model string
	// OnPromptError, for ACP only, is told when the agent refuses a message: the reason it gave and
	// the text of the message. It runs in its own goroutine, never under the chat's lock.
	OnPromptError func(errText, prompt string)
	// OnRateLimit is given each rate_limit_event line Claude prints: the plan's
	// 5 hour and weekly usage.
	OnRateLimit func(line []byte)
	// QuestionCap, when above zero, is how many questions (AskUserQuestion requests) the agent
	// may put to the user over the life of the conversation, restarts included. Each one past
	// it is denied at once with QuestionDenied, and the user never sees it.
	QuestionCap    int
	QuestionDenied string
}

// Chat is one running agent conversation.
type Chat struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	opts  Options
	w     wire

	mu     sync.Mutex // guards c, subs, exited, code, stderr
	c      *convo
	subs   map[chan Event]struct{}
	exited bool
	code   int
	stderr bytes.Buffer
	// lastData is when the agent last printed anything.
	lastData time.Time
	seq      int
	epoch    string
	// agentSession is the id the agent gave its conversation, once it has.
	agentSession string
	// asked counts the questions the agent has put to the user, for Options.QuestionCap.
	asked int

	wmu     sync.Mutex // serializes writes to stdin
	done    chan struct{}
	drained chan struct{}
}

// Start launches argv (an agent already in its structured mode) and begins
// following its output.
func Start(argv []string, dir string, env []string, opts Options) (*Chat, error) {
	if len(argv) == 0 {
		return nil, errors.New("no command")
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	// Its own process group, so Kill reaches the tools the agent started too.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	var w wire = claudeWire{}
	ch := &Chat{cmd: cmd, stdin: stdin, opts: opts, w: w, c: newConvo(), subs: map[chan Event]struct{}{},
		lastData: time.Now(), epoch: strconv.FormatInt(time.Now().UnixNano(), 36), done: make(chan struct{}), drained: make(chan struct{})}
	if opts.Protocol != "acp" {
		// Claude names its mode only once the first prompt arrives; the launch flags already know it.
		ch.c.permMode = launchPermissionMode(argv)
		ch.c.autoPlan = launchFlag(argv, "--model") == "opusplan"
	}
	if opts.Protocol == "acp" {
		// The id is kept here as well as handed on, so a caller that was not ready to hear it can ask later.
		w := newACPWire(dir, opts.Session, func(id string) {
			ch.mu.Lock()
			ch.agentSession = id
			ch.mu.Unlock()
			if opts.OnSession != nil {
				opts.OnSession(id)
			}
		})
		w.model, w.onPromptError = opts.Model, opts.OnPromptError
		ch.w = w
	}
	cmd.Stderr = &lockedWriter{ch: ch}
	if opts.HistoryPath != "" {
		if msgs, totals := loadHistory(opts.HistoryPath); len(msgs) > 0 {
			ch.c.load(msgs, totals)
			// A restart must not hand the agent a new allowance.
			ch.asked = countAsked(msgs)
		}
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go ch.readLoop(stdout)
	go ch.wait()
	ch.mu.Lock()
	hello := ch.w.hello()
	ch.mu.Unlock()
	for _, line := range hello {
		_ = ch.write(line)
	}
	return ch, nil
}

// launchPermissionMode is the mode argv starts the agent in, or "" when it leaves the default.
func launchPermissionMode(argv []string) string { return launchFlag(argv, "--permission-mode") }

// launchFlag is the value argv gives flag, or "".
func launchFlag(argv []string, flag string) string {
	for i, a := range argv {
		if a == flag && i+1 < len(argv) {
			return argv[i+1]
		}
		if m, ok := strings.CutPrefix(a, flag+"="); ok {
			return m
		}
	}
	return ""
}

// planFirstLocked is what goes before a new message: for opusplan in Auto mode, the hidden
// switch into plan mode (see convo.planFirst). Callers hold ch.mu.
func (ch *Chat) planFirstLocked() []any {
	if _, ok := ch.w.(claudeWire); !ok {
		return nil
	}
	return ch.c.planFirst()
}

// lockedWriter keeps the last few KB of the agent's stderr, which explains most startup failures.
type lockedWriter struct{ ch *Chat }

func (w *lockedWriter) Write(b []byte) (int, error) {
	w.ch.mu.Lock()
	defer w.ch.mu.Unlock()
	w.ch.stderr.Write(b)
	if over := w.ch.stderr.Len() - 8<<10; over > 0 {
		w.ch.stderr.Next(over)
	}
	return len(b), nil
}

func (ch *Chat) readLoop(r io.Reader) {
	defer close(ch.drained)
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), maxLine)
	for sc.Scan() {
		line := sc.Bytes()
		if ch.opts.OnRateLimit != nil && bytes.Contains(line, []byte(`"rate_limit_event"`)) {
			ch.opts.OnRateLimit(append([]byte(nil), line...))
		}
		ch.mu.Lock()
		ch.lastData = time.Now()
		evs, replies := ch.w.apply(ch.c, line)
		evs, replies = ch.capQuestions(evs, replies)
		turnOver := false
		for _, e := range evs {
			if e.Type == EventStatus && e.Status == StatusIdle {
				turnOver = true
			}
		}
		ch.publishLocked(evs)
		var save []Message
		var totals Totals
		if turnOver && ch.opts.HistoryPath != "" {
			save, totals = ch.c.snapshot().Messages, ch.c.totals()
		}
		ch.mu.Unlock()
		for _, r := range replies {
			_ = ch.write(r)
		}
		if save != nil {
			SaveHistory(ch.opts.HistoryPath, save, totals)
		}
	}
}

// countAsked is how many AskUserQuestion calls a thread already holds.
func countAsked(msgs []Message) int {
	n := 0
	for _, m := range msgs {
		for _, p := range m.Parts {
			if p.Type == PartTool && p.Tool == askTool {
				n++
			}
		}
	}
	return n
}

// capQuestions enforces Options.QuestionCap where the request is recorded, with ch.mu held: a
// question past the cap is answered with a denial, dropped from the pending list and never
// published. It is a synchronous check, not an event subscriber, because subscribers can miss events.
func (ch *Chat) capQuestions(evs []Event, replies []any) ([]Event, []any) {
	if ch.opts.QuestionCap <= 0 {
		return evs, replies
	}
	var out []Event
	for _, e := range evs {
		if e.Type != EventPermission || e.Permission == nil || e.Permission.Tool != askTool {
			out = append(out, e)
			continue
		}
		ch.asked++
		if ch.asked <= ch.opts.QuestionCap {
			out = append(out, e)
			continue
		}
		reason := ch.opts.QuestionDenied
		if reason == "" {
			reason = "No more questions: decide yourself."
		}
		lines, err := ch.w.permission(ch.c, e.Permission.ID, false, reason)
		if err == nil {
			replies = append(replies, lines...)
		}
		ch.c.resolve(e.Permission.ID)
	}
	return out, replies
}

// publishLocked hands events to every subscriber. A subscriber that cannot keep
// up is dropped rather than left with a gap, and reattaches for a fresh snapshot.
func (ch *Chat) publishLocked(evs []Event) {
	for _, e := range evs {
		ch.seq++
		e.Seq, e.Epoch = ch.seq, ch.epoch
		for s := range ch.subs {
			select {
			case s <- e:
			default:
				delete(ch.subs, s)
				close(s)
			}
		}
	}
}

func (ch *Chat) wait() {
	err := ch.cmd.Wait()
	code := 0
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	select {
	case <-ch.drained:
	case <-time.After(500 * time.Millisecond):
	}
	ch.mu.Lock()
	ch.exited, ch.code = true, code
	evs := ch.c.setStatus(StatusIdle, nil)
	for _, p := range append([]Permission(nil), ch.c.perms...) {
		evs = append(evs, ch.c.resolve(p.ID)...)
	}
	// An agent that died before saying anything leaves its error on stderr: show it.
	if code != 0 && len(ch.c.messages) == 0 && ch.stderr.Len() > 0 {
		evs = append(evs, ch.c.msg(Message{ID: "e-exit", Role: RoleSystem, At: time.Now(),
			Parts: []Part{{Type: PartText, Text: oneLine(ch.stderr.String(), 600)}}}))
	}
	evs = append(evs, Event{Type: EventExit, Code: code})
	ch.publishLocked(evs)
	for s := range ch.subs {
		close(s)
	}
	ch.subs = map[chan Event]struct{}{}
	var save []Message
	var totals Totals
	if ch.opts.HistoryPath != "" {
		save, totals = ch.c.snapshot().Messages, ch.c.totals()
	}
	ch.mu.Unlock()
	if save != nil {
		SaveHistory(ch.opts.HistoryPath, save, totals)
	}
	close(ch.done)
}

// write sends one JSON line to the agent.
func (ch *Chat) write(v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if ex, _ := ch.Exited(); ex {
		return ErrExited
	}
	ch.wmu.Lock()
	defer ch.wmu.Unlock()
	if _, err := ch.stdin.Write(append(b, '\n')); err != nil {
		return ErrExited
	}
	return nil
}

// Send adds the user's message to the thread and hands it to the agent. The
// agent queues a message sent while it is still working.
func (ch *Chat) Send(text string) error {
	if text == "" {
		return errors.New("empty message")
	}
	if ex, _ := ch.Exited(); ex {
		return ErrExited
	}
	ch.mu.Lock()
	first := ch.planFirstLocked()
	evs, lines := ch.w.prompt(ch.c, text)
	evs = append(evs, ch.c.setStatus(StatusWorking, nil)...)
	ch.publishLocked(evs)
	ch.mu.Unlock()
	return ch.writeAll(append(first, lines...))
}

// SendAs is Send for a message that does not come from the owner. The message carries its
// source (manager, worker, reviewer or system) in the thread and starts with a visible tag such as
// "[from manager]", because a thread rebuilt from the agent's transcript loses the field.
// Source "owner" or "" behaves like Send. It returns the id of the message added to the thread.
func (ch *Chat) SendAs(text, source string) (string, error) {
	if strings.TrimSpace(text) == "" {
		return "", errors.New("empty message")
	}
	switch source {
	case "", SourceOwner:
		source = ""
	case SourceManager, SourceWorker, SourceReviewer, SourceSystem:
		text = "[from " + source + "] " + text
	default:
		return "", fmt.Errorf("unknown message source %q", source)
	}
	if ex, _ := ch.Exited(); ex {
		return "", ErrExited
	}
	ch.mu.Lock()
	first := ch.planFirstLocked()
	ch.c.nextSource = source
	evs, lines := ch.w.prompt(ch.c, text)
	ch.c.nextSource = ""
	msgID := ""
	for _, e := range evs {
		if e.Message != nil && e.Message.Role == RoleUser {
			msgID = e.Message.ID
			break
		}
	}
	evs = append(evs, ch.c.setStatus(StatusWorking, nil)...)
	ch.publishLocked(evs)
	ch.mu.Unlock()
	return msgID, ch.writeAll(append(first, lines...))
}

// attachWire is a wire that can hand an agent images and files along with the words.
type attachWire interface {
	promptAttached(c *convo, text string, atts []Attachment) ([]Event, []any)
}

// SendAttached is Send with files: images the agent can see and other files it can open.
func (ch *Chat) SendAttached(text string, atts []Attachment) error {
	if len(atts) == 0 {
		return ch.Send(text)
	}
	if ex, _ := ch.Exited(); ex {
		return ErrExited
	}
	ch.mu.Lock()
	first := ch.planFirstLocked()
	var evs []Event
	var lines []any
	if aw, ok := ch.w.(attachWire); ok {
		evs, lines = aw.promptAttached(ch.c, text, atts)
	} else {
		// An agent without a way to take them is told where they are.
		evs, lines = ch.w.prompt(ch.c, withPaths(text, atts))
	}
	evs = append(evs, ch.c.setStatus(StatusWorking, nil)...)
	ch.publishLocked(evs)
	ch.mu.Unlock()
	return ch.writeAll(append(first, lines...))
}

// retryWire is a wire that can take a message the thread does not show as a new one.
type retryWire interface {
	retry(text string) []any
}

// Retry sends text to the agent again, as a prompt the thread does not show as a new message: the
// thread already has the user's message, and the agent is only being asked once more. A message
// sent before the agent is ready waits for it, as Send's does.
func (ch *Chat) Retry(text string) error {
	if text == "" {
		return errors.New("empty message")
	}
	rw, ok := ch.w.(retryWire)
	if !ok {
		return errors.New("this agent cannot take a message without a new one in the thread")
	}
	if ex, _ := ch.Exited(); ex {
		return ErrExited
	}
	ch.mu.Lock()
	lines := rw.retry(text)
	ch.publishLocked(ch.c.setStatus(StatusWorking, nil))
	ch.mu.Unlock()
	return ch.writeAll(lines)
}

// PermissionModes are the ways a Claude conversation can decide whether to ask before a tool runs.
var PermissionModes = []string{"default", "acceptEdits", "plan", "auto"}

// SetPermissionMode changes how the agent decides whether to ask, mid-conversation. Only Claude
// can do this.
func (ch *Chat) SetPermissionMode(mode string) error {
	valid := false
	for _, m := range PermissionModes {
		valid = valid || m == mode
	}
	if !valid {
		return fmt.Errorf("unknown permission mode %q", mode)
	}
	cw, ok := ch.w.(claudeWire)
	if !ok {
		return errors.New("this agent has no permission modes to switch")
	}
	if ex, _ := ch.Exited(); ex {
		return ErrExited
	}
	ch.mu.Lock()
	ch.c.permMode = mode
	ch.c.hiddenPlan = false // the user's own choice replaces the hidden plan mode
	ch.publishLocked([]Event{{Type: EventInfo, Model: ch.c.model, PermissionMode: mode}})
	lines := cw.setPermissionMode(mode)
	ch.mu.Unlock()
	return ch.writeAll(lines)
}

// writeAll sends several lines, stopping at the first that fails.
func (ch *Chat) writeAll(lines []any) error {
	for _, l := range lines {
		if err := ch.write(l); err != nil {
			return err
		}
	}
	return nil
}

// Interrupt stops the turn in progress; the conversation stays open.
func (ch *Chat) Interrupt() error {
	ch.mu.Lock()
	lines := ch.w.interrupt()
	ch.mu.Unlock()
	return ch.writeAll(lines)
}

// Respond answers a permission request.
func (ch *Chat) Respond(id string, allow bool, reason string) error {
	ch.mu.Lock()
	known := false
	for _, p := range ch.c.perms {
		known = known || p.ID == id
	}
	if !known {
		ch.mu.Unlock()
		return fmt.Errorf("no pending request %q", id)
	}
	lines, err := ch.w.permission(ch.c, id, allow, reason)
	ch.mu.Unlock()
	if err != nil {
		return err
	}
	werr := ch.writeAll(lines)
	ch.mu.Lock()
	ch.publishLocked(ch.c.resolve(id))
	ch.mu.Unlock()
	return werr
}

// Answer replies to a question the agent asked (see Permission.Questions) with
// the user's answers, keyed by the question's text. A question with several
// choices takes them joined with a comma, as Claude expects.
func (ch *Chat) Answer(id string, answers map[string]string) error {
	if len(answers) == 0 {
		return errors.New("no answers")
	}
	if !ch.w.canAnswerQuestions() {
		return errors.New("this agent does not ask questions this way")
	}
	ch.mu.Lock()
	var pending *Permission
	for i := range ch.c.perms {
		if ch.c.perms[i].ID == id {
			p := ch.c.perms[i]
			pending = &p
		}
	}
	input := ch.c.permInput[id]
	ch.mu.Unlock()
	if pending == nil {
		return fmt.Errorf("no pending request %q", id)
	}
	if len(pending.Questions) == 0 {
		return fmt.Errorf("request %q is not a question", id)
	}
	for _, q := range pending.Questions {
		if strings.TrimSpace(answers[q.Question]) == "" {
			return fmt.Errorf("no answer to %q", q.Question)
		}
	}
	fields := map[string]json.RawMessage{}
	if json.Unmarshal(input, &fields) != nil {
		fields = map[string]json.RawMessage{}
	}
	raw, err := json.Marshal(answers)
	if err != nil {
		return err
	}
	fields["answers"] = raw
	updated, err := json.Marshal(fields)
	if err != nil {
		return err
	}
	err = ch.write(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": id, "response": map[string]any{
			"behavior": "allow", "updatedInput": json.RawMessage(updated)}}})
	ch.mu.Lock()
	ch.publishLocked(ch.c.resolve(id))
	ch.mu.Unlock()
	return err
}

// Attach returns the conversation as it is now and a stream of what follows,
// taken together so nothing falls between the two. The stream closes when the
// agent exits or the subscriber falls behind.
func (ch *Chat) Attach() (Snapshot, <-chan Event, func()) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	snap := ch.c.snapshot()
	snap.Exited, snap.Code, snap.Seq, snap.Epoch = ch.exited, ch.code, ch.seq, ch.epoch
	s := make(chan Event, 512)
	if ch.exited {
		close(s)
		return snap, s, func() {}
	}
	ch.subs[s] = struct{}{}
	return snap, s, func() {
		ch.mu.Lock()
		defer ch.mu.Unlock()
		if _, ok := ch.subs[s]; ok {
			delete(ch.subs, s)
			close(s)
		}
	}
}

// Snapshot is the conversation as it is now.
func (ch *Chat) Snapshot() Snapshot {
	snap, _, unsub := ch.Attach()
	unsub()
	return snap
}

// Status is idle or working.
func (ch *Chat) Status() string {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return ch.c.status
}

// Progress is how far the agent is through its own task list, or nil when it keeps none.
func (ch *Chat) Progress() *Progress {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return ch.c.tasks.progress()
}

// Waiting reports whether a tool call is waiting for an answer.
func (ch *Chat) Waiting() bool {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return len(ch.c.perms) > 0
}

// LastData is when the agent last printed anything.
func (ch *Chat) LastData() time.Time {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return ch.lastData
}

// Exited reports whether the agent has ended and with what code.
func (ch *Chat) Exited() (bool, int) {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return ch.exited, ch.code
}

// Tail is the end of what the agent said and printed to stderr, as plain text,
// for explaining why it stopped.
func (ch *Chat) Tail(n int) string {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	var sb strings.Builder
	for _, m := range ch.c.messages {
		for _, p := range m.Parts {
			if p.Type == PartText && m.Role != RoleUser && p.Text != "" {
				sb.WriteString(p.Text)
				sb.WriteByte('\n')
			}
		}
	}
	sb.WriteString(ch.stderr.String())
	s := sb.String()
	if len(s) > n {
		s = s[len(s)-n:]
	}
	return s
}

// Transcript is the thread as plain text for handing the work to another agent:
// who said what, with each tool call as one line. It keeps the last n bytes.
func (ch *Chat) Transcript(n int) string {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return transcriptOf(ch.c.messages, n)
}

// TranscriptOf is Transcript for a thread read back from disk.
func TranscriptOf(msgs []Message, n int) string { return transcriptOf(msgs, n) }

func transcriptOf(msgs []Message, n int) string {
	var sb strings.Builder
	for _, m := range msgs {
		who := "Agent"
		switch m.Role {
		case RoleUser:
			who = "User"
		case RoleSystem:
			continue
		}
		for _, p := range m.Parts {
			switch p.Type {
			case PartText:
				if strings.TrimSpace(p.Text) != "" {
					sb.WriteString(who + ": " + strings.TrimSpace(p.Text) + "\n\n")
				}
			case PartImage, PartFile:
				sb.WriteString(who + " attached " + p.Name + "\n\n")
			case PartTool:
				line := p.Tool
				if p.Summary != "" {
					line += ": " + p.Summary
				}
				sb.WriteString("[tool " + oneLine(line, 200) + "]\n")
			}
		}
	}
	s := sb.String()
	if len(s) > n {
		s = "…" + s[len(s)-n:]
	}
	return s
}

// LoadThread reads a saved thread.
func LoadThread(path string) []Message {
	msgs, _ := loadHistory(path)
	return msgs
}

// AgentSession is the id the agent gave its conversation, or "" before it has one or for an agent that
// keeps the id it was told.
func (ch *Chat) AgentSession() string {
	ch.mu.Lock()
	defer ch.mu.Unlock()
	return ch.agentSession
}

// Done is closed once the agent has exited and its last events are out.
func (ch *Chat) Done() <-chan struct{} { return ch.done }

// Kill ends the agent: hang up its process group, then force it two seconds later.
func (ch *Chat) Kill() error {
	if ch.cmd.Process == nil {
		return nil
	}
	if ex, _ := ch.Exited(); ex {
		return nil
	}
	pid := ch.cmd.Process.Pid
	_ = ch.stdin.Close()
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		_ = ch.cmd.Process.Signal(syscall.SIGTERM)
	}
	go func() {
		select {
		case <-ch.done:
		case <-time.After(2 * time.Second):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = ch.cmd.Process.Kill()
		}
	}()
	return nil
}

type history struct {
	Messages []Message `json:"messages"`
	// Totals is flattened into the file so older files, which only had cost_usd, still load.
	Totals
}

func loadHistory(path string) ([]Message, Totals) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, Totals{}
	}
	var h history
	if json.Unmarshal(raw, &h) != nil {
		return nil, Totals{}
	}
	return h.Messages, h.Totals
}

// SaveHistory writes a thread to path through a temporary file so a crash never leaves half a conversation.
func SaveHistory(path string, msgs []Message, totals Totals) {
	raw, err := json.Marshal(history{Messages: msgs, Totals: totals})
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".chat-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(raw)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Chmod(tmp.Name(), 0o600) != nil || os.Rename(tmp.Name(), path) != nil {
		_ = os.Remove(tmp.Name())
	}
}
