package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/session"
	"github.com/nickreck/agentctl/internal/store"
	"github.com/nickreck/agentctl/internal/tools"
)

func (m Model) updateSession(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if m.prMode == "push" {
		switch m.keys.Match(msg, "yes", "no", "back") {
		case "yes":
			m.prMode = ""
			return m, m.createPR(true)
		case "no":
			if msg.String() == "esc" {
				m.prMode = ""
				return m, nil
			}
			m.prMode = ""
			return m, m.createPR(false)
		case "back":
			m.prMode = ""
		}
		return m, nil
	}
	if m.keys.Match(msg, "back") == "back" && m.prMode == "" && m.input.Value() == "" {
		m.pop()
		return m, m.loadDash()
	}
	switch m.keys.Match(msg, "lazygit", "editor", "pull_request", "refresh_pr", "send") {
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
		m.notice = "Pull request title. Enter submits it, then y pushes or n creates it without pushing."
		return m, nil
	case "refresh_pr":
		return m, m.refreshPR()
	case "send":
		text := m.input.Value()
		if m.prMode == "title" {
			if strings.TrimSpace(text) == "" {
				return m, nil
			}
			m.prTitle = strings.TrimSpace(text)
			m.prMode = "push"
			m.input.SetValue("")
			m.notice = "Push the branch before creating the pull request?"
			m.confirm = nil
			return m, nil
		}
		id := m.current.Session.ID
		m.input.SetValue("")
		return m, func() tea.Msg {
			err := m.svc.Send(context.Background(), id, text)
			if err != nil {
				return openedMsg{err: err}
			}
			view, err := m.svc.Open(context.Background(), id)
			return openedMsg{view: view, err: err}
		}
	default:
		var cmd tea.Cmd
		m.vp, cmd = m.vp.Update(msg)
		if msg.Type == tea.KeyRunes || msg.String() == "backspace" || msg.String() == "space" {
			var inputCmd tea.Cmd
			m.input, inputCmd = m.input.Update(msg)
			return m, tea.Batch(cmd, inputCmd)
		}
		return m, cmd
	}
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

func (m Model) createPR(push bool) tea.Cmd {
	id := m.current.Session.ID
	title := m.prTitle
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
	sess := m.current.Session
	pr := "no pull request"
	if m.current.PR != nil {
		pr = fmt.Sprintf("#%d %s %s", m.current.PR.Number, m.current.PR.State, m.current.PR.URL)
	}
	c.writeln(fmt.Sprintf("%s  %s  %s  %s  %s",
		titleStyle.Render(sess.Name), sess.Provider, sess.Model, sess.Branch, store.StatusLabel(sess.Status)))
	c.writeln(spendLine(m.current.Spend))
	c.writeln(pr)
	if m.gitStatus != "" {
		c.writeln(m.gitStatus)
	}
	c.writeln(m.vp.View())
	if m.prMode == "push" {
		c.writeln("Push the branch before creating the pull request?")
		return
	}
	c.writeln(m.input.View())
}
