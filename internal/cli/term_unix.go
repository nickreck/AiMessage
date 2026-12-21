//go:build !windows

package cli

import (
	"os"
	"os/signal"
	"syscall"
)

// watchResize calls resize whenever the terminal window changes size.
func watchResize(resize func()) (stop func()) {
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	go func() {
		for range winch {
			resize()
		}
	}()
	return func() { signal.Stop(winch); close(winch) }
}

// enableVT is a no-op: Unix terminals always speak VT sequences.
func enableVT() (restore func()) { return func() {} }
