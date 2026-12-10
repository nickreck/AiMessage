package tui

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"github.com/nickreck/agentctl/internal/session"
	"github.com/nickreck/agentctl/internal/store"
	"github.com/nickreck/agentctl/internal/supervisor"
	"github.com/nickreck/agentctl/internal/tools"
)

// Session layout: two info lines, a terminal header and rule, the agent
// panel border, then the message box.
const sessionChrome = 2 + 2 + 2 + 3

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
	follow := m.follow || m.vp.AtBottom()
	m.vp.SetContent(content)
	if follow {
		m.vp.GotoBottom()
		m.follow = true
	}
}

func (m *Model) enterInsert() {
	m.composing = true
	m.leader = ""
	m.input.PromptStyle = accentStyle
	if m.prMode == "" {
		m.input.Placeholder = "Message the agent, then press Enter"
	}
	m.input.Focus()
}

func (m *Model) enterNormal() {
	m.composing = false
	m.leader = ""
	m.input.Blur()
	m.input.PromptStyle = dimStyle
	if m.prMode == "" {
		m.input.Placeholder = "i to type   ·   j k scroll   ·   esc back"
	}
}

func (m *Model) scrollSession(id string) {
	switch id {
	case "up":
		m.vp.ScrollUp(1)
	case "down":
		m.vp.ScrollDown(1)
	case "page_up":
		m.vp.PageUp()
	case "page_down":
		m.vp.PageDown()
	case "half_up":
		m.vp.HalfPageUp()
	case "half_down":
		m.vp.HalfPageDown()
	case "top":
		m.vp.GotoTop()
	case "bottom":
		m.vp.GotoBottom()
	case "scroll_left":
		m.vp.ScrollLeft(max(4, m.vp.Width/4))
	case "scroll_right":
		m.vp.ScrollRight(max(4, m.vp.Width/4))
	}
	m.follow = m.vp.AtBottom()
}

func (m Model) updateSession(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "esc" && m.prMode == "title" {
		m.prMode = ""
		m.input.SetValue("")
		m.input.Placeholder = "Message the agent, then press Enter"
		m.notice = ""
		m.enterInsert()
		return m, textinput.Blink
	}
	if m.composing && m.modalSession() && msg.String() == "esc" {
		m.enterNormal()
		return m, nil
	}
	if !m.composing {
		if id, ok := m.matchMotion(msg, true); ok {
			if id != "" {
				m.scrollSession(id)
			}
			return m, nil
		}
		switch m.keys.Match(msg, "scroll_left", "scroll_right", "insert", "back") {
		case "scroll_left", "scroll_right":
			m.scrollSession(m.keys.Match(msg, "scroll_left", "scroll_right"))
			return m, nil
		case "insert":
			m.enterInsert()
			return m, textinput.Blink
		case "back":
			m.pop()
			return m, m.loadDash()
		}
	} else if msg.String() == "pgup" || msg.String() == "pgdown" || msg.String() == "ctrl+up" || msg.String() == "ctrl+down" {
		switch msg.String() {
		case "pgup":
			m.scrollSession("page_up")
		case "pgdown":
			m.scrollSession("page_down")
		case "ctrl+up":
			m.scrollSession("up")
		case "ctrl+down":
			m.scrollSession("down")
		}
		return m, nil
	}
	if handled, next, cmd := m.sessionCommand(msg); handled {
		return next, cmd
	}
	if !m.composing {
		if m.keys.Match(msg, "quit") == "quit" {
			return m.quit()
		}
		return m, nil
	}
	if m.keys.Match(msg, "back") == "back" && m.input.Value() == "" {
		m.pop()
		return m, m.loadDash()
	}
	if m.keys.Match(msg, "back") == "back" && m.input.Value() != "" && !m.modalSession() {
		m.input.SetValue("")
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m Model) sessionCommand(msg tea.KeyMsg) (bool, tea.Model, tea.Cmd) {
	switch m.keys.Match(msg, "attach", "lazygit", "editor", "pull_request", "refresh_pr", "send") {
	case "attach":
		return true, m, m.attach()
	case "lazygit":
		cmd, err := tools.Lazygit(m.current.Session.WorktreePath)
		if err != nil {
			m.err = err.Error()
			return true, m, nil
		}
		return true, m, tea.ExecProcess(cmd, func(err error) tea.Msg { return toolMsg{err} })
	case "editor":
		cmd, err := tools.Neovim(m.current.Session.WorktreePath, "")
		if err != nil {
			m.err = err.Error()
			return true, m, nil
		}
		return true, m, tea.ExecProcess(cmd, func(err error) tea.Msg { return toolMsg{err} })
	case "pull_request":
		m.prMode = "title"
		m.input.SetValue("")
		m.input.Placeholder = "Pull request title"
		m.notice = "Type a title for the pull request and press Enter. Esc cancels."
		m.enterInsert()
		return true, m, textinput.Blink
	case "refresh_pr":
		m.notice = "Checking GitHub for the pull request…"
		return true, m, m.refreshPR()
	case "send":
		if !m.composing && m.prMode == "" && strings.TrimSpace(m.input.Value()) == "" {
			m.enterInsert()
			return true, m, textinput.Blink
		}
		next, cmd := m.sendSession()
		return true, next, cmd
	default:
		return false, m, nil
	}
}

func (m Model) sendSession() (tea.Model, tea.Cmd) {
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

func (m Model) attach() tea.Cmd {
	id := m.current.Session.ID
	name, err := m.svc.TmuxName(context.Background(), id)
	if err != nil {
		return func() tea.Msg { return toolMsg{err: err} }
	}
	if styled, ok := m.svc.Supervisor.(supervisor.Tmux); ok {
		_ = styled.Restyle(context.Background(), name, m.current.Session.Name)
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
	term := panelStyle
	box := focusPanel
	if m.modalSession() && !m.composing {
		term = focusPanel
		box = panelStyle
	}
	if m.prMode == "title" {
		box = focusPanel
	}
	inner := m.paneWidth()
	body := m.terminalHeader(inner) + "\n" + rule(inner) + "\n" + m.vp.View()
	c.writeln(term.Width(width).Render(body))
	c.writeln(box.Width(width).Render(m.input.View()))
}

func (m Model) terminalHeader(width int) string {
	left := brandStyle.Render("agent") + faintStyle.Render("  ·  ") + dimStyle.Render("terminal")
	right := ""
	if m.modalSession() {
		if m.composing {
			right = accentStyle.Bold(true).Render("INSERT")
		} else {
			right = dimStyle.Render("NORMAL")
		}
		right += faintStyle.Render("  ·  ")
	}
	if m.vp.AtBottom() {
		right += okStyle.Render("live")
	} else {
		right += dimStyle.Render(fmt.Sprintf("%d%%", int(m.vp.ScrollPercent()*100)))
	}
	gap := width - ansi.StringWidth(left) - ansi.StringWidth(right)
	if gap < 1 {
		return fit(left+" "+right, width)
	}
	return left + strings.Repeat(" ", gap) + right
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
