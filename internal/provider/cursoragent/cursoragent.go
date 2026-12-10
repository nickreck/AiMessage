// Package cursoragent runs the agent CLI that ships with the Grok Build app
// (cursor-agent). Its model list is the one the app's model settings show.
package cursoragent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/nickreck/agentctl/internal/provider"
)

type Provider struct {
	Bin    string
	Runner func(ctx context.Context, name string, args ...string) (string, error)
}

func (p Provider) ID() string   { return "cursor" }
func (p Provider) Name() string { return "Cursor Agent" }

// Bin finds cursor-agent on PATH, then in ~/.local/bin where its installer
// puts it. The installer's "agent" alias is skipped because Homebrew's grok
// cask also installs a binary named agent.
func (p Provider) bin() string {
	if p.Bin != "" {
		return p.Bin
	}
	if v := os.Getenv("AGENTCTL_CURSOR_AGENT_BIN"); v != "" {
		return v
	}
	if path, err := exec.LookPath("cursor-agent"); err == nil {
		return path
	}
	if home, err := os.UserHomeDir(); err == nil {
		path := filepath.Join(home, ".local", "bin", "cursor-agent")
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return "cursor-agent"
}

// Path returns the cursor-agent binary and whether it exists.
func (p Provider) Path() (string, bool) {
	bin := p.bin()
	if _, err := exec.LookPath(bin); err != nil {
		return bin, false
	}
	return bin, true
}

func (p Provider) installed() bool {
	if p.Runner != nil {
		return true
	}
	_, ok := p.Path()
	return ok
}

func (p Provider) Discover(ctx context.Context) (provider.Discovery, error) {
	if !p.installed() {
		return provider.Discovery{Missing: true, Note: "not installed"}, nil
	}
	out, err := p.run(ctx, p.bin(), "models")
	models, labels, def := parseModels(out)
	if len(models) == 0 {
		note := "cursor-agent models listed no models"
		if err != nil {
			note = "cursor-agent models failed: " + firstLine(err.Error())
		}
		return provider.Discovery{Manual: true, Note: note}, nil
	}
	return provider.Discovery{Models: models, Default: def, Labels: labels}, nil
}

var modelSlug = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)

// parseModels accepts every layout cursor-agent models has used: a bullet
// list ("* grok-4.7 (default)"), "id - Display Name", and a bare id. Prose
// lines are ignored. "Default model:" and a "(default)" tag both set the default.
func parseModels(out string) ([]string, map[string]string, string) {
	var models []string
	labels := map[string]string{}
	def := ""
	for _, line := range strings.Split(ansi.Strip(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Tip:") || strings.HasPrefix(line, "No models") || strings.HasPrefix(line, "Error") {
			continue
		}
		if label, value, ok := splitLabel(line); ok && label == "default model" {
			if modelSlug.MatchString(value) {
				def = value
			}
			continue
		}
		if strings.HasSuffix(line, ":") || strings.EqualFold(line, "Available models") {
			continue
		}
		tags := ""
		if i := strings.LastIndex(line, " ("); i > 0 && strings.HasSuffix(line, ")") {
			tags = line[i+2 : len(line)-1]
			line = strings.TrimSpace(line[:i])
		}
		for _, mark := range []string{"* ", "- ", "• "} {
			if strings.HasPrefix(line, mark) {
				line = strings.TrimSpace(strings.TrimPrefix(line, mark))
				break
			}
		}
		id, label, _ := strings.Cut(line, " - ")
		id = strings.TrimSpace(id)
		if !modelSlug.MatchString(id) {
			continue
		}
		models = append(models, id)
		if label = strings.TrimSpace(label); label != "" {
			labels[id] = label
		}
		for _, tag := range strings.Split(tags, ",") {
			if strings.TrimSpace(tag) == "default" {
				def = id
			}
		}
	}
	return models, labels, def
}

func splitLabel(line string) (string, string, bool) {
	if i := strings.Index(line, ":"); i > 0 {
		return strings.ToLower(strings.TrimSpace(line[:i])), strings.TrimSpace(line[i+1:]), true
	}
	return "", "", false
}

func (p Provider) Auth(ctx context.Context) (provider.AuthResult, error) {
	login := []string{p.bin(), "login"}
	if !p.installed() {
		return provider.AuthResult{Status: provider.AuthMissing, Detail: "not installed", Login: login}, nil
	}
	out, err := p.run(ctx, p.bin(), "status", "--format", "json")
	var raw struct {
		IsAuthenticated bool   `json:"isAuthenticated"`
		Message         string `json:"message"`
	}
	if jsonErr := json.Unmarshal([]byte(jsonPart(out)), &raw); jsonErr != nil {
		detail := "could not read cursor-agent status"
		if err != nil {
			detail = firstLine(err.Error())
		}
		return provider.AuthResult{Status: provider.AuthUnknown, Detail: detail, Login: login}, nil
	}
	status := provider.AuthLoggedOut
	if raw.IsAuthenticated {
		status = provider.AuthLoggedIn
	}
	return provider.AuthResult{Status: status, Detail: raw.Message, Login: login}, nil
}

func jsonPart(out string) string {
	if i := strings.Index(out, "{"); i >= 0 {
		return out[i:]
	}
	return out
}

func (p Provider) Command(model, worktree, _, _ string) (provider.Command, error) {
	args := []string{p.bin(), "--workspace", worktree, "--trust"}
	if model != "" {
		args = append(args, "--model", model)
	}
	return provider.Command{Args: args, Dir: worktree}, nil
}

func (p Provider) ParseLine(line, _ string) []provider.Event {
	return []provider.Event{{Kind: "text", Text: line}}
}

func (p Provider) CollectUsage(context.Context, provider.UsageInput) (provider.UsageResult, error) {
	return provider.UsageResult{}, nil
}

func (p Provider) run(ctx context.Context, args ...string) (string, error) {
	if p.Runner != nil {
		return p.Runner(ctx, args[0], args[1:]...)
	}
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "NO_COLOR=1", "CI=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s
}
