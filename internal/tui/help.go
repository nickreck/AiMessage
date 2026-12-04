package tui

import "strings"

func (m Model) writeHelp(c *canvas) {
	c.writeln(dimStyle.Render("Arrow keys move, Enter chooses, Esc goes back. F1 opens this screen even while typing. ctrl+c always quits."))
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
