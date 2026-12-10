package tui

import "strings"

func (m Model) writeHelp(c *canvas) {
	if m.keys.Preset == "standard" {
		c.writeln(dimStyle.Render("Enter opens a session. Esc leaves the message line and i types again. ctrl+o is full screen, and ctrl+b d returns."))
		c.writeln(dimStyle.Render("On a menu, g g jumps to the top and G jumps to the bottom. ctrl+d and ctrl+u move half a page."))
	} else {
		c.writeln(dimStyle.Render("Enter opens a session. ctrl+o is full screen, and ctrl+b d returns."))
	}
	c.writeln(dimStyle.Render("q leaves agentctl and leaves agents running."))
	c.writeln("")
	current := m.scopeName()
	var others []string
	for _, scope := range m.keys.Scopes() {
		if scope.name == current {
			c.writeln(m.helpBlock(scope, true, min(60, m.bodyWidth())))
			continue
		}
		if scope.name == "Confirm" {
			continue
		}
		m.help.Width = m.bodyWidth() - 16
		others = append(others, titleStyle.Render(pad(scope.name, 14))+"  "+m.help.ShortHelpView(m.keys.Bindings(scope.ids...)))
	}
	c.writeln("")
	c.writeln(dimStyle.Render("Other screens"))
	for _, line := range others {
		c.writeln(line)
	}
	c.writeln("")
	c.writeln(dimStyle.Render("Change any key in Settings (" + m.keys.HelpKey("settings") + " on the dashboard)."))
}

func (m Model) helpBlock(scope scopeDef, current bool, width int) string {
	title := titleStyle.Render(scope.name)
	if current {
		title = accentStyle.Bold(true).Render(scope.name + "  (this screen)")
	}
	lines := []string{title}
	for _, id := range scope.ids {
		keys := m.keys.Current(id)
		if len(keys) == 0 {
			continue
		}
		lines = append(lines, m.help.Styles.FullKey.Render(pad(strings.Join(keys, " "), 12))+" "+m.help.Styles.FullDesc.Render(m.keys.Desc(id)))
	}
	if scope.name == "New session" {
		lines = append(lines, m.help.Styles.FullKey.Render(pad("tab", 12))+" "+m.help.Styles.FullDesc.Render("next field"))
	}
	style := panelStyle
	if current {
		style = focusPanel
	}
	return style.Width(width).Render(strings.Join(lines, "\n"))
}
