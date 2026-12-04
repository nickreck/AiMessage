package supervisor

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/nickreck/agentctl/internal/shellquote"
)

type Spec struct {
	Name       string
	ScriptPath string
	Script     string
	LogPath    string
}

type Supervisor interface {
	Start(ctx context.Context, spec Spec) error
	Running(ctx context.Context, name string) (bool, error)
	Stop(ctx context.Context, name string) error
	Send(ctx context.Context, name, text string) error
}

func Script(worktree, exitPath string, args []string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = shellquote.Single(arg)
	}
	return "#!/bin/sh\n" +
		"cd " + shellquote.Single(worktree) + " || exit 125\n" +
		strings.Join(quoted, " ") + "\n" +
		"status=$?\n" +
		"echo \"$status\" > " + shellquote.Single(exitPath) + "\n" +
		"exit \"$status\"\n"
}

func StartCommands(name, script, logPath string) [][]string {
	return [][]string{
		{"tmux", "new-session", "-d", "-s", name, "sh", script},
		{"tmux", "pipe-pane", "-t", name, "-o", "cat >> " + shellquote.Single(logPath)},
	}
}

type Tmux struct{}

func (Tmux) Start(ctx context.Context, spec Spec) error {
	if _, err := exec.LookPath("tmux"); err != nil {
		return fmt.Errorf("tmux is not installed; brew install tmux")
	}
	if err := os.WriteFile(spec.ScriptPath, []byte(spec.Script), 0o755); err != nil {
		return err
	}
	for _, args := range StartCommands(spec.Name, spec.ScriptPath, spec.LogPath) {
		if err := run(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}

func (Tmux) Running(ctx context.Context, name string) (bool, error) {
	err := exec.CommandContext(ctx, "tmux", "has-session", "-t", name).Run()
	if err == nil {
		return true, nil
	}
	if _, ok := err.(*exec.ExitError); ok {
		return false, nil
	}
	return false, err
}

func (Tmux) Stop(ctx context.Context, name string) error {
	if err := run(ctx, "tmux", "kill-session", "-t", name); err != nil && !strings.Contains(err.Error(), "can't find session") {
		return err
	}
	return nil
}

func (Tmux) Send(ctx context.Context, name, text string) error {
	if err := run(ctx, "tmux", "send-keys", "-t", name, "-l", "--", text); err != nil {
		return err
	}
	return run(ctx, "tmux", "send-keys", "-t", name, "Enter")
}

func ReadExit(path string) (int, bool, error) {
	b, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		return 0, false, err
	}
	return n, true, nil
}

func run(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			return err
		}
		return fmt.Errorf("%s: %w", msg, err)
	}
	return nil
}
