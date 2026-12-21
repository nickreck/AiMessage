//go:build !windows

package procgroup

import (
	"os"
	"os/exec"
	"syscall"
)

func attr(cmd *exec.Cmd) *syscall.SysProcAttr {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	return cmd.SysProcAttr
}

// New puts cmd in its own process group when it starts.
func New(cmd *exec.Cmd) { attr(cmd).Setpgid = true }

// Detach starts cmd in a new session, so it outlives the terminal that started it.
func Detach(cmd *exec.Cmd) { attr(cmd).Setsid = true }

func signalGroup(p *os.Process, sig syscall.Signal) {
	if p == nil {
		return
	}
	if err := syscall.Kill(-p.Pid, sig); err != nil {
		_ = p.Signal(sig)
	}
}

// Hangup tells the group its terminal has gone (SIGHUP).
func Hangup(p *os.Process) { signalGroup(p, syscall.SIGHUP) }

// Terminate asks the group to exit (SIGTERM).
func Terminate(p *os.Process) { signalGroup(p, syscall.SIGTERM) }

// Kill force-kills the group and the process itself.
func Kill(p *os.Process) {
	if p == nil {
		return
	}
	_ = syscall.Kill(-p.Pid, syscall.SIGKILL)
	_ = p.Kill()
}

// KillGroup force-kills the group only, for exec.Cmd.Cancel.
func KillGroup(p *os.Process) error {
	if p == nil {
		return nil
	}
	return syscall.Kill(-p.Pid, syscall.SIGKILL)
}

// Redraw asks a terminal program to repaint (SIGWINCH to its group).
func Redraw(p *os.Process) { signalGroup(p, syscall.SIGWINCH) }
