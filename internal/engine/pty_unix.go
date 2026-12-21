//go:build !windows

package engine

import (
	"os"
	"os/exec"

	"github.com/creack/pty"
)

type unixPTY struct{ *os.File }

func (t unixPTY) Resize(cols, rows int) error {
	return pty.Setsize(t.File, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
}

// startTerminal runs argv on a new PTY. The child gets the PTY as its
// controlling terminal and its own session, so signals reach its whole group.
func startTerminal(argv []string, dir string, env []string, cols, rows int) (terminal, *os.Process, func() int, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)})
	if err != nil {
		return nil, nil, nil, err
	}
	wait := func() int {
		err := cmd.Wait()
		if err == nil {
			return 0
		}
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		}
		return 1
	}
	return unixPTY{f}, cmd.Process, wait, nil
}
