// Package engine runs a child process on a pseudoterminal and fans its
// output out to any number of attach viewers.
package engine

import (
	"bytes"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
)

const ringCap = 512 << 10

// Proc is one running terminal.
type Proc struct {
	mu       sync.Mutex
	ptmx     *os.File
	cmd      *exec.Cmd
	ring     []byte
	scr      *screen
	subs     map[chan []byte]struct{}
	exited   bool
	code     int
	lastData time.Time
	cols     int
	rows     int
	done     chan struct{}
	drained  chan struct{}
}

// Start launches argv[0] with the remaining arguments on a new PTY.
func Start(argv []string, dir string, env []string, cols, rows int) (*Proc, error) {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, err
	}
	p := &Proc{
		ptmx:     f,
		cmd:      cmd,
		subs:     map[chan []byte]struct{}{},
		lastData: time.Now(),
		cols:     cols,
		rows:     rows,
		done:     make(chan struct{}),
		drained:  make(chan struct{}),
		scr:      newScreen(cols, rows),
	}
	go p.readLoop()
	go p.wait()
	return p, nil
}

func (p *Proc) readLoop() {
	defer close(p.drained)
	buf := make([]byte, 32<<10)
	for {
		n, err := p.ptmx.Read(buf)
		if n > 0 {
			p.publish(append([]byte(nil), buf[:n]...))
		}
		if err != nil {
			return
		}
	}
}

// publish appends a chunk to the ring and hands it to every subscriber.
func (p *Proc) publish(chunk []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.ring = append(p.ring, chunk...)
	if len(p.ring) > ringCap {
		p.ring = trimRing(p.ring)
	}
	if p.scr != nil {
		p.scr.write(chunk)
	}
	p.lastData = time.Now()
	for ch := range p.subs {
		select {
		case ch <- chunk:
		default:
			// A slow reader must not silently lose bytes: a missing chunk
			// leaves the terminal drawing on a wrong screen. Detach it so
			// it reconnects and replays from the ring instead.
			delete(p.subs, ch)
			close(ch)
		}
	}
}

func (p *Proc) wait() {
	err := p.cmd.Wait()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			code = 1
		}
	}
	// A grandchild can keep the PTY open, so don't wait forever for EOF.
	select {
	case <-p.drained:
	case <-time.After(500 * time.Millisecond):
	}
	p.mu.Lock()
	p.exited = true
	p.code = code
	for ch := range p.subs {
		close(ch)
	}
	p.subs = map[chan []byte]struct{}{}
	p.mu.Unlock()
	_ = p.ptmx.Close()
	if p.scr != nil {
		p.scr.close()
	}
	close(p.done)
}

// Write sends input to the child.
func (p *Proc) Write(b []byte) error {
	if ex, _ := p.Exited(); ex {
		return os.ErrClosed
	}
	_, err := p.ptmx.Write(b)
	return err
}

// Resize changes the PTY size.
func (p *Proc) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 || cols > 1000 || rows > 1000 {
		return nil
	}
	p.mu.Lock()
	if p.exited || (p.cols == cols && p.rows == rows) {
		p.mu.Unlock()
		return nil
	}
	p.cols, p.rows = cols, rows
	if p.scr != nil {
		p.scr.resize(cols, rows)
	}
	p.mu.Unlock()
	return pty.Setsize(p.ptmx, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// Size returns the PTY size.
func (p *Proc) Size() (cols, rows int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cols, p.rows
}

// Redraw asks the child to repaint by sending SIGWINCH to its process group.
// A resize to the current size is a no-op for the kernel, so a client that
// attaches at the size the PTY already has would otherwise keep a replay that
// was drawn at the wrong size.
func (p *Proc) Redraw() {
	if p.cmd.Process == nil {
		return
	}
	if ex, _ := p.Exited(); ex {
		return
	}
	if err := syscall.Kill(-p.cmd.Process.Pid, syscall.SIGWINCH); err != nil {
		_ = p.cmd.Process.Signal(syscall.SIGWINCH)
	}
}

// Snapshot returns the retained scrollback.
func (p *Proc) Snapshot() []byte {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]byte(nil), p.ring...)
}

// LastData is when output last arrived.
func (p *Proc) LastData() time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.lastData
}

// Exited reports whether the child has exited and its code.
func (p *Proc) Exited() (bool, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.exited, p.code
}

// Done is closed after the child exits.
func (p *Proc) Done() <-chan struct{} { return p.done }

// trimRing keeps the newest ringCap bytes, starting at a line boundary so the
// replay never begins inside an escape sequence or a multi-byte character.
func trimRing(ring []byte) []byte {
	cut := len(ring) - ringCap
	if i := bytes.IndexByte(ring[cut:], '\n'); i >= 0 && i < 8<<10 {
		cut += i + 1
	}
	return append([]byte(nil), ring[cut:]...)
}

// Attach returns the screen as it is now, rendered by the emulator with its
// history, and a subscription to what follows, taken under one lock so no output falls between the two.
func (p *Proc) Attach() ([]byte, <-chan []byte, func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	snap := append([]byte(nil), p.ring...)
	if p.scr != nil && !p.scr.broken {
		snap = p.scr.replay()
	}
	ch, unsub := p.subscribeLocked()
	return snap, ch, unsub
}

// Subscribe receives subsequent output chunks. The returned function detaches.
// The channel is closed when the process exits.
func (p *Proc) Subscribe() (<-chan []byte, func()) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.subscribeLocked()
}

func (p *Proc) subscribeLocked() (<-chan []byte, func()) {
	ch := make(chan []byte, 256)
	if p.exited {
		close(ch)
		return ch, func() {}
	}
	p.subs[ch] = struct{}{}
	return ch, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if _, ok := p.subs[ch]; ok {
			delete(p.subs, ch)
			close(ch)
		}
	}
}

// Kill hangs up the child's process group, then force-kills it if it is
// still running two seconds later.
func (p *Proc) Kill() error {
	if p.cmd.Process == nil {
		return nil
	}
	if ex, _ := p.Exited(); ex {
		return nil
	}
	pid := p.cmd.Process.Pid
	if err := syscall.Kill(-pid, syscall.SIGHUP); err != nil {
		_ = p.cmd.Process.Signal(syscall.SIGHUP)
	}
	go func() {
		select {
		case <-p.done:
		case <-time.After(2 * time.Second):
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = p.cmd.Process.Kill()
		}
	}()
	return nil
}

// Tail returns the last n bytes of scrollback as text.
func (p *Proc) Tail(n int) string {
	b := p.Snapshot()
	if len(b) > n {
		b = b[len(b)-n:]
	}
	return string(b)
}
