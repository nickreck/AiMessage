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
	Title      string
	Width      int
	Height     int
}

type Supervisor interface {
	Start(ctx context.Context, spec Spec) error
	Running(ctx context.Context, name string) (bool, error)
	Stop(ctx context.Context, name string) error
	Send(ctx context.Context, name, text string) error
	Capture(ctx context.Context, name string) (string, error)
	Resize(ctx context.Context, name string, width, height int) error
	Title(ctx context.Context, name string) (string, error)
}

// Theme is the outer terminal's light or dark appearance. FG and BG are the
// detected terminal colors. The status bar uses Palette so an attached
// session matches agentctl instead of a default tmux bar.
type Theme struct {
	Dark bool
	FG   string
	BG   string
}

func (t Theme) colorFGBG() string {
	if t.Dark {
		return "15;0"
	}
	return "0;15"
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

// StartCommands creates the session. The pane keeps the terminal's own
// background, same as the rest of agentctl. The status bar and pane borders
// use the app palette.
func StartCommands(spec Spec, theme Theme) [][]string {
	name := spec.Name
	newSession := []string{"tmux", "new-session", "-d", "-s", name}
	if spec.Width > 0 && spec.Height > 0 {
		newSession = append(newSession, "-x", strconv.Itoa(spec.Width), "-y", strconv.Itoa(spec.Height))
	}
	newSession = append(newSession,
		"-e", "COLORTERM=truecolor",
		"-e", "COLORFGBG="+theme.colorFGBG(),
	)
	if program := os.Getenv("TERM_PROGRAM"); program != "" {
		newSession = append(newSession, "-e", "TERM_PROGRAM="+program)
	}
	newSession = append(newSession, "sh", spec.ScriptPath)

	title := spec.Title
	if title == "" {
		title = name
	}
	cmds := [][]string{
		newSession,
		{"tmux", "pipe-pane", "-t", name, "-o", "cat >> " + shellquote.Single(spec.LogPath)},
	}
	return append(cmds, ChromeCommands(name, title, theme)...)
}

// ChromeCommands restyles a session that is already running.
func ChromeCommands(name, title string, theme Theme) [][]string {
	if title == "" {
		title = name
	}
	p := theme.Palette()
	bar := "bg=" + p.Bar + ",fg=" + p.Muted
	return [][]string{
		{"tmux", "set-option", "-t", name, "status", "on"},
		{"tmux", "set-option", "-t", name, "status-position", "bottom"},
		{"tmux", "set-option", "-t", name, "status-style", bar},
		{"tmux", "set-option", "-t", name, "status-left", p.statusLeft(title)},
		{"tmux", "set-option", "-t", name, "status-left-length", "80"},
		{"tmux", "set-option", "-t", name, "status-right", p.statusRight()},
		{"tmux", "set-option", "-t", name, "status-right-length", "40"},
		{"tmux", "set-option", "-t", name, "window-status-format", ""},
		{"tmux", "set-option", "-t", name, "window-status-current-format", ""},
		{"tmux", "set-option", "-t", name, "mouse", "on"},
		{"tmux", "set-option", "-t", name, "message-style", "bg=" + p.Bar + ",fg=" + p.Accent},
		{"tmux", "set-window-option", "-t", name, "pane-border-style", "fg=" + p.Faint},
		{"tmux", "set-window-option", "-t", name, "pane-active-border-style", "fg=" + p.Accent},
	}
}

// statusLeft is a tmux format. The style introducer keeps a single hash.
// A hash inside a color is doubled so tmux does not treat it as a format.
func (p Palette) statusLeft(title string) string {
	return "#[" + tmuxFG(p.Accent) + ",bold] agentctl #[" + tmuxFG(p.Faint) + ",nobold] · #[" + tmuxFG(p.Muted) + "]" + escapeStatus(title) + " "
}

func (p Palette) statusRight() string {
	return "#[" + tmuxFG(p.Muted) + "]ctrl+b d returns "
}

func tmuxFG(hex string) string {
	return "fg=##" + strings.TrimPrefix(hex, "#")
}

func escapeStatus(s string) string {
	return strings.ReplaceAll(s, "#", "##")
}

type Tmux struct {
	Theme Theme
}

// Restyle applies the app chrome to a session that is already running.
func (t Tmux) Restyle(ctx context.Context, name, title string) error {
	return run(ctx, chain(ChromeCommands(name, title, t.Theme))...)
}

func (t Tmux) Start(ctx context.Context, spec Spec) error {
	if _, err := exec.LookPath("tmux"); err != nil {
		return fmt.Errorf("tmux is not installed; brew install tmux")
	}
	if err := os.WriteFile(spec.ScriptPath, []byte(spec.Script), 0o755); err != nil {
		return err
	}
	return run(ctx, chain(StartCommands(spec, t.Theme))...)
}

// chain joins tmux commands into one invocation so the options apply
// together with session creation.
func chain(cmds [][]string) []string {
	out := []string{"tmux"}
	for i, cmd := range cmds {
		if i > 0 {
			out = append(out, ";")
		}
		out = append(out, cmd[1:]...)
	}
	return out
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

// Title is the pane title the agent sets, such as "Working" or "Waiting for you".
func (Tmux) Title(ctx context.Context, name string) (string, error) {
	cmd := exec.CommandContext(ctx, "tmux", "display-message", "-p", "-t", name, "#{pane_title}")
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// Capture returns the visible pane with its colors, as the agent drew it.
func (Tmux) Capture(ctx context.Context, name string) (string, error) {
	cmd := exec.CommandContext(ctx, "tmux", "capture-pane", "-p", "-e", "-t", name)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(out), "\n"), nil
}

func (Tmux) Resize(ctx context.Context, name string, width, height int) error {
	if width < 20 || height < 5 {
		return nil
	}
	return run(ctx, "tmux", "resize-window", "-t", name, "-x", strconv.Itoa(width), "-y", strconv.Itoa(height))
}

// AttachCommand opens the session full screen in the current terminal.
func AttachCommand(name string) *exec.Cmd {
	return exec.Command("tmux", "attach-session", "-t", name)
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
