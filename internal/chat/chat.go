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
}

// Chat is one running agent conversation.
type Chat struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	opts  Options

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
	ch := &Chat{cmd: cmd, stdin: stdin, opts: opts, c: newConvo(), subs: map[chan Event]struct{}{},
		lastData: time.Now(), epoch: strconv.FormatInt(time.Now().UnixNano(), 36), done: make(chan struct{}), drained: make(chan struct{})}
	cmd.Stderr = &lockedWriter{ch: ch}
	if opts.HistoryPath != "" {
		if msgs, totals := loadHistory(opts.HistoryPath); len(msgs) > 0 {
			ch.c.load(msgs, totals)
		}
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	go ch.readLoop(stdout)
	go ch.wait()
	return ch, nil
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
		ch.mu.Lock()
		ch.lastData = time.Now()
		evs := ch.c.apply(line)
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
		if save != nil {
			SaveHistory(ch.opts.HistoryPath, save, totals)
		}
	}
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
	ev := ch.c.userSent(text)
	evs := append([]Event{ev}, ch.c.setStatus(StatusWorking, nil)...)
	ch.publishLocked(evs)
	ch.mu.Unlock()
	return ch.write(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": text}})
}

// Interrupt stops the turn in progress; the conversation stays open.
func (ch *Chat) Interrupt() error {
	return ch.write(map[string]any{"type": "control_request", "request_id": fmt.Sprintf("int-%d", time.Now().UnixNano()),
		"request": map[string]any{"subtype": "interrupt"}})
}

// Respond answers a permission request.
func (ch *Chat) Respond(id string, allow bool, reason string) error {
	ch.mu.Lock()
	known := false
	for _, p := range ch.c.perms {
		known = known || p.ID == id
	}
	input := ch.c.permInput[id]
	ch.mu.Unlock()
	if !known {
		return fmt.Errorf("no pending request %q", id)
	}
	reply := map[string]any{"behavior": "deny", "message": reason}
	if reason == "" {
		reply["message"] = "The user denied this tool call."
	}
	if allow {
		if !json.Valid(input) {
			input = json.RawMessage("{}")
		}
		reply = map[string]any{"behavior": "allow", "updatedInput": input}
	}
	err := ch.write(map[string]any{"type": "control_response", "response": map[string]any{
		"subtype": "success", "request_id": id, "response": reply}})
	ch.mu.Lock()
	ch.publishLocked(ch.c.resolve(id))
	ch.mu.Unlock()
	return err
}

// Answer replies to a question the agent asked (see Permission.Questions) with
// the user's answers, keyed by the question's text. A question with several
// choices takes them joined with a comma, as Claude expects.
func (ch *Chat) Answer(id string, answers map[string]string) error {
	if len(answers) == 0 {
		return errors.New("no answers")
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
