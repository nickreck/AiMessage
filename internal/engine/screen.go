package engine

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/vt"
)

// scrollbackLines is how much history the screen model keeps for a replay.
const scrollbackLines = 5000

// screen is a terminal emulator that follows the child's output, so a viewer
// that attaches later is sent the screen as it is now instead of the bytes that
// drew it. Replaying raw bytes loses whatever the ring has already trimmed, and
// apps like Claude Code repaint only the cells that changed, so the rest of a
// line, panel or footer would stay blank. It is guarded by Proc.mu.
type screen struct {
	em    *vt.SafeEmulator
	modes map[ansi.Mode]bool
	// broken is set if the emulator panicked on some input; the raw ring is
	// replayed instead from then on.
	broken bool
}

func newScreen(cols, rows int) *screen {
	s := &screen{em: vt.NewSafeEmulator(cols, rows), modes: map[ansi.Mode]bool{}}
	s.em.SetScrollbackSize(scrollbackLines)
	s.em.SetCallbacks(vt.Callbacks{
		EnableMode:  func(m ansi.Mode) { s.modes[m] = true },
		DisableMode: func(m ansi.Mode) { delete(s.modes, m) },
	})
	// The emulator answers terminal queries on a pipe nobody should read from:
	// the viewer's own terminal answers them. Drain it so writes never block.
	go func() { _, _ = io.Copy(io.Discard, s.em) }()
	return s
}

func (s *screen) write(p []byte) {
	if s.broken {
		return
	}
	defer func() {
		if recover() != nil {
			s.broken = true
		}
	}()
	_, _ = s.em.Write(p)
}

func (s *screen) resize(cols, rows int) { s.em.Resize(cols, rows) }

func (s *screen) close() { _ = s.em.Close() }

// replay is the bytes that make a fresh terminal of the screen's size show
// what this one shows: the history, the visible rows, the cursor and the modes
// the app turned on.
func (s *screen) replay() []byte {
	var b strings.Builder
	b.WriteString("\x1b[0m")
	for _, line := range s.em.Scrollback().Lines() {
		b.WriteString(line.Render())
		b.WriteString("\x1b[0m\r\n")
	}
	// An app on the alternate screen (Claude Code is) drew its rows there. Enter
	// that screen before drawing them: a viewer that is switched to it afterwards
	// shows the blank alternate buffer, with only the cursor in the right place.
	var alt, modes []string
	for m := range s.modes {
		if isAltScreen(m) {
			alt = append(alt, ansi.SetMode(m))
		} else {
			modes = append(modes, ansi.SetMode(m))
		}
	}
	sort.Strings(alt)
	for _, m := range alt {
		b.WriteString(m)
	}
	if len(alt) > 0 {
		b.WriteString("\x1b[H\x1b[2J")
	}
	rows := strings.Split(s.em.Render(), "\n")
	for len(rows) < s.em.Height() {
		rows = append(rows, "")
	}
	rows = rows[:s.em.Height()]
	for i, row := range rows {
		if i > 0 {
			b.WriteString("\r\n")
		}
		b.WriteString(row)
		b.WriteString("\x1b[0m")
	}
	pos := s.em.CursorPosition()
	fmt.Fprintf(&b, "\x1b[%d;%dH", pos.Y+1, pos.X+1)
	if s.em.CursorHidden() {
		b.WriteString("\x1b[?25l")
	}
	sort.Strings(modes)
	for _, m := range modes {
		b.WriteString(m)
	}
	return []byte(b.String())
}

// isAltScreen reports whether m switches to the alternate screen buffer.
func isAltScreen(m ansi.Mode) bool {
	switch m.Mode() {
	case 47, 1047, 1049:
		return true
	}
	return false
}
