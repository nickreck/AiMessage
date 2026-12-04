package tui

import (
	"context"
	"fmt"
	"time"

	tea "github.com/charmbracelet/bubbletea"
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
		return m, m.loadDash()
	case "refresh":
		return m, m.loadDash()
	case "open":
		return m.openSelected()
	case "stop":
		if sess, ok := m.selected(); ok {
			return m, m.action(func(ctx context.Context) error { return m.svc.Stop(ctx, sess.Session.ID) })
		}
	case "archive":
		if sess, ok := m.selected(); ok {
			return m, m.action(func(ctx context.Context) error { return m.svc.Archive(ctx, sess.Session.ID) })
		}
	case "delete":
		sess, ok := m.selected()
		if !ok {
			return m, nil
		}
		id := sess.Session.ID
		name := sess.Session.Name
		m.confirm = &dialog{
			prompt:  "Delete session " + name + "? Dirty worktrees are kept.",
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

func (m Model) writeDash(c *canvas) {
	c.writeln(fmt.Sprintf("%s  %s", time.Now().Format("January 2006"), spendLine(m.month.Totals)))
	if len(m.views) == 0 {
		dir := displayPath(m.settings.ReposDir)
		if dir == "" {
			dir = "your repositories folder"
		}
		c.writeln("")
		c.writeln("No sessions yet.")
		c.writeln("Press " + m.keys.HelpKey("new") + " to start one in a repo from " + dir + ".")
		c.writeln("Click a session later to open it. Press " + m.keys.HelpKey("help") + " anytime to see every key.")
		return
	}
	start, end := window(len(m.views), m.cursor, bodyHeight(m.height))
	for i := start; i < end; i++ {
		view := m.views[i]
		pr := "—"
		if view.PR != nil {
			pr = fmt.Sprintf("#%d %s", view.PR.Number, view.PR.State)
		}
		line := fmt.Sprintf("%-18s %-14s %-24s %-8s %-16s %-18s %s  %s",
			trim(view.Session.Name, 18), trim(view.Session.RepoName, 14), trim(view.Session.Branch, 24),
			trim(view.Session.Provider, 8), trim(view.Session.Model, 16), store.StatusLabel(view.Session.Status),
			trim(spendLine(view.Spend), 22), pr)
		c.hit("dash", i)
		if i == m.cursor {
			line = selStyle.Render(line)
		}
		c.writeln(line)
		if view.Session.Activity != "" {
			c.writeln(dimStyle.Render("  " + trim(view.Session.Activity, max(8, m.width-2))))
		}
	}
}
