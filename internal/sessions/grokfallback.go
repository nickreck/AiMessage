package sessions

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/nickreck/guild/internal/agents"
	"github.com/nickreck/guild/internal/chat"
	"github.com/nickreck/guild/internal/config"
	"github.com/nickreck/guild/internal/events"
	"github.com/nickreck/guild/internal/status"
	"github.com/nickreck/guild/internal/store"
)

// handoverTranscriptBytes is how much of the earlier conversation Cursor Agent is given when it
// takes a chat over from Grok Build.
const handoverTranscriptBytes = 16000

// grokRefusedNow reports whether Grok Build refused the account within the last day.
func (m *Manager) grokRefusedNow() bool {
	return m.GrokAccess != nil && m.GrokAccess.Refused()
}

// agentPaths are the configured CLIs, with grok models looked up in Cursor Agent's list while
// Grok Build refuses the account.
func (m *Manager) agentPaths(cfg config.Config) agents.Paths {
	p := cfg.AgentPaths()
	p.Cursor = m.grokRefusedNow()
	return p
}

// grokProgram is the CLI a grok session launches on. A session keeps the one it started on, so
// its conversation can be opened again; one that starts a new conversation while Grok Build
// refuses the account goes to Cursor Agent. It records the choice on sess, and drops a model
// Cursor Agent does not have so it runs on its own default.
func (m *Manager) grokProgram(cfg config.Config, sess *store.Session, resume bool) (agents.Info, error) {
	cursor := sess.AgentCLI == agents.CursorBin || (!resume && m.grokRefusedNow())
	info, err := agents.GrokCLIFor(cfg.GrokPath, cursor)
	if err != nil {
		return agents.Info{}, fmt.Errorf("finding the grok CLI: %w", err)
	}
	sess.AgentCLI = info.CLI
	if info.CLI == agents.CursorBin && sess.Model != "" && !cursorLists(cfg.GrokPath, sess.Model) {
		sess.Activity = strings.TrimSpace(sess.Activity + " Cursor Agent has no " + sess.Model + ", so it uses its default model.")
		sess.Model = ""
	}
	return info, nil
}

func cursorLists(grokPath, model string) bool {
	for _, mod := range agents.CursorModelList(grokPath) {
		if mod.ID == model {
			return true
		}
	}
	return false
}

// onPromptError hands a Grok Build chat whose message was refused because the account has no
// Grok Build over to Cursor Agent: the same thread, a new conversation for the agent, and the
// refused message sent again with what came before it. ch is the chat that refused: one a relaunch
// retired, or one that is no longer the session's, is ignored.
func (m *Manager) onPromptError(id string, ch *chat.Chat, errText, prompt string) {
	if m.GrokAccess == nil || ch == nil || !agents.GrokRefused(errText) {
		return
	}
	m.mu.Lock()
	if m.retired[ch] {
		m.mu.Unlock()
		return
	}
	if _, launching := m.relaunching[id]; launching {
		m.earlyRefusals[id] = promptError{chat: ch, errText: errText, prompt: prompt}
		m.mu.Unlock()
		return
	}
	lv := m.live[id]
	if lv == nil || lv.chat != ch || lv.rec.Tool != agents.Grok || lv.rec.AgentCLI == agents.CursorBin {
		m.mu.Unlock()
		return
	}
	rec := lv.rec
	thread := lv.chat.Snapshot().Messages
	m.mu.Unlock()
	if !m.recordGrokRefusal() {
		return
	}
	rec.AgentCLI = agents.CursorBin
	rec.ProviderSession = ""
	rec.Activity = m.grokFallbackNote()
	row, err := m.relaunchAs(rec, "", keepThread)
	if errors.Is(err, errLaunchInProgress) {
		slog.Warn("the session is being relaunched already, so it stays where that puts it", "session", id)
		return
	}
	if err != nil {
		m.handoverFailed(rec, err)
		return
	}
	m.announceGrokFallback(row.Session, errText)
	next, err := m.Chat(id)
	if err != nil {
		slog.Warn("the session moved to Cursor Agent has no chat", "session", id, "err", err)
		return
	}
	if err := next.Retry(handoverPrompt(thread, prompt)); err != nil {
		slog.Warn("could not send the refused message to Cursor Agent", "session", id, "err", err)
	}
}

// promptError is a message a chat's agent refused, and the reason it gave.
type promptError struct {
	chat            *chat.Chat
	errText, prompt string
}

// errLaunchInProgress is returned for a session that a launch is starting already.
var errLaunchInProgress = errors.New("already being relaunched")

// beginLaunch marks session id as being launched, so a refusal on it meanwhile is held. The token
// it returns owns the mark.
func (m *Manager) beginLaunch(id string) (uint64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, busy := m.relaunching[id]; busy {
		return 0, fmt.Errorf("session %s: %w", id, errLaunchInProgress)
	}
	m.launchSeq++
	m.relaunching[id] = m.launchSeq
	return m.launchSeq, nil
}

// endLaunch clears session id's launch mark if token still owns it, and returns the refusal held
// while it was set. Calling it again, or after a later launch took the mark, does nothing.
func (m *Manager) endLaunch(id string, token uint64) (promptError, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.relaunching[id] != token {
		return promptError{}, false
	}
	delete(m.relaunching, id)
	early, ok := m.earlyRefusals[id]
	delete(m.earlyRefusals, id)
	return early, ok
}

// actOnEarlyRefusal ends session id's launch once it is registered, and handles a message the
// new agent refused before then.
func (m *Manager) actOnEarlyRefusal(id string, token uint64) {
	if early, ok := m.endLaunch(id, token); ok {
		go m.onPromptError(id, early.chat, early.errText, early.prompt)
	}
}

// handoverFailed records a session whose agent was ended for Cursor Agent to take over, but
// Cursor Agent could not start: it says so instead of going quiet.
func (m *Manager) handoverFailed(rec store.Session, err error) {
	slog.Warn("could not move the session to Cursor Agent", "session", rec.ID, "err", err)
	rec, _ = applyStored(rec, m.timeNow(), status.Event{Kind: status.LaunchFailed, Source: "grok_fallback"})
	rec.Activity = "Grok Build isn't available for this account yet, and Cursor Agent could not be started."
	if serr := m.store.SaveSession(rec); serr != nil {
		slog.Warn("could not save the session Cursor Agent failed to take over", "session", rec.ID, "err", serr)
	}
	m.publish(rec, false)
	m.bus.Publish(events.Event{Type: "toast", Data: map[string]string{
		"id": rec.ID, "name": rec.Name, "message": rec.Name + ": " + rec.Activity,
	}})
}

// tryGrokFallback starts a Grok Build terminal session that just exited on the account's refusal
// again on Cursor Agent, with its first prompt. It reports whether it did.
func (m *Manager) tryGrokFallback(rec store.Session, code int, tail string) bool {
	if m.GrokAccess == nil || code == 0 || rec.Tool != agents.Grok || rec.Mode == ModeChat ||
		rec.AgentCLI == agents.CursorBin || !agents.GrokRefused(stripANSI(tail)) {
		return false
	}
	if !m.recordGrokRefusal() {
		return false
	}
	rec.AgentCLI = agents.CursorBin
	rec.ProviderSession = ""
	rec.Activity = m.grokFallbackNote()
	row, err := m.relaunch(rec, "", false)
	if err != nil {
		slog.Warn("could not start the session again on Cursor Agent", "session", rec.ID, "err", err)
		return false
	}
	m.announceGrokFallback(row.Session, fmt.Sprintf("exit %d", code))
	return true
}

// recordGrokRefusal remembers that Grok Build refused the account, and reports whether a Cursor
// Agent distinct from Grok Build is there to take over.
func (m *Manager) recordGrokRefusal() bool {
	if err := m.GrokAccess.RecordRefusal(); err != nil {
		slog.Warn("Grok Build's refusal was not saved, so it will be tried again on the next launch", "err", err)
	}
	return agents.CursorFallback(configOrEmpty(m.store).GrokPath) != ""
}

// grokFallbackNote says what happened and when Grok Build is tried again, in local time.
func (m *Manager) grokFallbackNote() string {
	const note = "Grok Build isn't available for this account yet; continuing on Cursor Agent. "
	at := m.GrokAccess.RetryAt()
	if at.IsZero() {
		return note + "Guild tries Grok Build again on the next launch."
	}
	return note + "Guild tries Grok Build again after " + at.Local().Format("Mon Jan 2 15:04") + "."
}

func (m *Manager) announceGrokFallback(rec store.Session, detail string) {
	m.event(rec.ID, "grok_fallback", agents.Grok, agents.CursorBin, detail)
	slog.Info("Grok Build refused the account; the session continues on Cursor Agent", "session", rec.ID)
	m.bus.Publish(events.Event{Type: "toast", Data: map[string]string{
		"id": rec.ID, "name": rec.Name, "message": rec.Name + ": " + m.grokFallbackNote(),
	}})
}

// handoverPrompt is the refused prompt, preceded by the conversation before it when there was one,
// so the agent taking over knows where things stand.
func handoverPrompt(thread []chat.Message, prompt string) string {
	earlier := strings.TrimSpace(chat.TranscriptOf(beforeLastUserMessage(thread), handoverTranscriptBytes))
	if earlier == "" {
		return prompt
	}
	return "You are taking over this conversation from Grok Build, which is not available for this account. " +
		"Here is the conversation so far:\n\n" + earlier + "\n\nThe user's latest message follows.\n\n" + prompt
}

// beforeLastUserMessage is the thread up to its last user message, which is the refused one.
func beforeLastUserMessage(thread []chat.Message) []chat.Message {
	for i := len(thread) - 1; i >= 0; i-- {
		if thread[i].Role == chat.RoleUser {
			return thread[:i]
		}
	}
	return thread
}
