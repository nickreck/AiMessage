package daemon

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"

	"net/http"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/paths"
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

// CursorTool names the Cursor Agent CLI in GET /v1/tools. It is a second sign-in
// for the grok agent, not a separate agent.
const CursorTool = "cursor"

type installSpec struct{ hint, command, login string }

var toolInstall = map[string]installSpec{
	agents.Claude: {
		hint:    "Install Claude Code: curl -fsSL https://claude.ai/install.sh | bash",
		command: agents.InstallCommand(agents.Claude),
		login:   "claude auth login",
	},
	agents.Grok: {
		hint:    "Install Grok Build with Homebrew: brew install --cask grok-build",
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
			info, err := agents.Find(tool, configured)
			if tool == agents.Grok {
				// The grok entry is the Grok CLI itself; Cursor Agent has its own row.
				grok, _ := agents.GrokCLIs(cfg.GrokPath, cfg.CursorPath)
				if grok == nil {
					info, err = agents.Info{}, fmt.Errorf("grok not found")
					if _, cursor := agents.GrokCLIs(cfg.GrokPath, cfg.CursorPath); cursor != nil {
						item.InstallHint = "Optional: Cursor Agent already runs Grok models. " + item.InstallHint
					}
				} else {
					info, err = *grok, nil
				}
			}
			if err != nil {
				item.Err = err.Error()
			} else {
				item.Found = true
				item.Path = info.Path
				item.Version = toolVersion(info.Path)
				item.Auth, _ = agents.Authenticated(tool, info.Path)
			}
			out[i] = item
		}()
	}
	wg.Wait()
	if _, cursor := agents.GrokCLIs(cfg.GrokPath, cfg.CursorPath); cursor != nil {
		item := ToolInfo{Name: CursorTool, Found: true, Path: cursor.Path, Version: toolVersion(cursor.Path),
			InstallHint: "Cursor Agent runs Grok models listed for a Cursor account.", LoginCommand: "cursor-agent login"}
		item.Auth, _ = agents.Authenticated(agents.Grok, cursor.Path)
		for _, e := range cfg.Tools {
			item.Enabled = item.Enabled || e == agents.Grok
		}
		out = append(out, item)
	}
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
	if spec.command == "" {
		writeErr(w, http.StatusBadRequest, "no automatic installer for "+tool+". "+spec.hint)
		return
	}
	tid, err := s.sess.StartTerminal("install", paths.Home(), []string{"/bin/sh", "-c", spec.command})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, ToolInstallReply{ID: tid, Kind: "install", Command: spec.command})
}
