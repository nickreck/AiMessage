//go:build windows

package cli

import (
	"os"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/term"
)

// watchResize polls the console size, since Windows has no SIGWINCH.
func watchResize(resize func()) (stop func()) {
	done := make(chan struct{})
	go func() {
		cols, rows, _ := term.GetSize(int(os.Stdout.Fd()))
		t := time.NewTicker(250 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				c, r, err := term.GetSize(int(os.Stdout.Fd()))
				if err == nil && (c != cols || r != rows) {
					cols, rows = c, r
					resize()
				}
			}
		}
	}()
	return func() { close(done) }
}

// enableVT turns on VT sequence handling for the console's output, which the
// agents' screens are drawn with. Windows Terminal has it on already; the old
// console host does not.
func enableVT() (restore func()) {
	h := windows.Handle(os.Stdout.Fd())
	var mode uint32
	if err := windows.GetConsoleMode(h, &mode); err != nil {
		return func() {}
	}
	if err := windows.SetConsoleMode(h, mode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING|windows.DISABLE_NEWLINE_AUTO_RETURN); err != nil {
		return func() {}
	}
	return func() { _ = windows.SetConsoleMode(h, mode) }
}
