//go:build windows

package procgroup

import (
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

func attr(cmd *exec.Cmd) *syscall.SysProcAttr {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	return cmd.SysProcAttr
}

// New starts cmd in a new process group, so a Ctrl+C meant for guild does not reach it.
func New(cmd *exec.Cmd) { attr(cmd).CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP }

// Detach starts cmd with a hidden console of its own, so it outlives the terminal that
// started it and the console programs it runs later (git, gh, agents) open no windows.
func Detach(cmd *exec.Cmd) {
	a := attr(cmd)
	a.CreationFlags |= windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW
	a.HideWindow = true
}

// killTree ends p and every process it started. Windows has no process-group
// signals, so taskkill walks the parent links.
func killTree(p *os.Process) error {
	if p == nil {
		return nil
	}
	c := exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(p.Pid))
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
	return c.Run()
}

// Hangup ends the tree: console programs cannot be asked to exit from outside.
func Hangup(p *os.Process) { _ = killTree(p) }

// Terminate ends the tree.
func Terminate(p *os.Process) { _ = killTree(p) }

// Kill force-kills the tree and the process itself.
func Kill(p *os.Process) {
	if p == nil {
		return
	}
	_ = killTree(p)
	_ = p.Kill()
}

// KillGroup force-kills the tree, for exec.Cmd.Cancel.
func KillGroup(p *os.Process) error { return killTree(p) }

// Redraw does nothing on Windows: a pseudoconsole repaints when it is resized.
func Redraw(p *os.Process) {}
