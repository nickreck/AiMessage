package daemon

import (
	"context"
	"time"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/grokaccess"
)

// captureLoop turns queued session transcripts into memory records using a
// headless agent. Hooks only enqueue, so they return immediately.
func (s *Server) captureLoop() {
	// The daemon owns the semantic embedder: it downloads the model in the
	// background and re-embeds older vectors once the model is live.
	if cfg, err := s.store.LoadConfig(); err == nil {
		s.applyConfig(cfg)
	}
	s.mem.StartEmbedderSetup()
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-s.quit:
			return
		case <-tick.C:
			s.mem.RunCapture(s.summarize)
		}
	}
}

// applyConfig pushes settings the daemon acts on right away into the services
// that use them; a server without memory (a unit test's) has none to push to.
func (s *Server) applyConfig(cfg config.Config) {
	if s.mem != nil {
		s.mem.SetEmbedderMode(cfg.Embedder)
	}
}

func (s *Server) summarize(prompt string) (string, error) {
	cfg, err := s.store.LoadConfig()
	if err != nil {
		return "", err
	}
	var last error
	for _, tool := range []string{agents.Claude, agents.Grok} {
		out, err := grokaccess.AskTool(context.Background(), s.sess.GrokAccess, cfg, tool, prompt, 90*time.Second)
		if err == nil {
			return out, nil
		}
		last = err
	}
	return "", last
}
