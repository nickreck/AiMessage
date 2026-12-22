package daemon

import (
	"context"
	"fmt"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/grokaccess"
	"github.com/nickreck/guild/internal/headless"
)

func (s *Server) grokRefused() bool {
	return s.sess.GrokAccess != nil && s.sess.GrokAccess.Refused()
}

// agentPaths are the configured CLIs, with grok models looked up in Cursor Agent's list while
// Grok Build refuses the account.
func (s *Server) agentPaths(cfg config.Config) agents.Paths {
	p := cfg.AgentPaths()
	p.Cursor = s.grokRefused()
	return p
}

// grokModels are the models the grok tool offers: Cursor Agent's while Grok Build refuses the
// account and a distinct Cursor Agent is installed, Grok Build's otherwise.
func (s *Server) grokModels(cfg config.Config) []agents.Model {
	if s.grokRefused() && agents.CursorFallback(cfg.GrokPath) != "" {
		return agents.CursorModelList(cfg.GrokPath)
	}
	return agents.GrokModelList(cfg.GrokPath)
}

// ask runs a one-shot prompt on tool. The grok tool goes through GrokAccess, so it runs on
// Cursor Agent while Grok Build refuses the account.
func (s *Server) ask(cfg config.Config, tool, prompt string, timeout time.Duration) (string, error) {
	if tool == agents.Grok && s.sess.GrokAccess != nil {
		return grokaccess.Ask(context.Background(), s.sess.GrokAccess, cfg.GrokPath, "", prompt, timeout)
	}
	info, err := agents.FindAny(tool, cfg.ClaudePath, cfg.GrokPath)
	if err != nil {
		return "", fmt.Errorf("finding %s: %w", tool, err)
	}
	return headless.Run(tool, info.Path, prompt, timeout)
}
