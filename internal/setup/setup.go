// Package setup walks through signing in, choosing a default model and wiring memory.
package setup

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"

	"github.com/nickreck/agentctl/internal/agents"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/store"
)

// Options controls a non-interactive setup.
type Options struct {
	Yes      bool
	DryRun   bool
	Tools    []string
	NoMemory bool
	// Model is the default model to save; empty asks (unless Yes) or keeps the current one.
	Model string
	In    io.Reader
	Out   io.Writer
	// Install runs an installer command with the terminal attached. Nil runs it with sh -c.
	Install func(command string) error
}

// Run asks which agents to enable, offers login, and wires memory hooks.
func Run(st *store.Store, opt Options) error {
	if opt.In == nil {
		opt.In = os.Stdin
	}
	if opt.Out == nil {
		opt.Out = os.Stdout
	}
	if opt.Install == nil {
		opt.Install = func(command string) error {
			c := exec.Command("/bin/sh", "-c", command)
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
			return c.Run()
		}
	}
	in := bufio.NewReader(opt.In)
	cfg, err := st.LoadConfig()
	if err != nil {
		return err
	}
	tools := opt.Tools
	if len(tools) == 0 && !opt.Yes {
		fmt.Fprint(opt.Out, "Which agents? claude, grok, or both: ")
		line, _ := in.ReadString('\n')
		tools = splitTools(line)
	}
	if len(tools) == 0 {
		tools = []string{agents.Claude, agents.Grok}
	}
	cfg.Tools = tools
	if !opt.DryRun {
		for _, acct := range accounts(in, opt, cfg, tools) {
			ok, _ := agents.Authenticated(acct.tool, acct.path)
			if ok {
				continue
			}
			fmt.Fprintf(opt.Out, "Sign in to %s? [y/N] ", acct.label)
			if opt.Yes || answer(in, false) {
				login := exec.Command(acct.path, "login")
				if acct.tool == agents.Claude {
					login = exec.Command(acct.path, "auth", "login")
				}
				login.Stdin, login.Stdout, login.Stderr = os.Stdin, os.Stdout, os.Stderr
				_ = login.Run()
			}
		}
	}
	if cfg.ReposDir == "" && !opt.Yes {
		fmt.Fprint(opt.Out, "Folder of git repositories (blank to skip): ")
		line, _ := in.ReadString('\n')
		cfg.ReposDir = strings.TrimSpace(line)
	}
	model, tool := strings.TrimSpace(opt.Model), ""
	if model == "" && !opt.Yes {
		model, tool = askModel(in, opt.Out, cfg, tools)
	}
	if model != "" {
		cfg.Model = model
		if tool == "" {
			tool = agents.ModelTool(model)
		}
		if tool != "" {
			cfg.Tool = tool
		}
	}
	cfg.SetupComplete = true
	cfg.MemoryEnabled = !opt.NoMemory
	if opt.DryRun {
		fmt.Fprintln(opt.Out, "dry run, nothing saved")
		return nil
	}
	return st.SaveConfig(cfg)
}

func splitTools(s string) []string {
	s = strings.ToLower(s)
	var out []string
	if strings.Contains(s, "both") || strings.Contains(s, "all") {
		return []string{agents.Claude, agents.Grok}
	}
	if strings.Contains(s, "claude") {
		out = append(out, agents.Claude)
	}
	if strings.Contains(s, "grok") {
		out = append(out, agents.Grok)
	}
	return out
}

// account is one sign-in: Claude, the Grok CLI, or Cursor Agent.
type account struct{ label, tool, path string }

// accounts is the installed CLI behind each chosen agent. Grok has two, the Grok
// CLI (grok.com account) and Cursor Agent (cursor.com account), and each that is
// installed gets its own sign-in. When no Grok CLI is installed, setup offers to
// install grok.
func accounts(in *bufio.Reader, opt Options, cfg config.Config, tools []string) []account {
	var list []account
	for _, tool := range tools {
		switch tool {
		case agents.Claude:
			info, err := agents.Find(tool, cfg.ClaudePath)
			if err != nil {
				info, err = offerInstall(tool, cfg.ClaudePath, err, in, opt)
			}
			if err != nil {
				fmt.Fprintf(opt.Out, "%s is not installed (%v). Install it and rerun setup.\n", tool, err)
				continue
			}
			list = append(list, account{"claude", tool, info.Path})
		case agents.Grok:
			grok, cursor := agents.GrokCLIs(cfg.GrokPath, cfg.CursorPath)
			if grok == nil && cursor == nil {
				if _, err := offerInstall(tool, cfg.GrokPath, fmt.Errorf("neither grok nor cursor-agent found"), in, opt); err == nil {
					agents.ForgetCached()
					grok, cursor = agents.GrokCLIs(cfg.GrokPath, cfg.CursorPath)
				} else {
					fmt.Fprintf(opt.Out, "grok is not installed (%v). Install grok or cursor-agent and rerun setup.\n", err)
				}
			}
			if grok != nil {
				list = append(list, account{"grok", tool, grok.Path})
			}
			if cursor != nil {
				list = append(list, account{"cursor-agent (Cursor account)", tool, cursor.Path})
			}
		}
	}
	return list
}

// askModel lists the models the chosen agents offer and returns the pick: a
// number from the list or a typed model id. Blank keeps the current default.
func askModel(in *bufio.Reader, out io.Writer, cfg config.Config, tools []string) (string, string) {
	var list []agents.Model
	for _, tool := range tools {
		switch tool {
		case agents.Claude:
			if info, err := agents.Find(tool, cfg.ClaudePath); err == nil {
				if m, err := agents.ClaudeModels(info.Path); err == nil {
					list = append(list, m...)
				}
			}
		case agents.Grok:
			list = append(list, agents.GrokModelList(cfg.GrokPath, cfg.CursorPath)...)
		}
	}
	current := cfg.Model
	if current == "" {
		current = "the agent's own default"
	}
	fmt.Fprintf(out, "Default model for new sessions (now %s):\n", current)
	for i, m := range list {
		fmt.Fprintf(out, "  %2d. %s (%s)\n", i+1, m.ID, m.Tool)
	}
	fmt.Fprint(out, "Number or model id (blank to keep): ")
	line, _ := in.ReadString('\n')
	model := pickModel(strings.TrimSpace(line), list)
	for _, m := range list {
		if m.ID == model {
			return model, m.Tool
		}
	}
	return model, ""
}

// pickModel resolves a number from list, or returns the text as a model id.
func pickModel(text string, list []agents.Model) string {
	if n, err := strconv.Atoi(text); err == nil {
		if n >= 1 && n <= len(list) {
			return list[n-1].ID
		}
		return ""
	}
	return text
}

// offerInstall asks whether to install a missing agent, runs the installer
// and looks for the tool again. -y counts as yes.
func offerInstall(tool, path string, notFound error, in *bufio.Reader, opt Options) (agents.Info, error) {
	command := agents.InstallCommand(tool)
	if command == "" {
		return agents.Info{}, notFound
	}
	fmt.Fprintf(opt.Out, "%s is not installed. Install it now with `%s`? [Y/n] ", tool, command)
	if !opt.Yes && !answer(in, true) {
		return agents.Info{}, notFound
	}
	if opt.Yes {
		fmt.Fprintln(opt.Out, "yes")
	}
	if strings.HasPrefix(command, "brew ") {
		if _, err := exec.LookPath("brew"); err != nil {
			return agents.Info{}, fmt.Errorf("Homebrew is not installed; see https://brew.sh")
		}
	}
	if err := opt.Install(command); err != nil {
		return agents.Info{}, fmt.Errorf("the installer failed: %w", err)
	}
	return agents.Find(tool, path)
}

// answer reads one line and reports yes. An empty line gives def.
func answer(in *bufio.Reader, def bool) bool {
	line, _ := in.ReadString('\n')
	line = strings.TrimSpace(strings.ToLower(line))
	if line == "" {
		return def
	}
	return line == "y" || line == "yes"
}
