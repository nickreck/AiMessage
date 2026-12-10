package doctor

import (
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/nickreck/agentctl/internal/provider"
	"github.com/nickreck/agentctl/internal/provider/claude"
	"github.com/nickreck/agentctl/internal/provider/cursoragent"
	"github.com/nickreck/agentctl/internal/provider/grok"
)

type Check struct {
	Name     string
	OK       bool
	Detail   string
	Required bool
	Group    string
	Install  []string
}

// Login is the sign-in state for a CLI that is installed.
type Login struct {
	Name    string
	Status  provider.AuthStatus
	Detail  string
	Command []string
}

func Inspect(ctx context.Context) []Check {
	checks := []Check{
		tool(ctx, "git", "git", []string{"--version"}, true, "", []string{"brew", "install", "git"}),
		tool(ctx, "tmux", "tmux", []string{"-V"}, true, "", []string{"brew", "install", "tmux"}),
		tool(ctx, "gh", "gh", []string{"--version"}, false, "", []string{"brew", "install", "gh"}),
		tool(ctx, "lazygit", "lazygit", []string{"--version"}, false, "", []string{"brew", "install", "lazygit"}),
		tool(ctx, "nvim", "nvim", []string{"--version"}, false, "", []string{"brew", "install", "neovim"}),
		tool(ctx, "claude", "claude", []string{"--version"}, false, "agent", []string{"brew", "install", "--cask", "claude-code"}),
		tool(ctx, "grok", "grok", []string{"--version"}, false, "agent", []string{"brew", "install", "--cask", "grok-build"}),
	}
	cursorBin, _ := cursoragent.Provider{}.Path()
	checks = append(checks, tool(ctx, "cursor-agent", cursorBin, []string{"--version"}, false, "agent",
		[]string{"bash", "-c", "curl https://cursor.com/install -fsS | bash"}))
	if path, err := exec.LookPath("gh"); err == nil {
		cmd := exec.CommandContext(ctx, path, "auth", "status")
		out, err := cmd.CombinedOutput()
		detail := firstLine(string(out))
		checks = append(checks, Check{Name: "gh auth", OK: err == nil, Detail: detail})
	}
	return checks
}

// Logins reports sign-in state for the agent CLIs and gh when those binaries exist.
func Logins(ctx context.Context) []Login {
	var out []Login
	if _, err := exec.LookPath("gh"); err == nil {
		cmd := exec.CommandContext(ctx, "gh", "auth", "status")
		raw, err := cmd.CombinedOutput()
		status := provider.AuthLoggedIn
		if err != nil {
			status = provider.AuthLoggedOut
		}
		out = append(out, Login{Name: "gh", Status: status, Detail: firstLine(string(raw)), Command: []string{"gh", "auth", "login"}})
	}
	if login, ok := providerLogin(ctx, "Claude Code", claude.Provider{}); ok {
		out = append(out, login)
	}
	if login, ok := providerLogin(ctx, "Grok Build", grok.Provider{}); ok {
		out = append(out, login)
	}
	if login, ok := providerLogin(ctx, "Cursor Agent", cursoragent.Provider{}); ok {
		out = append(out, login)
	}
	return out
}

func providerLogin(ctx context.Context, name string, p interface {
	Auth(context.Context) (provider.AuthResult, error)
}) (Login, bool) {
	auth, err := p.Auth(ctx)
	if err != nil || auth.Status == provider.AuthMissing {
		return Login{}, false
	}
	return Login{Name: name, Status: auth.Status, Detail: auth.Detail, Command: auth.Login}, true
}

// Ready reports whether required tools are present. Git and tmux are required,
// and at least one agent CLI in the "agent" group must be installed.
func Ready(checks []Check) (bool, []string) {
	var missing []string
	agentSeen := false
	agentOK := false
	for _, check := range checks {
		if check.Group == "agent" {
			agentSeen = true
			if check.OK {
				agentOK = true
			}
			continue
		}
		if check.Required && !check.OK {
			missing = append(missing, check.Name)
		}
	}
	if agentSeen && !agentOK {
		missing = append(missing, "an agent CLI (claude, grok, or cursor-agent)")
	}
	return len(missing) == 0, missing
}

func HasBrew() bool {
	_, err := exec.LookPath("brew")
	return err == nil
}

// InstallScript is a shell script that installs every missing check.
func InstallScript(checks []Check) (string, error) {
	if !HasBrew() {
		return "", fmt.Errorf("Homebrew is not installed. Install it from https://brew.sh")
	}
	var formulae, casks []string
	for _, check := range checks {
		if check.OK || len(check.Install) == 0 || check.Install[0] != "brew" {
			continue
		}
		cask := false
		var pkgs []string
		for _, arg := range check.Install[1:] {
			switch arg {
			case "install":
			case "--cask":
				cask = true
			default:
				pkgs = append(pkgs, arg)
			}
		}
		if cask {
			casks = append(casks, pkgs...)
		} else {
			formulae = append(formulae, pkgs...)
		}
	}
	if len(formulae) == 0 && len(casks) == 0 {
		return "", fmt.Errorf("nothing to install")
	}
	var parts []string
	if len(formulae) > 0 {
		parts = append(parts, "brew install "+strings.Join(formulae, " "))
	}
	if len(casks) > 0 {
		parts = append(parts, "brew install --cask "+strings.Join(casks, " "))
	}
	return strings.Join(parts, " && "), nil
}

func tool(ctx context.Context, name, bin string, args []string, required bool, group string, install []string) Check {
	path, err := exec.LookPath(bin)
	if err != nil {
		return Check{Name: name, Detail: "not installed", Required: required, Group: group, Install: install}
	}
	cmd := exec.CommandContext(ctx, bin, args...)
	out, err := cmd.CombinedOutput()
	detail := firstLine(string(out))
	if detail == "" {
		detail = path
	}
	return Check{Name: name, OK: err == nil || len(out) > 0, Detail: detail, Required: required, Group: group, Install: install}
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
		detail := check.Detail
		if !check.OK && len(check.Install) > 0 {
			detail += " — " + strings.Join(check.Install, " ")
			if !HasBrew() {
				detail += " (install Homebrew from https://brew.sh first)"
			}
		}
		fmt.Fprintf(&b, "%-13s %-8s %s\n", check.Name, state, detail)
	}
	return b.String()
}
