package tui

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/session"
	"github.com/nickreck/agentctl/internal/store"
	"github.com/nickreck/agentctl/internal/supervisor"
	"github.com/nickreck/agentctl/internal/tools"
)

// Session layout: two info lines, then the agent panel, then the message box.
const sessionChrome = 2 + 2 + 3

func (m Model) paneWidth() int  { return max(20, m.bodyWidth()-4) }
func (m Model) paneHeight() int { return max(5, bodyHeight(m.height)-sessionChrome) }

func (m *Model) sizeViewport() {
	m.vp.Width = m.paneWidth()
	m.vp.Height = m.paneHeight()
	m.input.Width = m.paneWidth() - 4
}

func (m *Model) setScreenContent() {
	content := m.current.Screen
	if strings.TrimSpace(content) == "" {
		content = m.current.Log
	}
	if strings.TrimSpace(content) == "" {
		content = dimStyle.Render("Waiting for the agent to start…")
	}
	atBottom := m.vp.AtBottom()
	m.vp.SetContent(content)
	if atBottom || m.current.Screen != "" {
		m.vp.GotoBottom()
	}
}

func (m Model) updateSession(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "esc" {
		if m.prMode == "title" {
			m.prMode = ""
			m.input.SetValue("")
			m.input.Placeholder = "Message the agent, then press Enter"
			m.notice = ""
			return m, nil
		}
		if m.input.Value() != "" {
			m.input.SetValue("")
			return m, nil
		}
	}
	if m.keys.Match(msg, "back") == "back" && m.input.Value() == "" {
		m.pop()
		return m, m.loadDash()
	}
	switch m.keys.Match(msg, "attach", "lazygit", "editor", "pull_request", "refresh_pr", "send") {
	case "attach":
		return m, m.attach()
	case "lazygit":
		cmd, err := tools.Lazygit(m.current.Session.WorktreePath)
		if err != nil {
			m.err = err.Error()
			return m, nil
		}
		return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return toolMsg{err} })
	case "editor":
		cmd, err := tools.Neovim(m.current.Session.WorktreePath, "")
		if err != nil {
			m.err = err.Error()
			return m, nil
		}
		return m, tea.ExecProcess(cmd, func(err error) tea.Msg { return toolMsg{err} })
	case "pull_request":
		m.prMode = "title"
		m.input.SetValue("")
		m.input.Placeholder = "Pull request title"
		m.notice = "Type a title for the pull request and press Enter. Esc cancels."
		return m, nil
	case "refresh_pr":
		m.notice = "Checking GitHub for the pull request…"
		return m, m.refreshPR()
	case "send":
		text := m.input.Value()
		if m.prMode == "title" {
			title := strings.TrimSpace(text)
			if title == "" {
				return m, nil
			}
			m.prMode = ""
			m.input.SetValue("")
			m.input.Placeholder = "Message the agent, then press Enter"
			m.notice = ""
			m.confirm = &dialog{
				prompt:  "Push " + m.current.Session.Branch + " before creating the pull request?",
				yesText: "Push and create",
				noText:  "Create without pushing",
				yes:     func() tea.Cmd { return m.createPR(title, true) },
				no:      func() tea.Cmd { return m.createPR(title, false) },
			}
			return m, nil
		}
		if strings.TrimSpace(text) == "" {
			return m, nil
		}
		id := m.current.Session.ID
		m.input.SetValue("")
		return m, func() tea.Msg {
			if err := m.svc.Send(context.Background(), id, text); err != nil {
				return openedMsg{err: err}
			}
			view, err := m.svc.Open(context.Background(), id)
			return openedMsg{view: view, err: err}
		}
	}
	switch msg.String() {
	case "pgup", "pgdown", "ctrl+up", "ctrl+down":
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		return m, cmd
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m Model) attach() tea.Cmd {
	id := m.current.Session.ID
	name, err := m.svc.TmuxName(context.Background(), id)
	if err != nil {
		return func() tea.Msg { return toolMsg{err: err} }
	}
	cmd := supervisor.AttachCommand(name)
	cmd.Env = append(os.Environ(), "TMUX=")
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return toolMsg{err: err} })
}

func (m Model) refreshPR() tea.Cmd {
	id := m.current.Session.ID
	return func() tea.Msg {
		if err := m.svc.RefreshPR(context.Background(), id); err != nil {
			return openedMsg{err: err}
		}
		view, err := m.svc.Open(context.Background(), id)
		status, statusErr := m.svc.GitStatus(context.Background(), id)
		if err == nil {
			err = statusErr
		}
		return openedMsg{view: view, gitStatus: status, err: err}
	}
}

func (m Model) createPR(title string, push bool) tea.Cmd {
	id := m.current.Session.ID
	return func() tea.Msg {
		_, err := m.svc.CreatePR(context.Background(), id, session.PRRequest{Title: title, Body: "", Push: push})
		if err != nil {
			return openedMsg{err: err}
		}
		view, err := m.svc.Open(context.Background(), id)
		return openedMsg{view: view, err: err}
	}
}

func (m Model) writeSession(c *canvas) {
	s := m.current.Session
	width := m.bodyWidth()
	status := statusStyle(s.Status).Render("● " + store.StatusLabel(s.Status))
	c.writeln(titleStyle.Render(s.Name) + "   " + status + "   " + s.Model + dimStyle.Render(" · "+m.providerName(s.Provider)))
	sep := faintStyle.Render("  ·  ")
	parts := []string{
		dimStyle.Render(s.RepoName + " / " + s.Branch),
		dimStyle.Render(summarizeGit(m.gitStatus)),
		dimStyle.Render(shortSpendText(m.current)),
	}
	if m.current.PR != nil {
		parts = append(parts, accentStyle.Render(fmt.Sprintf("PR #%d %s", m.current.PR.Number, strings.ToLower(m.current.PR.State))))
	}
	c.writeln(strings.Join(parts, sep))
	c.writeln(panelStyle.Width(width).Render(m.vp.View()))
	box := panelStyle
	if m.prMode == "title" {
		box = focusPanel
	}
	c.writeln(box.Width(width).Render(m.input.View()))
}

func shortSpendText(v session.View) string {
	if v.Spend.Empty {
		return "spend unavailable"
	}
	return v.Spend.Cost().String() + " spent"
}

// summarizeGit turns `git status --short --branch` into one short phrase.
func summarizeGit(status string) string {
	status = strings.TrimSpace(status)
	if status == "" {
		return "git status unknown"
	}
	if status == "clean" {
		return "no changes"
	}
	changed := 0
	ahead := ""
	for _, line := range strings.Split(status, "\n") {
		if strings.HasPrefix(line, "## ") {
			if i := strings.Index(line, "[ahead "); i >= 0 {
				end := strings.IndexAny(line[i+7:], ",]")
				if end > 0 {
					ahead = line[i+7 : i+7+end]
				}
			}
			continue
		}
		if strings.TrimSpace(line) != "" {
			changed++
		}
	}
	var out []string
	switch changed {
	case 0:
		out = append(out, "no changes")
	case 1:
		out = append(out, "1 changed file")
	default:
		out = append(out, fmt.Sprintf("%d changed files", changed))
	}
	if ahead != "" {
		out = append(out, ahead+" commits not pushed")
	}
	return strings.Join(out, ", ")
}
