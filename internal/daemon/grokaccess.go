package daemon

import (
	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
)

// grokModels are the models the grok tool offers: Cursor Agent's while Grok Build refuses the
// account and a distinct Cursor Agent is installed, Grok Build's otherwise.
func (s *Server) grokModels(cfg config.Config) []agents.Model {
	if s.sess.GrokAccess.Refused() && agents.CursorFallback(cfg.GrokPath) != "" {
		return agents.CursorModelList(cfg.GrokPath)
	}
	return agents.GrokModelList(cfg.GrokPath)
}
