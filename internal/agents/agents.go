// Package agents finds Claude Code and Grok and builds their command lines.
package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Names of the two supported agents.
const (
	Claude = "claude"
	Grok   = "grok"
)

// Model is one selectable model.
type Model struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Tool    string `json:"tool"`
	Default bool   `json:"default,omitempty"`
}

// Launch is the input to a command line shared by one-shot runs and the daemon.
type Launch struct {
	Bin       string
	Model     string
	WorkDir   string
	Prompt    string
	SessionID string
	Resume    bool
	Extra     []string
	HooksFile string
	RulesFile string
	NoMemory  bool
	Effort    string
}

// Info describes a resolved binary.
type Info struct {
	Tool string
	Path string
}

// Candidates, in order, after an explicit path and the environment override.
var claudeCandidates = []string{"claude", "claude-code"}
var grokCandidates = []string{"grok", "grok-build"}

// Find locates a tool binary and checks that it identifies as that product.
// Order: configured path, AGENTCTL_CLAUDE_BIN / AGENTCTL_GROK_BIN, then candidates.
// A bare "agent" binary is never accepted.
func Find(tool, configured string) (Info, error) {
	envKey := "AGENTCTL_CLAUDE_BIN"
	cands := claudeCandidates
	if tool == Grok {
		envKey = "AGENTCTL_GROK_BIN"
		cands = grokCandidates
	} else if tool != Claude {
		return Info{}, fmt.Errorf("unknown tool %q", tool)
	}
	var list []string
	if configured != "" {
		list = append(list, configured)
	}
	if v := os.Getenv(envKey); v != "" && v != configured {
		list = append(list, v)
	}
	list = append(list, cands...)
	var tried []string
	for _, c := range list {
		base := c
		if i := strings.LastIndex(c, "/"); i >= 0 {
			base = c[i+1:]
		}
		if base == "agent" {
			continue
		}
		path := c
		if !strings.Contains(c, "/") {
			p, err := exec.LookPath(c)
			if err != nil {
				tried = append(tried, c)
				continue
			}
			path = p
		}
		if baseOf(path) == "agent" {
			continue
		}
		if !identifies(path, tool) {
			tried = append(tried, path+" (wrong product)")
			continue
		}
		return Info{Tool: tool, Path: path}, nil
	}
	return Info{}, fmt.Errorf("%s not found (tried %s)", tool, strings.Join(tried, ", "))
}

func baseOf(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 {
		return path[i+1:]
	}
	return path
}

func identifies(path, tool string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, _ := probe(ctx, path, "--version")
	text := strings.ToLower(string(out))
	if text == "" {
		ctx2, cancel2 := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel2()
		help, _ := probe(ctx2, path, "--help")
		text = strings.ToLower(string(help))
	}
	switch tool {
	case Claude:
		return strings.Contains(text, "claude")
	case Grok:
		return strings.Contains(text, "grok")
	}
	return false
}

// Command builds the argv for an interactive or one-shot launch.
// The same function serves the daemon and the foreground one-shot path.
func Command(tool string, l Launch) ([]string, error) {
	if l.Bin == "" {
		return nil, fmt.Errorf("missing %s binary", tool)
	}
	switch tool {
	case Claude:
		return claudeArgs(l), nil
	case Grok:
		return grokArgs(l), nil
	default:
		return nil, fmt.Errorf("unknown tool %q", tool)
	}
}

func claudeArgs(l Launch) []string {
	args := []string{l.Bin}
	if l.Model != "" {
		args = append(args, "--model", l.Model)
	}
	if l.Effort != "" {
		args = append(args, "--effort", l.Effort)
	}
	if l.HooksFile != "" {
		args = append(args, "--settings", l.HooksFile)
	}
	if l.Resume && l.SessionID != "" {
		args = append(args, "--resume", l.SessionID)
	} else if l.SessionID != "" {
		args = append(args, "--session-id", l.SessionID)
	}
	args = append(args, l.Extra...)
	if l.Prompt != "" {
		args = append(args, "--", l.Prompt)
	}
	return args
}

func grokArgs(l Launch) []string {
	args := []string{l.Bin}
	if l.Model != "" {
		args = append(args, "--model", l.Model)
	}
	if l.WorkDir != "" {
		args = append(args, "--cwd", l.WorkDir)
	}
	if l.Resume && l.SessionID != "" {
		args = append(args, "--resume", l.SessionID)
	} else if l.SessionID != "" {
		args = append(args, "--session-id", l.SessionID)
	}
	if l.RulesFile != "" {
		args = append(args, "--rules", l.RulesFile)
	}
	if l.NoMemory {
		args = append(args, "--no-memory")
	}
	if l.Effort != "" {
		args = append(args, "--reasoning-effort", l.Effort)
	}
	args = append(args, "--trust")
	args = append(args, l.Extra...)
	if l.Prompt != "" {
		args = append(args, l.Prompt)
	}
	return args
}

var modelAlias = regexp.MustCompile(`['"]([a-zA-Z0-9._:-]+)['"]`)

// ClaudeModels reads model aliases from `claude --help`. When none are found
// it returns opus, sonnet, and haiku so the picker still works.
func ClaudeModels(bin string) ([]Model, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := probe(ctx, bin, "--help")
	if err != nil && len(out) == 0 {
		return nil, err
	}
	text := string(out)
	var ids []string
	if i := strings.Index(text, "--model"); i >= 0 {
		line := text[i:]
		if nl := strings.IndexByte(line, '\n'); nl >= 0 {
			line = line[:nl]
		}
		for _, m := range modelAlias.FindAllStringSubmatch(line, -1) {
			ids = append(ids, m[1])
		}
	}
	if len(ids) == 0 {
		ids = []string{"opus", "sonnet", "haiku"}
	}
	var models []Model
	for i, id := range ids {
		models = append(models, Model{ID: id, Name: id, Tool: Claude, Default: i == 0})
	}
	return models, nil
}

// GrokModels parses `grok models`. A line starting with * or - is a model.
// "You are not authenticated." still returns the list; Authenticated reports login.
func GrokModels(bin string) ([]Model, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := probe(ctx, bin, "models")
	if err != nil && len(out) == 0 {
		return nil, "", err
	}
	text := string(out)
	var models []Model
	def := ""
	for _, line := range strings.Split(text, "\n") {
		trim := strings.TrimSpace(line)
		lower := strings.ToLower(trim)
		if strings.HasPrefix(lower, "default model:") {
			def = strings.TrimSpace(trim[len("Default model:"):])
			def = strings.Trim(def, " *")
			continue
		}
		if strings.HasPrefix(trim, "*") || strings.HasPrefix(trim, "-") {
			item := strings.TrimLeft(trim, "*- ")
			item = strings.TrimSuffix(item, "(default)")
			item = strings.TrimSpace(item)
			if item == "" || strings.Contains(strings.ToLower(item), "authenticated") {
				continue
			}
			id := strings.Fields(item)[0]
			models = append(models, Model{ID: id, Name: id, Tool: Grok, Default: strings.Contains(line, "(default)")})
		}
	}
	if def != "" {
		for i := range models {
			models[i].Default = models[i].ID == def
		}
	}
	return models, text, nil
}

// Authenticated reports whether the tool has a logged-in account.
func Authenticated(tool, bin string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	switch tool {
	case Claude:
		out, err := probe(ctx, bin, "auth", "status", "--json")
		if err != nil && len(out) == 0 {
			return false, err
		}
		var body struct {
			LoggedIn bool `json:"loggedIn"`
		}
		if json.Unmarshal(bytes.TrimSpace(out), &body) == nil {
			return body.LoggedIn, nil
		}
		return strings.Contains(strings.ToLower(string(out)), `"loggedin": true`) || strings.Contains(strings.ToLower(string(out)), `"loggedin":true`), nil
	case Grok:
		_, text, err := GrokModels(bin)
		if err != nil {
			return false, err
		}
		return !strings.Contains(strings.ToLower(text), "not authenticated"), nil
	default:
		return false, fmt.Errorf("unknown tool %q", tool)
	}
}

// Route picks claude or grok from the override, an explicit tool, or the model name.
func Route(override, model string) string {
	switch override {
	case Claude, Grok:
		return override
	}
	if tool := ModelTool(model); tool != "" {
		return tool
	}
	return Claude
}

// Auto picks the tool for "auto": a model that names its tool wins, otherwise
// the configured default tool.
func Auto(defaultTool, model string) string {
	if tool := ModelTool(model); tool != "" {
		return tool
	}
	return Route(defaultTool, model)
}

// ModelTool is the tool a model name belongs to, or "" when it doesn't say.
func ModelTool(model string) string {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "claude") || m == "opus" || m == "sonnet" || m == "haiku" || strings.HasPrefix(m, "opus") || strings.HasPrefix(m, "sonnet") || strings.HasPrefix(m, "haiku"):
		return Claude
	case strings.Contains(m, "grok"):
		return Grok
	}
	return ""
}

// ClaudeTranscript returns the transcript Claude Code writes for a session id,
// or "" when the conversation has not been saved yet.
func ClaudeTranscript(sessionID string) string {
	if sessionID == "" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	matches, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", sessionID+".jsonl"))
	if len(matches) == 0 {
		return ""
	}
	return matches[0]
}

// CanResume reports whether --resume will find the conversation. Claude
// refuses to resume an id it never saved; Grok is assumed resumable.
func CanResume(tool, sessionID string) bool {
	if sessionID == "" {
		return false
	}
	if tool == Claude {
		return ClaudeTranscript(sessionID) != ""
	}
	return true
}

type cached struct {
	info Info
	err  error
	at   time.Time
}

var (
	findMu    sync.Mutex
	findCache = map[string]cached{}
)

// FindCached is Find with a one-minute cache, for paths that run every tick.
func FindCached(tool, configured string) (Info, error) {
	key := tool + "\x00" + configured
	findMu.Lock()
	c, ok := findCache[key]
	findMu.Unlock()
	if ok && time.Since(c.at) < time.Minute && (c.err != nil || stillThere(c.info.Path)) {
		return c.info, c.err
	}
	info, err := Find(tool, configured)
	findMu.Lock()
	findCache[key] = cached{info: info, err: err, at: time.Now()}
	findMu.Unlock()
	return info, err
}

// stillThere reports whether a cached binary path still exists, so an upgrade
// that moves the binary doesn't leave callers with a dead path for a minute.
func stillThere(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// probe runs a short query command and returns its combined output. WaitDelay
// keeps a stuck grandchild that holds the pipe open from blocking past the
// context deadline.
func probe(ctx context.Context, bin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.WaitDelay = time.Second
	return cmd.CombinedOutput()
}
