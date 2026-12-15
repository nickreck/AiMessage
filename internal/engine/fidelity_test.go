package engine

import (
	"fmt"
	"strings"
	"testing"
)

// roundTrip feeds input to a screen, replays it into a fresh screen of the same
// size, and returns both renderings.
func roundTrip(t *testing.T, cols, rows int, input string) (want, got string, src, dst *screen) {
	t.Helper()
	src = newScreen(cols, rows)
	t.Cleanup(src.close)
	src.write([]byte(input))
	dst = newScreen(cols, rows)
	t.Cleanup(dst.close)
	dst.write(src.replay())
	return src.em.Render(), dst.em.Render(), src, dst
}

func tuiSession(cols int) string {
	var b strings.Builder
	for i := 0; i < 80; i++ { // conversation that overflows into scrollback
		fmt.Fprintf(&b, "\x1b[1;32m●\x1b[0m line %d with \x1b[38;5;208mcolor\x1b[0m and 日本語 wide\r\n", i)
	}
	// A bordered input box and footer drawn by cursor addressing, then a partial
	// repaint of one cell, as Claude Code does.
	b.WriteString("\x1b[?2004h")
	b.WriteString("\x1b[20;1H\x1b[2K╭" + strings.Repeat("─", cols-2) + "╮")
	b.WriteString("\x1b[21;1H\x1b[2K│ > hello\x1b[" + fmt.Sprint(cols) + "G│")
	b.WriteString("\x1b[22;1H\x1b[2K╰" + strings.Repeat("─", cols-2) + "╯")
	b.WriteString("\x1b[23;1H\x1b[2K\x1b[48;5;236m cost $0.12 \x1b[0m")
	b.WriteString("\x1b[23;10H7")
	b.WriteString("\x1b[21;11H")
	return b.String()
}

func TestReplayRoundTripsATUISession(t *testing.T) {
	want, got, src, dst := roundTrip(t, 100, 24, tuiSession(100))
	if want != got {
		t.Fatalf("replayed screen differs\nwant:\n%s\n\ngot:\n%s", want, got)
	}
	if src.em.CursorPosition() != dst.em.CursorPosition() {
		t.Fatalf("cursor %v != %v", src.em.CursorPosition(), dst.em.CursorPosition())
	}
	if len(src.em.Scrollback().Lines()) != len(dst.em.Scrollback().Lines()) {
		t.Fatalf("scrollback %d != %d", len(src.em.Scrollback().Lines()), len(dst.em.Scrollback().Lines()))
	}
}

func TestReplayRoundTripsAfterShrinkingAndGrowing(t *testing.T) {
	for _, size := range [][2]int{{60, 15}, {140, 40}, {100, 24}} {
		src := newScreen(100, 24)
		src.write([]byte(tuiSession(100)))
		src.resize(size[0], size[1])
		dst := newScreen(size[0], size[1])
		dst.write(src.replay())
		if src.em.Render() != dst.em.Render() {
			t.Errorf("%v: replay differs\nwant:\n%s\n\ngot:\n%s", size, src.em.Render(), dst.em.Render())
		}
		src.close()
		dst.close()
	}
}

// A viewer that is switched to the alternate screen after the rows were drawn
// shows the blank alternate buffer, so the switch has to come first.
func TestReplayEntersTheAlternateScreenBeforeDrawingRows(t *testing.T) {
	s := newScreen(40, 10)
	defer s.close()
	s.write([]byte("\x1b[?1049h\x1b[H\x1b[2Jhello alt\r\nsecond row\x1b[?2004h"))
	out := string(s.replay())
	enter := strings.Index(out, "\x1b[?1049h")
	text := strings.Index(out, "hello alt")
	if enter < 0 || text < 0 || enter > text {
		t.Fatalf("alt screen enabled at %d, rows drawn at %d: %q", enter, text, out)
	}
	if strings.Count(out, "\x1b[?1049h") != 1 {
		t.Fatalf("alt screen enabled more than once: %q", out)
	}
	if !strings.Contains(out[text:], "\x1b[?2004h") {
		t.Fatalf("other modes must still follow the rows: %q", out)
	}
}
