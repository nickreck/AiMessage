// Package setup walks through signing in and wiring memory.
package setup

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"

	"github.com/nickreck/agentctl/internal/agents"
	"github.com/nickreck/agentctl/internal/store"
)

// Options controls a non-interactive setup.
type Options struct {
	Yes      bool
	DryRun   bool
	Tools    []string
	NoMemory bool
	In       io.Reader
	Out      io.Writer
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
		for _, tool := range tools {
			path := cfg.ClaudePath
			if tool == agents.Grok {
				path = cfg.GrokPath
			}
			info, err := agents.Find(tool, path)
			if err != nil {
				info, err = offerInstall(tool, path, err, in, opt)
			}
			if err != nil {
				fmt.Fprintf(opt.Out, "%s is not installed (%v). Install it and rerun setup.\n", tool, err)
				continue
			}
			ok, _ := agents.Authenticated(tool, info.Path)
			if !ok {
				fmt.Fprintf(opt.Out, "Sign in to %s? [y/N] ", tool)
				if opt.Yes || answer(in, false) {
					login := exec.Command(info.Path, "login")
					if tool == agents.Claude {
						login = exec.Command(info.Path, "auth", "login")
					}
					login.Stdin, login.Stdout, login.Stderr = os.Stdin, os.Stdout, os.Stderr
					_ = login.Run()
				}
			}
		}
	}
	if cfg.ReposDir == "" && !opt.Yes {
		fmt.Fprint(opt.Out, "Folder of git repositories (blank to skip): ")
		line, _ := in.ReadString('\n')
		cfg.ReposDir = strings.TrimSpace(line)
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
