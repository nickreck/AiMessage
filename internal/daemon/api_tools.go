package daemon

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"net/http"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/paths"
	"github.com/nickreck/guild/internal/shell"
)

// ToolInfo is one agent CLI in GET /v1/tools. The first four fields are the
// original response; the rest were added for the Tools pane and onboarding.
type ToolInfo struct {
	Name           string `json:"name"`
	Path           string `json:"path"`
	Auth           bool   `json:"authenticated"`
	Err            string `json:"error,omitempty"`
	Found          bool   `json:"found"`
	Version        string `json:"version,omitempty"`
	Enabled        bool   `json:"enabled"`
	InstallHint    string `json:"install_hint"`
	InstallCommand string `json:"install_command,omitempty"`
	LoginCommand   string `json:"login_command,omitempty"`
}

// ToolList is GET /v1/tools. Enabled keeps its original name and meaning.
type ToolList struct {
	Tools   []ToolInfo `json:"tools"`
	Enabled []string   `json:"enabled"`
}

// ToolInstallReply is POST /v1/tools/{tool}/install: the helper terminal
// running the installer; attach to /v1/terminals/{id}/attach to watch it.
type ToolInstallReply struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Command string `json:"command"`
}

// grokUpgradeAware swaps Grok Build's default install command for the one that
// upgrades Cursor Agent first when it is installed. Any other command (a test's
// stub, a different tool) is kept.
func grokUpgradeAware(tool, command string) string {
	if tool == agents.Grok && command == agents.InstallCommand(agents.Grok) {
		return agents.GrokSetupCommand()
	}
	return command
}

type installSpec struct{ hint, command, login string }

func grokInstallHint() string {
	if runtime.GOOS == "windows" {
		return "Grok Build has no Windows installer yet; install it yourself and set its path in Settings."
	}
	return "Install Grok Build with Homebrew: brew install --cask grok-build"
}

var toolInstall = map[string]installSpec{
	agents.Claude: {
		hint:    "Install Claude Code: " + agents.InstallCommand(agents.Claude),
		command: agents.InstallCommand(agents.Claude),
		login:   "claude auth login --claudeai",
	},
	agents.Grok: {
		hint:    grokInstallHint(),
		command: agents.InstallCommand(agents.Grok),
		login:   "grok login",
	},
}

func toolVersion(path string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, path, "--version").CombinedOutput()
	line := strings.TrimSpace(string(out))
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	return line
}

// toolsList is GET /v1/tools.
func (s *Server) toolsList(w http.ResponseWriter, r *http.Request) {
	cfg, _ := s.store.LoadConfig()
	writeJSON(w, http.StatusOK, toolList(cfg))
}

// toolList probes both agents: where each is, its version and sign-in state.
func toolList(cfg config.Config) ToolList {
	names := []string{agents.Claude, agents.Grok}
	out := make([]ToolInfo, len(names))
	var wg sync.WaitGroup
	for i, tool := range names {
		wg.Add(1)
		go func() {
			defer wg.Done()
			configured := cfg.ClaudePath
			if tool == agents.Grok {
				configured = cfg.GrokPath
			}
			spec := toolInstall[tool]
			item := ToolInfo{Name: tool, InstallHint: spec.hint, InstallCommand: spec.command, LoginCommand: spec.login}
			for _, e := range cfg.Tools {
				if e == tool {
					item.Enabled = true
				}
			}
			if tool == agents.Grok {
				item.InstallCommand = grokUpgradeAware(tool, item.InstallCommand)
				if agents.CursorAgent() != "" {
					item.InstallHint = "Cursor Agent is installed; installing upgrades it to Grok Build."
				}
			}
			info, err := agents.Find(tool, configured)
			if err != nil {
				item.Err = err.Error()
			} else {
				item.Found = true
				item.Path = info.Path
				item.Version = toolVersion(info.Path)
				item.Auth, _ = agents.AuthenticatedWithin(tool, info.Path, 8*time.Second)
			}
			out[i] = item
		}()
	}
	wg.Wait()
	enabled := cfg.Tools
	if enabled == nil {
		enabled = []string{}
	}
	return ToolList{Tools: out, Enabled: enabled}
}

// installTool is POST /v1/tools/{tool}/install. It runs the installer in a
// helper terminal so the user sees the output and any prompts.
func (s *Server) installTool(w http.ResponseWriter, r *http.Request) {
	tool := r.PathValue("tool")
	if !validTool(w, tool) {
		return
	}
	spec := toolInstall[tool]
	spec.command = grokUpgradeAware(tool, spec.command)
	if spec.command == "" {
		writeErr(w, http.StatusBadRequest, "no automatic installer for "+tool+". "+spec.hint)
		return
	}
	tid, err := s.sess.StartTerminal("install", paths.Home(), shell.Argv(spec.command))
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ToolInstallReply{ID: tid, Kind: "install", Command: spec.command})
}
