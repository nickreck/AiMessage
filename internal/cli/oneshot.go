package cli

import (
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/client"
	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/gitx"
	"github.com/nickreck/aimessage/internal/id"
)

// conversation keeps one provider session per repo and tool so shell turns
// continue where the last one left off.
type conversation struct {
	ids     map[string]string
	started map[string]bool
	repo    string // shell /repo override
	model   string // shell /model override; the global default is untouched
}

func newConversation() *conversation {
	return &conversation{ids: map[string]string{}, started: map[string]bool{}}
}

type shotOptions struct {
	tool, model, repo string
	prompt            string
	cont              bool // -c: continue the tool's latest conversation in this repo
	fresh             bool // -n: start a new conversation
}

func parseShot(args []string) (shotOptions, error) {
	var o shotOptions
	var words []string
	for i := 0; i < len(args); i++ {
		next := func() (string, error) {
			if i+1 >= len(args) {
				return "", usageErr(args[i] + " needs a value")
			}
			i++
			return args[i], nil
		}
		var err error
		switch args[i] {
		case "-t", "--tool":
			o.tool, err = next()
		case "-m", "--model":
			o.model, err = next()
		case "-r", "--repo":
			o.repo, err = next()
		case "-c", "--continue":
			o.cont = true
		case "-n", "--new":
			o.fresh = true
		case "-p", "--prompt", "--":
			if args[i] == "--" {
				words = append(words, args[i+1:]...)
				i = len(args)
				continue
			}
			var p string
			p, err = next()
			words = append(words, p)
		default:
			words = append(words, args[i])
		}
		if err != nil {
			return o, err
		}
	}
	o.prompt = strings.TrimSpace(strings.Join(words, " "))
	if o.cont && o.fresh {
		return o, usageErr("-c and -n cannot be combined")
	}
	return o, nil
}

// oneShot runs the agent in this terminal without creating a daemon session.
func oneShot(args []string) int {
	return runShot(args, nil)
}

func runShot(args []string, conv *conversation) int {
	o, err := parseShot(args)
	if err != nil {
		return exitFor(err)
	}
	if err := ensureDaemon(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintln(os.Stderr, client.FormatError(err))
		return 1
	}
	if o.repo == "" && conv != nil {
		o.repo = conv.repo
	}
	if o.model == "" && conv != nil {
		o.model = conv.model
	}
	if o.fresh && conv != nil {
		*conv = conversation{ids: map[string]string{}, started: map[string]bool{}, repo: conv.repo, model: conv.model}
	}
	dir, err := shotDir(o.repo, cfg)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	model := o.model
	if model == "" {
		model = cfg.Model
	}
	tool := o.tool
	if tool == "" || tool == "auto" {
		tool = agents.Pick(cfg.AgentPaths(), model, cfg.DefaultTool())
	}
	if owner := agents.OwnerOf(cfg.AgentPaths(), model); o.model == "" && owner != "" && owner != tool {
		model = ""
	}
	code, _ := runAgent(cfg, tool, model, dir, o.prompt, conv, o.cont)
	if code == 0 || code == 130 {
		return code
	}
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		return code
	}
	other := agents.Grok
	if tool == agents.Grok {
		other = agents.Claude
	}
	if !cfg.ToolEnabled(other) {
		return code
	}
	if !confirm(fmt.Sprintf("%s failed. Try %s instead?", tool, other)) {
		return code
	}
	code, _ = runAgent(cfg, other, "", dir, o.prompt, conv, o.cont)
	return code
}

// runAgent reports the exit code and whether it failed within a few seconds,
// which usually means a launch or auth problem rather than a finished turn.
func runAgent(cfg config.Config, tool, model, dir, prompt string, conv *conversation, cont bool) (int, bool) {
	configured := cfg.ClaudePath
	if tool == agents.Grok {
		configured = cfg.GrokPath
	}
	info, err := agents.FindCached(tool, configured)
	if tool == agents.Grok {
		info, err = agents.GrokBin(cfg.GrokPath, cfg.CursorPath, model)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1, true
	}
	l := agents.Launch{Bin: info.Path, Model: model, Prompt: prompt, WorkDir: dir}
	if cont {
		l.Extra = append(l.Extra, "--continue")
	} else if conv != nil {
		key := dir + "\x00" + tool
		if conv.ids[key] == "" {
			conv.ids[key] = id.UUID()
		}
		l.SessionID = conv.ids[key]
		l.Resume = conv.started[key]
		defer func() { conv.started[key] = true }()
	}
	argv, err := agents.Command(tool, l)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1, true
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	cmd.Env = append(os.Environ(), "AIMESSAGE_ONESHOT=1")
	start := time.Now()
	err = cmd.Run()
	quick := time.Since(start) < 5*time.Second
	if err == nil {
		return 0, false
	}
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), quick
	}
	fmt.Fprintln(os.Stderr, err)
	return 1, true
}

// shotDir is the named repo, else the current directory when it is a git
// repo, else the active repo, else the current directory.
func shotDir(repo string, cfg config.Config) (string, error) {
	if repo == "" {
		if wd, err := os.Getwd(); err == nil {
			if _, err := gitx.Run(wd, "rev-parse", "--show-toplevel"); err == nil {
				return wd, nil
			}
		}
		repo = cfg.ActiveRepo
	}
	if repo == "" {
		return os.Getwd()
	}
	var body struct {
		Repos []config.Repo `json:"repos"`
	}
	if err := client.Do(http.MethodGet, "/v1/repos", nil, &body); err != nil {
		return "", err
	}
	for _, r := range body.Repos {
		if r.Name == repo || r.Path == repo {
			return r.Path, nil
		}
	}
	return "", fmt.Errorf("no repo named %q (aimessage repo ls)", repo)
}

const modelUsage = "/model [NAME | --clear | --default NAME]"

// shellModel handles /model. NAME applies to this shell only, so the global
// default stays as it was; --default changes the default for everyone.
func shellModel(args []string, conv *conversation) error {
	switch {
	case len(args) == 0:
		cfg, err := loadConfig()
		if err != nil {
			return err
		}
		def := cfg.Model
		if def == "" {
			def = "(none)"
		}
		if conv.model == "" {
			fmt.Printf("model: %s (default)\n", def)
		} else {
			fmt.Printf("model: %s (this shell; default %s)\n", conv.model, def)
		}
	case len(args) == 1 && args[0] == "--clear":
		conv.model = ""
		fmt.Println("This shell now uses the default model.")
	case len(args) == 2 && args[0] == "--default":
		if Run([]string{"model", args[1]}) != 0 {
			return fmt.Errorf("could not set the default model")
		}
	case len(args) == 1 && !strings.HasPrefix(args[0], "-"):
		conv.model = args[0]
		fmt.Printf("This shell will use %s (the default is unchanged; /model --default %s changes it).\n", args[0], args[0])
	default:
		return usageErr(modelUsage)
	}
	return nil
}
