// Package headless runs one non-interactive agent turn.
package headless

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Run asks Claude or Grok for a single text answer on the tool's default model.
func Run(tool, bin, prompt string, timeout time.Duration) (string, error) {
	return RunModel(tool, bin, "", prompt, timeout)
}

// RunModel is Run on a chosen model; an empty model uses the tool's default.
func RunModel(tool, bin, model, prompt string, timeout time.Duration) (string, error) {
	return RunModelContext(context.Background(), tool, bin, model, prompt, timeout)
}

// RunModelContext is RunModel that also stops, killing the child, when ctx is cancelled.
func RunModelContext(parent context.Context, tool, bin, model, prompt string, timeout time.Duration) (string, error) {
	if bin == "" {
		return "", fmt.Errorf("%s is not available", tool)
	}
	if timeout <= 0 {
		timeout = 45 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	var cmd *exec.Cmd
	switch tool {
	case "claude":
		args := []string{"-p", prompt, "--output-format", "text"}
		if model != "" {
			args = append(args, "--model", model)
		}
		cmd = exec.CommandContext(ctx, bin, args...)
	case "grok":
		args := []string{"-p", prompt}
		if model != "" {
			args = append(args, "--model", model)
		}
		cmd = exec.CommandContext(ctx, bin, args...)
	default:
		return "", fmt.Errorf("unknown tool %q", tool)
	}
	// Kill the whole process group on timeout or cancel: an agent that spawned helpers
	// would otherwise keep the output pipes open and Run would not return.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 2 * time.Second
	// The child must not report to guild as if it were a user session.
	cmd.Env = append(os.Environ(), "GUILD_CAPTURE=1", "GUILD_SESSION=")
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("%s: %s", tool, msg)
	}
	return strings.TrimSpace(stdout.String()), nil
}
