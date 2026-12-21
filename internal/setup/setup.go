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

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/shell"
	"github.com/nickreck/guild/internal/store"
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
	// Upgrade runs `cursor-agent upgrade` (the path is the argument) to port a
	// Cursor Agent install to Grok Build. Nil runs it with the terminal attached.
	Upgrade func(cursorBin string) error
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
			argv := shell.Argv(command)
			c := exec.Command(argv[0], argv[1:]...)
			c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
			return c.Run()
		}
	}
	if opt.Upgrade == nil {
		opt.Upgrade = func(bin string) error {
			c := exec.Command(bin, "upgrade")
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
					login = exec.Command(acct.path, agents.ClaudeLoginArgs("")...)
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
	model := strings.TrimSpace(opt.Model)
	if model == "" && !opt.Yes {
		model = askModel(in, opt.Out, cfg, tools)
	}
	if model != "" {
		cfg.Model = model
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

// account is one sign-in: Claude or Grok Build.
type account struct{ label, tool, path string }

// accounts is the installed CLI behind each chosen agent. For grok it is Grok
// Build only. When it is missing, a Cursor Agent install is ported to it with
// `cursor-agent upgrade`; failing that, setup asks to install Grok Build.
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
			info, err := EnsureGrokBuild(in, opt, cfg.GrokPath)
			if err != nil {
				fmt.Fprintf(opt.Out, "Grok Build is not installed (%v). Install it and rerun setup.\n", err)
				continue
			}
			list = append(list, account{"grok", tool, info.Path})
		}
	}
	return list
}

// EnsureGrokBuild finds Grok Build. If it is missing and Cursor Agent is
// installed, it runs `cursor-agent upgrade` to port it. If that does not leave
// Grok Build installed, it asks to install it (-y counts as yes).
func EnsureGrokBuild(in *bufio.Reader, opt Options, grokPath string) (agents.Info, error) {
	info, err := agents.Find(agents.Grok, grokPath)
	if err == nil {
		return info, nil
	}
	if cursor := agents.CursorAgent(); cursor != "" {
		fmt.Fprintf(opt.Out, "Cursor Agent is installed; porting it to Grok Build with `%s upgrade`.\n", cursor)
		if uerr := opt.Upgrade(cursor); uerr != nil {
			fmt.Fprintf(opt.Out, "cursor-agent upgrade failed: %v\n", uerr)
		}
		agents.ForgetCached()
		if info, err = agents.Find(agents.Grok, grokPath); err == nil {
			return info, nil
		}
	}
	info, err = offerInstall(agents.Grok, grokPath, err, in, opt)
	if err == nil {
		agents.ForgetCached()
	}
	return info, err
}

// askModel lists the models the chosen agents offer and returns the pick: a
// number from the list or a typed model id. Blank keeps the current default.
func askModel(in *bufio.Reader, out io.Writer, cfg config.Config, tools []string) string {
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
			list = append(list, agents.GrokModelList(cfg.GrokPath)...)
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
	return pickModel(strings.TrimSpace(line), list)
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
	fmt.Fprintf(opt.Out, "%s is not installed. Install it now with `%s`? [Y/n] ", displayName(tool), command)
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

// displayName is what the user knows a tool as.
func displayName(tool string) string {
	if tool == agents.Grok {
		return "Grok Build"
	}
	return tool
}
