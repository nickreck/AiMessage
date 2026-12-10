package tui

import (
	"context"
	"fmt"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/nickreck/agentctl/internal/session"
	"github.com/nickreck/agentctl/internal/store"
)

func (m Model) updateDash(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch m.keys.Match(msg, "quit", "down", "up", "new", "costs", "archived", "refresh", "open", "stop", "archive", "delete", "settings") {
	case "quit":
		return m.quit()
	case "down":
		if m.cursor < len(m.views)-1 {
			m.cursor++
		}
	case "up":
		if m.cursor > 0 {
			m.cursor--
		}
	case "new":
		return m.startCreate()
	case "costs":
		m.push(screenCosts)
	case "archived":
		m.showArchived = !m.showArchived
		if m.showArchived {
			m.notice = "Showing archived sessions."
		} else {
			m.notice = "Hiding archived sessions."
		}
		return m, m.loadDash()
	case "refresh":
		return m, m.loadDash()
	case "open":
		return m.openSelected()
	case "stop":
		return m.closeSelected()
	case "archive":
		if sess, ok := m.selected(); ok {
			m.notice = "Archived " + sess.Session.Name + "."
			return m, m.action(func(ctx context.Context) error { return m.svc.Archive(ctx, sess.Session.ID) })
		}
	case "delete":
		sess, ok := m.selected()
		if !ok {
			return m, nil
		}
		id := sess.Session.ID
		m.confirm = &dialog{
			prompt:  "Delete " + sess.Session.Name + "? Worktrees with uncommitted changes are kept.",
			yesText: "Delete",
			noText:  "Cancel",
			yes: func() tea.Cmd {
				return m.action(func(ctx context.Context) error { return m.svc.Delete(ctx, id) })
			},
		}
	case "settings":
		m.settingsMode = ""
		m.settingsCursor = 0
		m.push(screenSettings)
	}
	return m, nil
}

type column struct {
	title    string
	width    int
	priority int
	value    func(session.View) string
}

// closeSelected stops a waiting agent immediately. A working agent asks first,
// because closing it interrupts a turn. Quit never comes through here: leaving
// agentctl leaves every agent running.
func (m Model) closeSelected() (tea.Model, tea.Cmd) {
	sess, ok := m.selected()
	if !ok {
		return m, nil
	}
	if !session.Live(sess.Session.Status) {
		m.notice = sess.Session.Name + " is not running."
		return m, nil
	}
	id, name := sess.Session.ID, sess.Session.Name
	stop := func() tea.Cmd {
		return m.action(func(ctx context.Context) error { return m.svc.Stop(ctx, id) })
	}
	if session.Waiting(sess.Session.Status) {
		m.notice = "Closing " + name + "…"
		return m, stop()
	}
	m.confirm = &dialog{
		prompt:  name + " is still working. Close it anyway?",
		yesText: "Close",
		noText:  "Keep it running",
		yes:     stop,
	}
	return m, nil
}

func (m Model) columns(width int) []column {
	all := []column{
		{"Session", 22, 0, func(v session.View) string { return v.Session.Name }},
		{"Status", 20, 0, func(v session.View) string {
			return statusStyle(v.Session.Status).Render("● " + store.StatusLabel(v.Session.Status))
		}},
		{"Repository", 16, 1, func(v session.View) string { return v.Session.RepoName }},
		{"Model", 22, 2, func(v session.View) string {
			return v.Session.Model + dimStyle.Render(" · "+m.shortProvider(v.Session.Provider))
		}},
		{"Branch", 24, 4, func(v session.View) string { return v.Session.Branch }},
		{"Spend", 10, 3, func(v session.View) string { return shortSpend(v.Spend) }},
		{"PR", 10, 5, func(v session.View) string {
			if v.PR == nil {
				return faintStyle.Render("—")
			}
			return fmt.Sprintf("#%d %s", v.PR.Number, strings.ToLower(v.PR.State))
		}},
	}
	for drop := 5; drop >= 0; drop-- {
		total := 0
		var keep []column
		for _, col := range all {
			if col.priority <= drop {
				keep = append(keep, col)
				total += col.width + 2
			}
		}
		if total <= width || drop == 0 {
			if extra := width - total; extra > 0 && len(keep) > 0 {
				keep[0].width += min(extra, 16)
			}
			return keep
		}
	}
	return all[:2]
}

func (m Model) shortProvider(id string) string {
	switch id {
	case "claude":
		return "Claude"
	case "grok":
		return "Grok"
	}
	return m.providerName(id)
}

func (m Model) writeDash(c *canvas) {
	width := m.bodyWidth()
	if len(m.views) == 0 {
		m.writeEmptyDash(c)
		return
	}
	cols := m.columns(width - 2)
	var head strings.Builder
	head.WriteString("  ")
	for _, col := range cols {
		head.WriteString(colHeader.Render(pad(strings.ToUpper(col.title), col.width)) + "  ")
	}
	c.writeln(head.String())
	listH := bodyHeight(m.height) - 1 - 6
	if listH < 3 {
		listH = bodyHeight(m.height) - 1
	}
	start, end := window(len(m.views), m.cursor, listH)
	for i := start; i < end; i++ {
		view := m.views[i]
		var line strings.Builder
		for _, col := range cols {
			line.WriteString(pad(col.value(view), col.width) + "  ")
		}
		c.hit("dash", i)
		c.writeln(row(line.String(), i == m.cursor, width))
	}
	if end < len(m.views) {
		c.writeln(faintStyle.Render(fmt.Sprintf("  %d more below", len(m.views)-end)))
	}
	if sess, ok := m.selected(); ok && bodyHeight(m.height)-len(c.lines) >= 6 {
		c.writeln("")
		m.writeDetails(c, sess, width)
	}
}

func (m Model) writeDetails(c *canvas, view session.View, width int) {
	s := view.Session
	label := func(text string) string { return dimStyle.Render(pad(text, 10)) }
	lines := []string{
		titleStyle.Render(s.Name) + "  " + statusStyle(s.Status).Render("● "+store.StatusLabel(s.Status)),
		label("Activity") + valueOrDash(s.Activity),
		label("Agent") + s.Model + dimStyle.Render("  ·  "+m.providerName(s.Provider)),
		label("Branch") + s.Branch + dimStyle.Render("  in "+s.RepoName),
		label("Spend") + spendLine(view.Spend),
	}
	c.writeln(panelStyle.Width(min(width, 100)).Render(strings.Join(lines, "\n")))
}

func (m Model) writeEmptyDash(c *canvas) {
	dir := displayPath(m.settings.ReposDir)
	if dir == "" {
		dir = "your repositories folder"
	}
	lines := []string{
		titleStyle.Render("No sessions yet"),
		"",
		"A session runs Claude Code or Grok in its own copy of a repository,",
		"so it never touches the files you're editing.",
		"",
		"Press " + accentStyle.Bold(true).Render(m.keys.HelpKey("new")) + " to start one in a repository from " + dir + ".",
		dimStyle.Render("Press " + m.keys.HelpKey("help") + " anytime to see every key."),
	}
	c.writeln("")
	c.writeln(panelStyle.Padding(1, 3).Render(strings.Join(lines, "\n")))
}

func valueOrDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return faintStyle.Render("—")
	}
	return s
}
