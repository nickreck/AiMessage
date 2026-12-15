// Package doctor reports whether the install can run sessions.
package doctor

import (
	"fmt"
	"os/exec"
	"strings"

	"github.com/nickreck/aimessage/internal/agents"
	"github.com/nickreck/aimessage/internal/config"
	"github.com/nickreck/aimessage/internal/memory"
	"github.com/nickreck/aimessage/internal/paths"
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
	type cli struct {
		name, tool string
		info       agents.Info
		err        error
	}
	var clis []cli
	ci, cerr := agents.FindAny(agents.Claude, cfg.ClaudePath, "", "")
	clis = append(clis, cli{agents.Claude, agents.Claude, ci, cerr})
	grok, cursor := agents.GrokCLIs(cfg.GrokPath, cfg.CursorPath)
	switch {
	case grok == nil && cursor == nil:
		clis = append(clis, cli{agents.Grok, agents.Grok, agents.Info{}, fmt.Errorf("neither grok nor cursor-agent found (%s)", agents.InstallCommand(agents.Grok))})
	default:
		if grok != nil {
			clis = append(clis, cli{agents.Grok, agents.Grok, *grok, nil})
		}
		if cursor != nil {
			clis = append(clis, cli{agents.CursorBin, agents.Grok, *cursor, nil})
		}
	}
	for _, c := range clis {
		if c.err != nil {
			line(false, c.name, c.err.Error())
			continue
		}
		ok, aerr := agents.Authenticated(c.tool, c.info.Path)
		detail := c.info.Path
		if aerr != nil {
			detail = aerr.Error()
		} else if !ok {
			detail += " (signed out)"
		} else {
			detail += " (signed in)"
		}
		line(ok, c.name, detail)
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
		exe, _ := memory.StableExe()
		wired := memory.Wired(exe)
		detail := "hooks and MCP server installed"
		if !wired {
			detail = "hooks or MCP server missing; restart the daemon or run aimessage setup"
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
