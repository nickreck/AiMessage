package daemon

import (
	"context"
	"log/slog"
	"time"

	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/naming"
	"github.com/nickreck/guild/internal/store"
)

// nameTimeout bounds the call that names a commission or errand; the first-words name stays on failure.
const nameTimeout = 45 * time.Second

// nameWithClaude is the namer the daemon runs with: Claude's cheapest model.
func (s *Server) nameWithClaude(prompt string) string {
	return naming.Name(s.bin("claude"), prompt, nameTimeout)
}

// sizeTimeout bounds the call that sizes a commission for its planning estimate.
const sizeTimeout = 60 * time.Second

// sizeWithClaude is the sizer the daemon runs with: Claude's cheapest model.
func (s *Server) sizeWithClaude(ctx context.Context, title, objective string) (int, error) {
	return naming.SizeWork(ctx, s.bin("claude"), title, objective, sizeTimeout)
}

// estimatePlanning records the forecast of a new commission's planning phase, from the cheap
// model's guess of its size. When the guess fails the forecast assumes a plan of two pieces.
func (s *Server) estimatePlanning(ctx context.Context, workID, title, objective string) {
	if s.sizer == nil {
		return
	}
	guess, err := s.sizer(ctx, title, objective)
	if ctx.Err() != nil {
		return // shutting down: a later start does not estimate again, so the commission has none
	}
	by := naming.CheapModel
	if err != nil {
		slog.Debug("sizing commission", "id", workID, "err", err)
		guess, by = 0, ""
	}
	if err := s.workSvc().RecordPlanningEstimate(workID, guess, by); err != nil {
		slog.Warn("planning estimate", "id", workID, "err", err)
	}
}

// nameSession gives an errand started without a name one made from its prompt. placeholder is
// the first-words name it was created with; a name the owner set since is kept.
func (s *Server) nameSession(id, placeholder, prompt string) {
	if s.namer == nil {
		return
	}
	name := s.namer(prompt)
	if name == "" || name == placeholder {
		return
	}
	if _, err := s.sess.RenameFrom(id, placeholder, name); err != nil {
		slog.Debug("naming session", "id", id, "err", err)
	}
}

// nameWork gives a commission started without a title one made from its objective, and renames
// its master's session to match. placeholder is the first-words title it was created with.
func (s *Server) nameWork(workID, placeholder, objective string) {
	if s.namer == nil {
		return
	}
	title := s.namer(objective)
	if title == "" || title == placeholder {
		return
	}
	changed := false
	wk, err := s.store.UpdateWork(workID, func(w *store.Work) error {
		if w.Title == placeholder {
			w.Title, changed = title, true
		}
		return nil
	})
	if err != nil || !changed {
		return
	}
	if wk.ManagerSession != "" {
		_, _ = s.sess.RenameFrom(wk.ManagerSession, "Plan: "+placeholder, "Plan: "+title)
	}
	s.workChanged(workID)
}

// nameTodo gives a to-do saved without a title one made from its description, and tells the app
// to reload its to-dos. placeholder is the first-words title it was saved with.
func (s *Server) nameTodo(id, placeholder, describe string) {
	if s.namer == nil {
		return
	}
	title := s.namer(describe)
	if title == "" || title == placeholder {
		return
	}
	if changed, err := s.store.RenameTodoFrom(id, placeholder, title); err != nil || !changed {
		return
	}
	s.bus.Publish(events.Event{Type: "todos", Data: map[string]string{"id": id}})
}
