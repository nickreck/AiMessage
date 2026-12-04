package doctor

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

type Check struct {
	Name   string
	OK     bool
	Detail string
}

func Inspect(ctx context.Context) []Check {
	checks := []Check{
		look("git", "git", "--version"),
		look("tmux", "tmux", "-V"),
		look("gh", "gh", "--version"),
		look("lazygit", "lazygit", "--version"),
		look("nvim", "nvim", "--version"),
		look("claude", "claude", "--version"),
		look("grok", "grok", "--version"),
	}
	if path, err := exec.LookPath("gh"); err == nil {
		cmd := exec.CommandContext(ctx, path, "auth", "status")
		out, err := cmd.CombinedOutput()
		detail := firstLine(string(out))
		checks = append(checks, Check{Name: "gh auth", OK: err == nil, Detail: detail})
	}
	return checks
}

func look(name, bin string, args ...string) Check {
	path, err := exec.LookPath(bin)
	if err != nil {
		return Check{Name: name, Detail: "not installed"}
	}
	out, err := exec.Command(bin, args...).CombinedOutput()
	detail := firstLine(string(out))
	if detail == "" {
		detail = path
	}
	return Check{Name: name, OK: err == nil || len(out) > 0, Detail: detail}
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func Format(checks []Check) string {
	var b strings.Builder
	for _, check := range checks {
		state := "ok"
		if !check.OK {
			state = "missing"
		}
		fmt.Fprintf(&b, "%-10s %-8s %s\n", check.Name, state, check.Detail)
	}
	return b.String()
}
