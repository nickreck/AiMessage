package engine

import (
	"bytes"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

func TestTrimRingStartsOnLineBoundary(t *testing.T) {
	line := append(bytes.Repeat([]byte("x"), 99), '\n')
	ring := bytes.Repeat(line, (ringCap/len(line))+50)
	got := trimRing(ring)
	if len(got) > ringCap {
		t.Fatalf("trimmed ring is %d bytes, over the cap %d", len(got), ringCap)
	}
	if !bytes.HasPrefix(got, line) {
		t.Fatalf("trimmed ring does not start at a line start: %q", got[:20])
	}
}

func TestAttachDetachesSlowSubscriberInsteadOfDroppingOutput(t *testing.T) {
	p := &Proc{subs: map[chan []byte]struct{}{}}
	p.ring = []byte("old")
	snap, ch, unsub := p.Attach()
	defer unsub()
	if string(snap) != "old" {
		t.Fatalf("snapshot = %q", snap)
	}
	// Nobody reads ch; overflow its buffer.
	for i := 0; i < cap(ch)+1; i++ {
		p.publish([]byte("x"))
	}
	n := 0
	for range ch {
		n++
	}
	if n != cap(ch) {
		t.Fatalf("read %d chunks before close, want %d", n, cap(ch))
	}
}

// replayInto plays a replay into a fresh emulator of the same size, the way a
// viewer's terminal would, and returns what it shows.
func replayInto(t *testing.T, replay []byte, cols, rows int) *screen {
	t.Helper()
	s := newScreen(cols, rows)
	t.Cleanup(s.close)
	s.write([]byte("\x1bc"))
	s.write(replay)
	return s
}

func TestReplayKeepsScreenOnceTheRingHasTrimmedItsPaint(t *testing.T) {
	const cols, rows = 60, 12
	p := &Proc{subs: map[chan []byte]struct{}{}, scr: newScreen(cols, rows)}
	t.Cleanup(p.scr.close)
	// Paint a footer once, then update only its digits, like Claude Code does.
	p.publish([]byte("\x1b[12;1H$ footer cost \x1b[1m$0.10\x1b[0m"))
	// Plenty of output so the ring forgets the first paint.
	for i := 0; i < ringCap/40+500; i++ {
		p.publish([]byte("\x1b[1;1Hline of output that scrolls past\r\n"))
	}
	p.publish([]byte("\x1b[12;1H$ footer cost \x1b[1m$0.11\x1b[0m"))
	p.publish([]byte("\x1b[12;19H2"))
	if bytes.Contains(p.ring, []byte("$0.10")) {
		t.Fatal("test is not exercising a trimmed ring: the first paint is still in it")
	}
	snap, _, unsub := p.Attach()
	defer unsub()
	got := replayInto(t, snap, cols, rows)
	if want, have := p.scr.em.String(), got.em.String(); want != have {
		t.Fatalf("replayed screen differs:\nwant %q\nhave %q", want, have)
	}
	if !bytes.Contains([]byte(got.em.String()), []byte("$ footer cost $0.12")) {
		t.Fatalf("footer missing from replay: %q", got.em.String())
	}
}

func TestReplayKeepsHistoryCursorAndModes(t *testing.T) {
	const cols, rows = 40, 6
	p := &Proc{subs: map[chan []byte]struct{}{}, scr: newScreen(cols, rows)}
	t.Cleanup(p.scr.close)
	p.publish([]byte("\x1b[?2004h\x1b[?25l"))
	for i := 0; i < 20; i++ {
		p.publish([]byte("history " + string(rune('a'+i)) + "\r\n"))
	}
	p.publish([]byte("\x1b[31mred\x1b[0m\x1b[3;5H"))
	snap, _, unsub := p.Attach()
	defer unsub()
	got := replayInto(t, snap, cols, rows)
	if got.em.ScrollbackLen() != p.scr.em.ScrollbackLen() || got.em.ScrollbackLen() == 0 {
		t.Fatalf("scrollback = %d, want %d", got.em.ScrollbackLen(), p.scr.em.ScrollbackLen())
	}
	if got.em.CursorPosition() != p.scr.em.CursorPosition() {
		t.Fatalf("cursor = %v, want %v", got.em.CursorPosition(), p.scr.em.CursorPosition())
	}
	if !got.em.CursorHidden() || !got.modes[ansi.ModeBracketedPaste] {
		t.Fatalf("cursor hidden = %v, modes = %v (want %v)", got.em.CursorHidden(), got.modes, p.scr.modes)
	}
	if want, have := p.scr.em.Render(), got.em.Render(); want != have {
		t.Fatalf("styled screen differs:\nwant %q\nhave %q", want, have)
	}
}

func TestReplayAfterResizeIsDrawnAtTheNewSize(t *testing.T) {
	s := newScreen(80, 24)
	defer s.close()
	s.write([]byte("hello\r\nworld"))
	s.resize(40, 10)
	em := newScreen(40, 10)
	defer em.close()
	em.write(s.replay())
	if got := s.em.Height(); got != 10 {
		t.Fatalf("height = %d, want 10", got)
	}
	if !strings.Contains(em.em.Render(), "world") {
		t.Fatalf("replayed screen lost its text: %q", em.em.Render())
	}
}
