package work

import (
	"log/slog"
	"strings"

	"github.com/nickreck/guild/internal/store"
)

// Ways a session is relaunched (session_relaunched's how).
const (
	RelaunchResume  = "resume"
	RelaunchRestart = "restart"
)

// Reasons for a relaunch (session_relaunched's reason).
const (
	RelaunchExited = "exited" // the session's process ended
	RelaunchOwner  = "owner"  // the owner asked for a restart
	// RelaunchManager is a restart the planner asked for (manage_session).
	RelaunchManager = "manager"
)

// SessionStartedKey is the idempotency key of a session's session_started entry.
func SessionStartedKey(session string) string { return "sessionstarted:" + session }

// SessionStarted records that the planner or the single worker of a work item started, with its
// model, effort and tool. Empty values are filled from the session's record. It is written once per
// session, however often it is called, and a failure is logged, never returned: it records, it
// drives nothing.
func (s *Service) SessionStarted(workID, session, role, model, effort, tool string) {
	if session == "" {
		return
	}
	if rec, err := s.Store.GetSession(session); err == nil {
		model, effort, tool = firstNonEmpty(model, rec.Model), firstNonEmpty(effort, rec.Effort), firstNonEmpty(tool, rec.Tool)
	}
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return
	}
	title := "The " + roleWord(w, role) + " started"
	if model != "" {
		title += " on " + model
	}
	if _, created, err := s.appendEntry(w, store.WorkEntry{Kind: KindSessionStarted, FromRole: RoleSystem, ToRole: RoleOwner, Title: title,
		Data:    map[string]any{"session": session, "role": role, "model": model, "effort": effort, "tool": tool},
		IdemKey: SessionStartedKey(session)}); err != nil {
		slog.Warn("work: a ledger note could not be written", "work", w.ID, "kind", KindSessionStarted, "err", err)
	} else if created {
		s.changed(workID)
	}
}

// SessionRelaunched records one attempt to relaunch a session of a work item: how is
// RelaunchResume or RelaunchRestart, reason why it was relaunched, and failed the error of an
// attempt that did not work (nil when it did). Best effort, like SessionStarted.
func (s *Service) SessionRelaunched(workID, session, role, how, reason string, failed error) {
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return
	}
	verb := "resumed"
	if how == RelaunchRestart {
		verb = "restarted"
	}
	title := "The " + roleWord(w, role) + " was " + verb
	data := map[string]any{"session": session, "role": role, "how": how, "reason": reason, "ok": failed == nil}
	body := ""
	if failed != nil {
		title = "The " + roleWord(w, role) + " could not be " + verb
		body = store.Excerpt(failed.Error(), store.ToolCallErrorMax)
		data["error"] = body
	}
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindSessionRelaunched, FromRole: RoleSystem, ToRole: RoleOwner, Title: title, Body: body, Data: data}); err != nil {
		slog.Warn("work: a ledger note could not be written", "work", w.ID, "kind", KindSessionRelaunched, "err", err)
		return
	}
	s.changed(workID)
}

// ModelChanged records that the owner switched a session of a work item from one model to another
// on its own conversation. An empty from means the session ran on the tool's default. Each switch is
// its own entry. Best effort, like SessionStarted.
func (s *Service) ModelChanged(workID, session, role, from, to string) {
	w, err := s.Store.GetWork(workID)
	if err != nil {
		return
	}
	was := "the default"
	if from != "" {
		was = from
	}
	title := "The " + roleWord(w, role) + " now runs on " + to + " (was " + was + ")"
	if _, _, err := s.appendEntry(w, store.WorkEntry{Kind: KindModelChanged, FromRole: RoleSystem, ToRole: RoleOwner, Title: title,
		Data: map[string]any{"session": session, "role": role, "from": from, "to": to}}); err != nil {
		slog.Warn("work: a ledger note could not be written", "work", w.ID, "kind", KindModelChanged, "err", err)
		return
	}
	s.changed(workID)
}

// roleWord names a role in plain words for the owner.
func roleWord(w store.Work, role string) string {
	switch role {
	case RoleManager:
		return "planner"
	case RoleReviewer:
		return "reviewer"
	case RoleWorker:
		if w.IntegrationBranch != "" {
			return "builder"
		}
		return "worker"
	}
	return strings.TrimSpace(role + " session")
}
