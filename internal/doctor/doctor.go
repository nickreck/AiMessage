// Package doctor reports whether the install can run sessions.
package doctor

import (
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/nickreck/agentctl/internal/agents"
	"github.com/nickreck/agentctl/internal/config"
	"github.com/nickreck/agentctl/internal/memory"
	"github.com/nickreck/agentctl/internal/paths"
)

// Report is a plain-text health check.
func Report(cfg config.Config, mem *memory.Service) string {
	var b strings.Builder
	line := func(ok bool, name, detail string) {
		mark := "✓"
		if !ok {
			mark = "✗"
		}
		fmt.Fprintf(&b, "%s %s", mark, name)
		if detail != "" {
			fmt.Fprintf(&b, " — %s", detail)
		}
		b.WriteByte('\n')
	}
	_, err := exec.LookPath("git")
	line(err == nil, "git", errString(err))
	_, err = exec.LookPath("gh")
	line(err == nil, "gh", errString(err))
	for _, tool := range []string{agents.Claude, agents.Grok} {
		path := cfg.ClaudePath
		if tool == agents.Grok {
			path = cfg.GrokPath
		}
		info, ferr := agents.Find(tool, path)
		if ferr != nil {
			line(false, tool, ferr.Error())
			continue
		}
		ok, aerr := agents.Authenticated(tool, info.Path)
		detail := info.Path
		if aerr != nil {
			detail = aerr.Error()
		} else if !ok {
			detail += " (signed out)"
		} else {
			detail += " (signed in)"
		}
		line(ferr == nil && ok, tool, detail)
	}
	if mem != nil {
		st, err := mem.Status()
		if err != nil {
			line(false, "memory", err.Error())
		} else {
			m := st.(map[string]any)
			line(true, "memory", fmt.Sprintf("embedder %v", m["embedder"]))
		}
	}
	if cfg.MemoryEnabled {
		exe, _ := os.Executable()
		wired := memory.Wired(exe)
		detail := "hooks and MCP server installed"
		if !wired {
			detail = "hooks or MCP server missing; restart the daemon or run agentctl setup"
		}
		line(wired, "memory wiring", detail)
	}
	line(true, "log", paths.DaemonLog())
	if _, err := exec.LookPath("lazygit"); err != nil {
		line(false, "lazygit", "optional")
	} else {
		line(true, "lazygit", "")
	}
	return b.String()
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
