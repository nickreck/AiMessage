// Package agents finds Claude Code and Grok and builds their command lines.
package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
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
	// Source is the CLI that lists the model: "grok" (Grok Build) or "cursor-agent"
	// (the fallback). Only Grok-tool models carry it.
	Source string `json:"source,omitempty"`
}

// Launch is the input to a command line shared by one-shot runs and the daemon.
type Launch struct {
	Bin string
	// CLI is the program behind the grok tool: "" for Grok Build, CursorBin for the fallback.
	CLI       string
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
	// Chrome turns on Claude in Chrome (--chrome). Claude only.
	Chrome bool
	// PermissionMode is Claude's --permission-mode. A chat launch defaults to "auto"; a
	// terminal launch passes no flag when it is empty.
	PermissionMode string
	// PermissionPrompts is Claude's --permission-prompts. "none" denies whatever would prompt
	// instead of asking the host, so a chat launch with it also drops the stdio permission tool.
	PermissionPrompts string
	// AllowedTools and DisallowedTools are Claude's --allowedTools and --disallowedTools rules.
	AllowedTools    []string
	DisallowedTools []string
	// AppendSystemPrompt is added to Claude's system prompt (--append-system-prompt).
	AppendSystemPrompt string
	// MCPConfig is the path of an extra MCP servers file (--mcp-config).
	MCPConfig string
	// PluginDirs are Claude plugin folders (--plugin-dir, repeatable): a skill's instructions.
	PluginDirs []string
	// AddDirs are further folders Claude may read (--add-dir).
	AddDirs []string
	// Env is extra environment for the agent process, as KEY=VALUE. It is not part of the argv.
	Env []string
}

// Profile is what a session's role or policy adds to its launch. The zero value changes nothing.
// Manager.Profile returns one per session; Manager.launch merges it into the Launch.
type Profile struct {
	PermissionMode    string
	PermissionPrompts string
	// SettingsExtra is merged into the session's --settings file (hooks are added to the
	// built-in ones, other keys such as permissions and sandbox are set).
	SettingsExtra map[string]any
	// Err, when set, stops the launch: a profile that cannot be built safely (no sandbox could
	// be configured) must not start the session without it.
	Err                error
	AllowedTools       []string
	DisallowedTools    []string
	AppendSystemPrompt string
	MCPConfig          string
	PluginDirs         []string
	AddDirs            []string
	Env                []string
}

// Apply returns l with the profile's settings set. Empty profile fields leave l alone.
func (p Profile) Apply(l Launch) Launch {
	if p.PermissionMode != "" {
		l.PermissionMode = p.PermissionMode
	}
	if p.PermissionPrompts != "" {
		l.PermissionPrompts = p.PermissionPrompts
	}
	l.AllowedTools = append(append([]string(nil), l.AllowedTools...), p.AllowedTools...)
	l.DisallowedTools = append(append([]string(nil), l.DisallowedTools...), p.DisallowedTools...)
	if p.AppendSystemPrompt != "" {
		l.AppendSystemPrompt = p.AppendSystemPrompt
	}
	if p.MCPConfig != "" {
		l.MCPConfig = p.MCPConfig
	}
	l.AddDirs = append(append([]string(nil), l.AddDirs...), p.AddDirs...)
	l.PluginDirs = append(append([]string(nil), l.PluginDirs...), p.PluginDirs...)
	l.Env = append(append([]string(nil), l.Env...), p.Env...)
	return l
}

// claudeArgFlags are the Claude flags FilterClaudeArgs drops. All take values;
// --dangerously-* flags are matched by prefix.
var claudeArgFlags = map[string]bool{
	"--permission-mode":  true,
	"--allowedTools":     true,
	"--allowed-tools":    true,
	"--disallowedTools":  true,
	"--disallowed-tools": true,
	"--tools":            true,
	"--settings":         true,
}

// FilterClaudeArgs removes from user-configured claude_args every flag that could widen what a
// work or read-only session may do: --permission-mode, --dangerously-*, --allowedTools,
// --disallowedTools, --tools and --settings, with their values (all of them for the list flags,
// which take several, and the --flag=value form). Everything else is kept in order.
func FilterClaudeArgs(args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		name, _, hasValue := strings.Cut(a, "=")
		if strings.HasPrefix(name, "--dangerously-") {
			continue // a switch; it takes no value
		}
		if !claudeArgFlags[name] {
			out = append(out, a)
			continue
		}
		if hasValue {
			continue
		}
		// Skip the value(s): everything up to the next flag.
		for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			i++
		}
	}
	return out
}

// Info describes a resolved binary.
type Info struct {
	Tool string
	Path string
	// CLI is the program behind the grok tool: "" for Grok Build, CursorBin for the fallback.
	CLI string
}

// Candidates, in order, after an explicit path and the environment override.
var claudeCandidates = []string{"claude", "claude-code"}
var grokCandidates = []string{"grok", "grok-build"}

// CursorBin is the standalone Cursor Agent CLI. Guild runs it only as the fallback
// when Grok Build refuses the account (see GrokCLIFor); otherwise it only offers to
// upgrade it to Grok Build (see MigrateCursor).
const CursorBin = "cursor-agent"

// InstallCommand is the shell command that installs a tool's CLI, or "" when
// there is none. The daemon's Tools pane and guild setup both use it.
func InstallCommand(tool string) string {
	switch tool {
	case Claude:
		return "curl -fsSL https://claude.ai/install.sh | bash"
	case Grok:
		return "brew install --cask grok-build"
	}
	return ""
}

// GrokSetupCommand is the shell command that gets Grok Build installed: when
// Cursor Agent is installed it is upgraded to Grok Build, and Homebrew installs
// Grok Build if that leaves it missing.
func GrokSetupCommand() string {
	brew := InstallCommand(Grok)
	cursor := CursorAgent()
	if cursor == "" {
		return brew
	}
	return "'" + strings.ReplaceAll(cursor, "'", `'\''`) + "' upgrade; command -v grok >/dev/null || " + brew
}

// Find locates a tool binary and checks that it identifies as that product.
// Order: configured path, GUILD_CLAUDE_BIN / GUILD_GROK_BIN, then candidates.
// A bare "agent" binary is never accepted.
func Find(tool, configured string) (Info, error) {
	envKey := "GUILD_CLAUDE_BIN"
	cands := claudeCandidates
	if tool == Grok {
		envKey = "GUILD_GROK_BIN"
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
		if base == "agent" || base == CursorBin {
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
		if baseOf(path) == "agent" || baseOf(path) == CursorBin {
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
		return grokCLI(l.CLI).command(l), nil
	default:
		return nil, fmt.Errorf("unknown tool %q", tool)
	}
}

// HasChat reports whether an agent can run as a conversation instead of a terminal.
func HasChat(tool string) bool { return tool == Claude || tool == Grok }

// ChatProtocol is how an agent talks when it runs as a conversation: "" for Claude's
// stream-json, "acp" for the Agent Client Protocol that Grok Build speaks.
func ChatProtocol(tool string) string {
	if tool == Grok {
		return "acp"
	}
	return ""
}

// ChatCommand builds the argv that runs an agent as a conversation: structured
// messages in and out instead of a terminal screen. Only Claude has this mode.
// The first prompt is not an argument; the caller sends it as a message.
func ChatCommand(tool string, l Launch) ([]string, error) {
	if l.Bin == "" {
		return nil, fmt.Errorf("missing %s binary", tool)
	}
	if !HasChat(tool) {
		return nil, fmt.Errorf("there is no chat view for %s", tool)
	}
	if tool == Grok {
		return grokCLI(l.CLI).chatCommand(l), nil
	}
	mode := l.PermissionMode
	if mode == "" {
		mode = "auto"
	}
	args := []string{l.Bin, "-p",
		"--input-format", "stream-json", "--output-format", "stream-json",
		"--verbose", "--include-partial-messages",
		// Let the user's auto mode settings decide most tool calls, and ask the host
		// (the chat view) about the rest instead of refusing them.
		"--permission-mode", mode}
	if l.PermissionPrompts != "none" {
		args = append(args, "--permission-prompt-tool", "stdio")
	}
	if mode == "bypassPermissions" {
		// Claude Code refuses bypass mode unless it is also allowed at launch.
		args = append(args, "--allow-dangerously-skip-permissions")
	}
	l.Prompt = ""
	l.PermissionMode = ""
	return append(args, claudeArgs(l)[1:]...), nil
}

// Efforts lists the thinking efforts each tool accepts, besides empty (the tool's default).
var Efforts = map[string][]string{
	Claude: {"low", "medium", "high", "xhigh", "max"},
	Grok:   {"low", "medium", "high"},
}

// ValidEffort reports whether effort is empty or accepted by tool.
func ValidEffort(tool, effort string) error {
	if effort == "" {
		return nil
	}
	for _, e := range Efforts[tool] {
		if e == effort {
			return nil
		}
	}
	return fmt.Errorf("effort %q is not supported by %s (use %s)", effort, tool, strings.Join(Efforts[tool], ", "))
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
	if l.Chrome {
		args = append(args, "--chrome")
	}
	if l.PermissionMode != "" {
		args = append(args, "--permission-mode", l.PermissionMode)
		if l.PermissionMode == "bypassPermissions" {
			args = append(args, "--allow-dangerously-skip-permissions")
		}
	}
	if l.PermissionPrompts != "" {
		args = append(args, "--permission-prompts", l.PermissionPrompts)
	}
	if len(l.AllowedTools) > 0 {
		args = append(args, "--allowedTools", strings.Join(l.AllowedTools, ","))
	}
	if len(l.DisallowedTools) > 0 {
		args = append(args, "--disallowedTools", strings.Join(l.DisallowedTools, ","))
	}
	if l.AppendSystemPrompt != "" {
		args = append(args, "--append-system-prompt", l.AppendSystemPrompt)
	}
	if l.MCPConfig != "" {
		args = append(args, "--mcp-config", l.MCPConfig)
	}
	for _, d := range l.PluginDirs {
		args = append(args, "--plugin-dir", d)
	}
	for _, d := range l.AddDirs {
		args = append(args, "--add-dir", d)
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

// PrintCommand builds the argv of a one-shot run that prints a single text answer.
// An empty model uses the tool's default.
func PrintCommand(info Info, model, prompt string) ([]string, error) {
	switch info.Tool {
	case Claude:
		args := []string{info.Path, "-p", prompt, "--output-format", "text"}
		if model != "" {
			args = append(args, "--model", model)
		}
		return args, nil
	case Grok:
		return grokCLI(info.CLI).printCommand(info.Path, model, prompt), nil
	default:
		return nil, fmt.Errorf("unknown tool %q", info.Tool)
	}
}

// grokProgram is a CLI that can run the grok tool.
type grokProgram interface {
	command(l Launch) []string
	chatCommand(l Launch) []string
	printCommand(bin, model, prompt string) []string
}

// grokCLI is the one lookup from a CLI name to its implementation.
func grokCLI(name string) grokProgram {
	if name == CursorBin {
		return cursorAgent{}
	}
	return grokBuild{}
}

type cursorAgent struct{}

func (cursorAgent) command(l Launch) []string {
	args := []string{l.Bin}
	if l.Model != "" {
		args = append(args, "--model", l.Model)
	}
	if l.Resume && l.SessionID != "" {
		args = append(args, "--resume", l.SessionID)
	}
	if l.Prompt != "" {
		args = append(args, l.Prompt)
	}
	return args
}

// chatCommand starts Cursor's ACP server; the model goes over the protocol.
func (cursorAgent) chatCommand(l Launch) []string { return []string{l.Bin, "acp"} }

func (cursorAgent) printCommand(bin, model, prompt string) []string {
	args := []string{bin, "-p", prompt, "--trust"}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

type grokBuild struct{}

// chatCommand runs `agent stdio`, Grok Build's ACP server. The folder, the first prompt
// and the conversation to resume go over the protocol, not on the command line, and the
// TUI-only flags in the configured extra arguments would be refused, so they are left out.
func (grokBuild) chatCommand(l Launch) []string {
	args := []string{l.Bin, "agent"}
	if l.Model != "" {
		args = append(args, "--model", l.Model)
	}
	if l.Effort != "" {
		args = append(args, "--reasoning-effort", l.Effort)
	}
	return append(args, "stdio")
}

func (grokBuild) printCommand(bin, model, prompt string) []string {
	args := []string{bin, "-p", prompt}
	if model != "" {
		args = append(args, "--model", model)
	}
	return args
}

func (grokBuild) command(l Launch) []string {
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

// claudeAliases are Claude Code's own model aliases with their picker labels, listed
// first.
var claudeAliases = []Model{
	{ID: "opus", Name: "Opus (latest)", Tool: Claude},
	{ID: "sonnet", Name: "Sonnet (latest)", Tool: Claude},
	{ID: "haiku", Name: "Haiku (latest)", Tool: Claude},
	{ID: "fable", Name: "Fable (latest)", Tool: Claude},
	{ID: "opusplan", Name: "Opus to plan, Sonnet to execute", Tool: Claude},
}

// claudeFallbackIDs are the full Claude model ids offered when the CLI lists none.
var claudeFallbackIDs = []string{
	"claude-fable-5-2", "claude-opus-5-5", "claude-sonnet-5-5", "claude-haiku-5-5",
	"claude-fable-5-1", "claude-opus-5", "claude-sonnet-5", "claude-fable-5", "claude-opus-4-8",
}

// claudeBaseID matches a full Claude model id such as claude-opus-5-5.
var claudeBaseID = regexp.MustCompile(`^claude-(?:opus|sonnet|haiku|fable)-\d+(?:-\d+)?$`)

// ClaudeModels is the Claude Code aliases, then the full model ids newest first.
// Quoted names in the `--model` help text that are not already known (a new alias
// or id) are added after the aliases. Claude has no command that names its own
// default model, so none is marked Default.
func ClaudeModels(bin string) ([]Model, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := probe(ctx, bin, "--help")
	if err != nil && len(out) == 0 {
		return nil, err
	}
	return claudeModelList(modelHelpNames(string(out))), nil
}

// modelHelpNames is the quoted names in the --model entry of `claude --help`: the
// option line and its indented continuation lines.
func modelHelpNames(help string) []string {
	var names []string
	in := false
	for _, line := range strings.Split(help, "\n") {
		trim := strings.TrimSpace(line)
		if !in {
			if strings.HasPrefix(trim, "--model ") || strings.Contains(trim, " --model ") && strings.HasPrefix(trim, "-") {
				in = true
			} else {
				continue
			}
		} else if strings.HasPrefix(trim, "-") || trim == "" {
			break
		}
		for _, m := range modelAlias.FindAllStringSubmatch(line, -1) {
			names = append(names, m[1])
		}
	}
	return names
}

// claudeModelList builds the picker list from names found in the help text.
func claudeModelList(found []string) []Model {
	known := map[string]bool{}
	out := append([]Model{}, claudeAliases...)
	for _, m := range out {
		known[m.ID] = true
	}
	var ids []string
	for _, id := range claudeFallbackIDs {
		known[id] = true
		ids = append(ids, id)
	}
	for _, name := range found {
		name = strings.TrimSpace(name)
		if name == "" || known[name] {
			continue
		}
		known[name] = true
		switch {
		case claudeBaseID.MatchString(name):
			ids = append(ids, name)
		case !strings.Contains(name, "-") && strings.ToLower(name) == name && !strings.ContainsAny(name, "0123456789.:"):
			out = append(out, Model{ID: name, Name: name, Tool: Claude})
		}
	}
	sort.SliceStable(ids, func(i, j int) bool { return claudeLess(claudeSortKey(ids[j]), claudeSortKey(ids[i])) })
	for _, id := range ids {
		out = append(out, Model{ID: id, Name: claudeLabel(id), Tool: Claude})
	}
	return out
}

// claudeSortKey orders ids by their version numbers, then family (fable, opus,
// sonnet, haiku).
func claudeSortKey(id string) []int {
	family := map[string]int{"fable": 4, "opus": 3, "sonnet": 2, "haiku": 1}
	parts := strings.Split(id, "-")
	var key []int
	for _, p := range parts[min(2, len(parts)):] {
		if n, err := strconv.Atoi(p); err == nil {
			key = append(key, n)
		}
	}
	f := 0
	if len(parts) > 1 {
		f = family[parts[1]]
	}
	return append(key, 0, f)
}

// claudeLess compares keys like tuples.
func claudeLess(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

// claudeLabel is a readable name for a full id: claude-opus-5-5 is "Opus 5.5".
func claudeLabel(id string) string {
	parts := strings.Split(id, "-")
	if len(parts) < 2 {
		return id
	}
	name := parts[1]
	if name != "" {
		name = strings.ToUpper(name[:1]) + strings.ToLower(name[1:])
	}
	return name + " " + strings.Join(parts[2:], ".")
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
	return AuthenticatedWithin(tool, bin, 30*time.Second)
}

// ClaudeLoginMethods are the sign-in methods `claude auth login` accepts: a Claude
// subscription, the Anthropic Console (API billing) and single sign-on.
var ClaudeLoginMethods = []string{"claudeai", "console", "sso"}

// ClaudeLoginArgs is the argv after the binary for `claude auth login`. Like t3code it
// always names the method; an empty or unknown one means claudeai.
func ClaudeLoginArgs(method string) []string {
	for _, m := range ClaudeLoginMethods {
		if m == method {
			return []string{"auth", "login", "--" + m}
		}
	}
	return []string{"auth", "login", "--claudeai"}
}

// AuthenticatedWithin is Authenticated with its own time limit, for callers (the Tools
// pane) that must not wait 30 seconds on a CLI that hangs.
//
// Claude counts as signed in only when `claude auth status --json` exits 0 and prints
// JSON with loggedIn true; anything else is not signed in (the same rule t3code uses).
func AuthenticatedWithin(tool, bin string, limit time.Duration) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	switch tool {
	case Claude:
		out, err := probe(ctx, bin, "auth", "status", "--json")
		if err != nil {
			return false, err
		}
		var body struct {
			LoggedIn bool `json:"loggedIn"`
		}
		if json.Unmarshal(bytes.TrimSpace(out), &body) != nil {
			return false, nil
		}
		return body.LoggedIn, nil
	case Grok:
		_, text, err := GrokModels(bin)
		if err != nil {
			return false, err
		}
		lower := strings.ToLower(text)
		if strings.Contains(lower, "not authenticated") {
			return false, nil
		}
		// Grok 1.0.100 and later print "You are logged in with ..." when signed in.
		// Anything else keeps the old behaviour: signed in unless it says otherwise.
		return true, nil
	default:
		return false, fmt.Errorf("unknown tool %q", tool)
	}
}

// Paths are the configured CLI locations, used to look up which agent lists a model.
type Paths struct {
	Claude, Grok string
	// Cursor means Grok Build refused the account: Grok-tool models come from Cursor Agent.
	Cursor bool
}

// OwnerOf is the agent whose live model list contains model: Claude's list first,
// then the Grok Build list. When no installed CLI lists it (offline, a
// new alias), the name is the only hint left, then "". Nothing is hard-coded to a
// fixed set of ids, so any model an installed CLI reports works.
func OwnerOf(p Paths, model string) string {
	if model == "" {
		return ""
	}
	if info, err := FindCached(Claude, p.Claude); err == nil && hasModel(claudeModelsCached(info.Path), model) {
		return Claude
	}
	grokModels := GrokModelList
	if p.Cursor {
		grokModels = CursorModelList
	}
	if hasModel(grokModels(p.Grok), model) {
		return Grok
	}
	return ModelTool(model)
}

// Pick is the agent that runs model: the one that lists it, else def (Claude when
// def is empty).
func Pick(p Paths, model, def string) string {
	if tool := OwnerOf(p, model); tool != "" {
		return tool
	}
	if def == Grok {
		return Grok
	}
	return Claude
}

// claudeModelsCached is ClaudeModels kept for five minutes per binary, nil when it fails.
func claudeModelsCached(bin string) []Model {
	list, _ := modelLists.get("claude-or-nil:"+bin, func() ([]Model, error) { return failsEmpty(ClaudeModels(bin)) })
	return list
}

// ModelTool guesses the tool from a model name, or "" when the name doesn't say.
// It is only the fallback behind OwnerOf, which asks the installed CLIs.
func ModelTool(model string) string {
	m := strings.ToLower(model)
	switch {
	case strings.Contains(m, "claude") || strings.HasPrefix(m, "opus") || strings.HasPrefix(m, "sonnet") || strings.HasPrefix(m, "haiku") || strings.HasPrefix(m, "fable"):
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

// Backend names for Model.Source.
const SourceGrok = "grok"

// SourceCursor is the Source of models that Cursor Agent lists.
const SourceCursor = CursorBin

// modelsTTL is how long a model list is kept: listing runs the CLI, which takes seconds.
const modelsTTL = 5 * time.Minute

type modelsCached struct {
	models []Model
	at     time.Time
}

// modelCache keeps model lists for modelsTTL per key.
type modelCache struct {
	mu    sync.Mutex
	lists map[string]modelsCached
}

// modelLists is every cached model list; ForgetModels and ForgetCached clear it.
var modelLists modelCache

// get is the list kept under key, or else what load gives, kept when load succeeds.
func (c *modelCache) get(key string, load func() ([]Model, error)) ([]Model, error) {
	c.mu.Lock()
	e, ok := c.lists[key]
	c.mu.Unlock()
	if ok && time.Since(e.at) < modelsTTL {
		return e.models, nil
	}
	list, err := load()
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	if c.lists == nil {
		c.lists = map[string]modelsCached{}
	}
	c.lists[key] = modelsCached{models: list, at: time.Now()}
	c.mu.Unlock()
	return list, nil
}

func (c *modelCache) forget() {
	c.mu.Lock()
	c.lists = nil
	c.mu.Unlock()
}

// failsEmpty turns a failed listing into an empty one, so the failure is kept too and the CLI is
// not run again on every ask.
func failsEmpty(list []Model, err error) ([]Model, error) {
	if err != nil {
		return nil, nil
	}
	return list, nil
}

// grokModelsCached is GrokModels kept for five minutes per binary, nil when it fails, so launches
// don't run `models` every time.
func grokModelsCached(bin string) []Model {
	list, _ := modelLists.get("grok:"+bin, func() ([]Model, error) {
		list, _, err := GrokModels(bin)
		return failsEmpty(list, err)
	})
	return list
}

// ClaudeModelsCached is ClaudeModels kept for five minutes per binary: it runs
// `claude --help`, which takes seconds, and the wizard asks on every open.
func ClaudeModelsCached(bin string) ([]Model, error) {
	return modelLists.get("claude:"+bin, func() ([]Model, error) { return ClaudeModels(bin) })
}

// CursorModels parses `cursor-agent models`: a header, a blank line, then `id - Name`
// lines with the default marked `(default)`.
func CursorModels(bin string) ([]Model, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := probe(ctx, bin, "models")
	if err != nil && len(out) == 0 {
		return nil, err
	}
	var models []Model
	for _, line := range strings.Split(string(out), "\n") {
		id, name, ok := strings.Cut(strings.TrimSpace(line), " - ")
		id, name = strings.TrimSpace(id), strings.TrimSpace(name)
		if !ok || id == "" || strings.ContainsAny(id, " \t") {
			continue
		}
		isDefault := strings.HasSuffix(name, "(default)")
		name = strings.TrimSpace(strings.TrimSuffix(name, "(default)"))
		models = append(models, Model{ID: id, Name: name, Tool: Grok, Default: isDefault, Source: SourceCursor})
	}
	return models, nil
}

// cursorModelsCached is CursorModels kept for five minutes per binary, nil when it fails.
func cursorModelsCached(bin string) []Model {
	list, _ := modelLists.get("cursor:"+bin, func() ([]Model, error) { return failsEmpty(CursorModels(bin)) })
	return list
}

// ForgetModels drops the cached model lists so the next ask re-probes the CLIs.
func ForgetModels() { modelLists.forget() }

// ForgetCached drops remembered lookups, e.g. after installing a CLI.
func ForgetCached() {
	findMu.Lock()
	findCache = map[string]cached{}
	findMu.Unlock()
	modelLists.forget()
}

// FindAny locates the CLI for a tool. For grok it is Grok Build.
func FindAny(tool, claudePath, grokPath string) (Info, error) {
	if tool == Grok {
		return GrokBin(grokPath)
	}
	return FindCached(tool, claudePath)
}

// GrokBin is the Grok Build binary.
func GrokBin(grokPath string) (Info, error) { return FindCached(Grok, grokPath) }

// GrokModelList is the models Grok Build lists, tagged with their source.
func GrokModelList(grokPath string) []Model {
	info, err := GrokBin(grokPath)
	if err != nil {
		return nil
	}
	var out []Model
	for _, m := range grokModelsCached(info.Path) {
		if m.ID == "default" {
			continue
		}
		m.Source = SourceGrok
		out = append(out, m)
	}
	return out
}

// CursorFallback is the Cursor Agent binary Guild can fall back to when Grok Build
// refuses the account: one that is installed and is not the same program as Grok
// Build. It is "" otherwise, including when Grok Build is missing (the migration
// covers that).
func CursorFallback(grokPath string) string {
	cursor := CursorAgent()
	if cursor == "" {
		return ""
	}
	grok, err := GrokBin(grokPath)
	if err != nil {
		return ""
	}
	a, errA := os.Stat(cursor)
	b, errB := os.Stat(grok.Path)
	if errA != nil || errB != nil || os.SameFile(a, b) {
		return ""
	}
	return cursor
}

// GrokCLIFor is the CLI that runs the grok tool: Cursor Agent when cursor is set and
// CursorFallback finds one, otherwise Grok Build.
func GrokCLIFor(grokPath string, cursor bool) (Info, error) {
	if cursor {
		if bin := CursorFallback(grokPath); bin != "" {
			return Info{Tool: Grok, Path: bin, CLI: CursorBin}, nil
		}
	}
	return GrokBin(grokPath)
}

// CursorModelList is the models Cursor Agent lists when CursorFallback finds one, else nil.
func CursorModelList(grokPath string) []Model {
	bin := CursorFallback(grokPath)
	if bin == "" {
		return nil
	}
	return cursorModelsCached(bin)
}

// GrokRefused reports whether text is Grok Build refusing the account.
func GrokRefused(text string) bool {
	lower := strings.ToLower(strings.ReplaceAll(text, "’", "'"))
	return strings.Contains(lower, "isn't available for this account") ||
		strings.Contains(lower, "permission denied: grok build")
}

// CursorAgent is the installed Cursor Agent CLI, or "" when there is none.
func CursorAgent() string {
	if v := os.Getenv("GUILD_CURSOR_BIN"); v != "" {
		return v
	}
	for _, dir := range []string{"", os.ExpandEnv("$HOME/.local/bin")} {
		if dir == "" {
			if p, err := exec.LookPath(CursorBin); err == nil {
				return p
			}
			continue
		}
		p := filepath.Join(dir, CursorBin)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// MigrateCursor ports an installed Cursor Agent to Grok Build with its own
// `upgrade` command, then looks for Grok Build again. It returns the Grok Build
// binary, or an error when none was installed afterwards.
func MigrateCursor(cursorBin, grokPath string, out io.Writer) (Info, error) {
	cmd := exec.Command(cursorBin, "upgrade")
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		return Info{}, fmt.Errorf("cursor-agent upgrade failed: %w", err)
	}
	ForgetCached()
	return Find(Grok, grokPath)
}

func hasModel(list []Model, id string) bool {
	for _, m := range list {
		if m.ID == id {
			return true
		}
	}
	return false
}
